package lsp

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"slices"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radlib/text/diff"
)

// FilesChanged tells the server that the program has changed the files
// at uris on disk (workspace/didChangeWatchedFiles), as after ApplyFile.
// Without it a server keeps what it read of a file that no Document
// holds, and answers about old text. It goes out after the messages
// already queued and does not wait for the server. It does nothing
// without uris, and returns the client's error once it has ended.
//
// The client watches no files itself, so call it too after saving a file
// that no Document holds any more. It reports them as changed, not as
// created or deleted.
//
// Experimental: new in 0.5.
func (c *Client) FilesChanged(uris ...URI) error {
	if len(uris) == 0 {
		return nil
	}
	const changed = 2 // FileChangeType
	list := make([]map[string]any, len(uris))
	for i, u := range uris {
		list[i] = map[string]any{"uri": u, "type": changed}
	}
	if !c.enqueue(func(conn *jsonrpc.Conn) {
		conn.Notify(c.baseCtx, "workspace/didChangeWatchedFiles", map[string]any{"changes": list})
	}) {
		return c.closedErr()
	}
	return nil
}

// DefaultMaxFileSize is the largest file ApplyFile edits.
const DefaultMaxFileSize = 64 << 20

// ServerVersion returns the version of the text last sent to the server.
// An edit the server sends on its own (workspace/applyEdit) without a
// version refers to the text the server has: this version, unless the
// server made the edit before the latest changes reached it.
func (d *Document) ServerVersion() int32 { return d.sync.Sent() }

// Apply makes edits, whose ranges refer to the text of version from, as
// one undo step (buffer.Apply). Edits move to the current text as marks
// do; if the text an edit replaces, or the place it inserts at, was
// changed since from, nothing is applied and the error wraps
// ErrContentModified. A single edit that replaces several lines or most
// of the text, as some formatters send, is first split into what really
// changes in its lines (text/diff), so that marks and the cursor stay in
// their lines, also in ones that only get other white space or line ends,
// and a change since from to text it leaves alone does not stop it.
// Apply fails inside a
// buffer group (BeginGroup) that has changed the text, because the
// document learns of those changes only when the group ends.
func (d *Document) Apply(from int32, edits []TextEdit) error {
	bes, err := d.prepare(from, edits)
	if err != nil || len(bes) == 0 {
		return err
	}
	return d.b.Apply(bes)
}

// CanApply returns the error Apply would return for the same edits now,
// without changing anything, so that a change to several documents can
// be checked before any of them is made.
func (d *Document) CanApply(from int32, edits []TextEdit) error {
	_, err := d.prepare(from, edits)
	return err
}

// prepare converts and moves edits for Apply.
func (d *Document) prepare(from int32, edits []TextEdit) ([]buffer.Edit, error) {
	if d.closed.Load() {
		return nil, ErrClosed
	}
	if len(edits) == 0 {
		return nil, nil
	}
	if d.b.Snapshot().Version() != d.sync.Snapshot().Version() {
		return nil, fmt.Errorf("lsp: Apply inside a buffer group that changed the text")
	}
	t, ok := d.textAt(from)
	if !ok {
		return nil, fmt.Errorf("%w: version %d is no longer kept", ErrContentModified, from)
	}
	bes, err := bufferEdits(t, edits)
	if err != nil {
		return nil, err
	}
	if len(bes) == 1 {
		bes = splitEdit(t.Snapshot(), bes[0])
	}
	for i := range bes {
		e := &bes[i]
		s, end, ok := d.sync.MapRange(from, e.Off, e.Off+e.Len)
		if !ok {
			return nil, fmt.Errorf("%w: the text changed where an edit goes", ErrContentModified)
		}
		e.Off, e.Len = s, end-s
	}
	if err := checkOverlap(bes); err != nil {
		return nil, err
	}
	return bes, nil
}

// checkOverlap returns an error when two edits overlap, as buffer.Apply
// would.
func checkOverlap(bes []buffer.Edit) error {
	s := slices.Clone(bes)
	slices.SortStableFunc(s, func(a, b buffer.Edit) int { return a.Off - b.Off })
	for i := 1; i < len(s); i++ {
		if s[i-1].Off+s[i-1].Len > s[i].Off {
			return fmt.Errorf("lsp: %w", buffer.ErrOverlap)
		}
	}
	return nil
}

// bufferEdits converts LSP edits to byte offsets in t.
func bufferEdits(t *docsync.Text, edits []TextEdit) ([]buffer.Edit, error) {
	spans := make([]Span, len(edits))
	jobs := make([]spanJob, len(edits))
	for i := range edits {
		jobs[i] = spanJob{edits[i].Range, &spans[i]}
	}
	fillOffsets(t, jobs) // not edit by edit: a long line would be read for each
	bes := make([]buffer.Edit, len(edits))
	for i, e := range edits {
		s, end := spans[i].Start, spans[i].End
		if end < s {
			return nil, fmt.Errorf("lsp: an edit's range ends before it starts")
		}
		bes[i] = buffer.Edit{Off: s, Len: end - s, Text: []byte(e.NewText)}
	}
	return bes, nil
}

// splitWork bounds the diff of an edit of under half the text
// (diff.Options.MaxWork): about 0.1 s for a very long one.
const splitWork = 1 << 24

// splitEdit splits an edit that replaces several lines, or most of s,
// into the changes to its lines. Lines that differ in white space only
// (reindented, or "\r\n" turned into "\n") count as the same line, and
// of each line that is matched with another only what differs is
// replaced, so marks stay in their line. It gives e alone when there is
// nothing to gain or the diff fails.
func splitEdit(s buffer.Snapshot, e buffer.Edit) []buffer.Edit {
	if e.Len == 0 || len(e.Text) == 0 {
		return []buffer.Edit{e}
	}
	opt := &diff.Options{Space: diff.SpaceAll, StripCR: true}
	if 2*e.Len < s.Len() {
		if s.LineOf(e.Off) == s.LineOf(e.Off+e.Len) {
			return []buffer.Edit{e}
		}
		// Bounded: a long edit that changes nearly every line stays one
		// replacement rather than taking a second to compare.
		opt.MaxWork = splitWork
	}
	old := s.Slice(e.Off, e.Off+e.Len)
	sc, err := diff.Text(old, e.Text, diff.Lines, opt)
	if err != nil {
		return []buffer.Edit{e}
	}
	out := []buffer.Edit{} // stays empty when nothing changes
	// [a0, a1) of old becomes [b0, b1) of e.Text: the lines the diff
	// could not match, gathered until the next that it did.
	a0, a1, b0, b1 := 0, 0, 0, 0
	replaced := func() {
		a, b := old[a0:a1], e.Text[b0:b1]
		switch {
		case len(a) == 0 && len(b) == 0:
		case countLines(a) == countLines(b):
			out = lineEdits(out, e.Off+a0, a, b)
		default:
			out = append(out, buffer.Edit{Off: e.Off + a0, Len: len(a), Text: b})
		}
	}
	for _, x := range sc.Edits {
		if x.Op == diff.Equal {
			replaced()
			out = lineEdits(out, e.Off+x.AStart, old[x.AStart:x.AEnd], e.Text[x.BStart:x.BEnd])
			a0, a1, b0, b1 = x.AEnd, x.AEnd, x.BEnd, x.BEnd
			continue
		}
		a1, b1 = x.AEnd, x.BEnd
	}
	replaced()
	return out
}

// countLines counts the lines of b, one without a line end included.
func countLines(b []byte) int {
	n := bytes.Count(b, []byte("\n"))
	if len(b) > 0 && b[len(b)-1] != '\n' {
		n++
	}
	return n
}

// lineEdits appends the edits that turn the lines of a, at byte off,
// into those of b, which are as many.
func lineEdits(out []buffer.Edit, off int, a, b []byte) []buffer.Edit {
	// cut takes the first line off p: what it holds and its line end.
	cut := func(p []byte) (line, end, rest []byte) {
		n := bytes.IndexByte(p, '\n') + 1
		if n == 0 {
			return p, nil, nil
		}
		i := n - 1
		if i > 0 && p[i-1] == '\r' {
			i--
		}
		return p[:i], p[i:n], p[n:]
	}
	for len(a) > 0 && len(b) > 0 {
		al, ae, ar := cut(a)
		bl, be, br := cut(b)
		// The line and its end apart: a caret at the end of a line that
		// loses a "\r" stays there.
		out = changed(out, off, al, bl)
		out = changed(out, off+len(al), ae, be)
		off += len(al) + len(ae)
		a, b = ar, br
	}
	return out
}

// changed appends the edit that turns a, at byte off, into b, without
// the bytes both end and begin with. The end comes first, so that of a
// new indentation only the white space changes.
func changed(out []buffer.Edit, off int, a, b []byte) []buffer.Edit {
	if bytes.Equal(a, b) {
		return out
	}
	// starts reports whether i is not inside a character of p.
	starts := func(p []byte, i int) bool { return i == len(p) || utf8.RuneStart(p[i]) }
	n := 0
	for n < len(a) && n < len(b) && a[len(a)-1-n] == b[len(b)-1-n] {
		n++
	}
	for n > 0 && !starts(a, len(a)-n) {
		n--
	}
	a, b = a[:len(a)-n], b[:len(b)-n]
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	for p > 0 && !(starts(a, p) && starts(b, p)) {
		p--
	}
	return append(out, buffer.Edit{Off: off + p, Len: len(a) - p, Text: b[p:]})
}

// ApplyFile applies edits to the file at path, which no Document holds,
// and writes it back atomically (sys/atomicfile). It refuses what is not
// a regular file, and files over DefaultMaxFileSize with an error
// wrapping ErrTooLarge. A file has no version, so the caller decides
// whether to trust that it has not changed since the server read it.
//
// The path in a workspace edit comes from the server, which is not
// trusted: check that it is inside the workspace (after following
// symbolic links) before calling ApplyFile.
func ApplyFile(path string, edits []TextEdit) error {
	if fi, err := os.Stat(path); err != nil {
		return err
	} else if !fi.Mode().IsRegular() {
		return fmt.Errorf("lsp: %s: %w", path, atomicfile.ErrNotRegular)
	}
	f, err := os.OpenFile(path, openFlags, 0)
	if err != nil {
		return err
	}
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return fmt.Errorf("lsp: %s: %w", path, atomicfile.ErrNotRegular)
	}
	data, err := io.ReadAll(io.LimitReader(f, DefaultMaxFileSize+1))
	f.Close()
	if err != nil {
		return err
	}
	if len(data) > DefaultMaxFileSize {
		return fmt.Errorf("lsp: %s: %w: over %d bytes", path, ErrTooLarge, DefaultMaxFileSize)
	}
	b := buffer.New(data)
	bes, err := bufferEdits(docsync.TextOf(b.Snapshot()), edits)
	if err != nil {
		return fmt.Errorf("lsp: %s: %w", path, err)
	}
	if err := b.Apply(bes); err != nil {
		return fmt.Errorf("lsp: %s: %w", path, err)
	}
	out := b.Bytes()
	if bytes.Equal(out, data) {
		return nil
	}
	return atomicfile.WriteFile(path, out, nil)
}
