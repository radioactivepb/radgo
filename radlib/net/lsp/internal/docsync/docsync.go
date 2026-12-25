// Package docsync turns text/buffer edits into LSP document changes and
// keeps the versions a language server has seen, so that offsets in an
// older version can be moved to the current text. It knows nothing of
// the connection: net/lsp sends what it produces.
package docsync

import (
	"sync"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/buffer"
)

// Change is one TextDocumentContentChangeEvent: Text replaces Range, or
// the whole document when Range is nil.
type Change struct {
	Range *Range `json:"range,omitempty"`
	Text  string `json:"text"`
}

// Options configures a Doc.
type Options struct {
	// Full sends the whole text with every change (the server asked for
	// full sync).
	Full bool
	// MaxHistory is how many versions are kept for MapOffset and At.
	MaxHistory int
	// MaxPending is how many changes may wait unsent before they are
	// folded into one change of the whole text.
	MaxPending int
}

// batch is one edit call's changes, and the text after them.
type batch struct {
	version int32
	changes []buffer.Change // relative to the text after the ones before
	after   buffer.Snapshot
	loneCR  int
}

// pending is the content changes of one version not yet sent.
type pending struct {
	version int32
	changes []Change
}

// Doc is one open document. Its methods are safe for concurrent use.
type Doc struct {
	mu      sync.Mutex
	opt     Options
	cur     batch   // the current version
	history []batch // older versions, oldest first, at most MaxHistory
	pend    []pending
	npend   int // changes in pend
	sent    int32
	text    *Text // converter for cur, made on demand
}

// New returns a Doc whose text is s at version.
func New(s buffer.Snapshot, version int32, opt Options) *Doc {
	if opt.MaxHistory <= 0 {
		opt.MaxHistory = 256
	}
	if opt.MaxPending <= 0 {
		opt.MaxPending = 1000
	}
	d := &Doc{opt: opt, sent: version}
	d.cur = batch{version: version, after: s, loneCR: countLoneCR(s, 0, s.Len())}
	return d
}

// Version returns the current version.
func (d *Doc) Version() int32 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cur.version
}

// Snapshot returns the current text.
func (d *Doc) Snapshot() buffer.Snapshot {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cur.after
}

// Edit records one edit call: cs as WatchEdits gives them, after the text
// they leave. It makes a new version and queues its content changes.
func (d *Doc) Edit(cs []buffer.Change, after buffer.Snapshot) {
	if len(cs) == 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	before := d.cur
	nb := batch{version: before.version + 1, changes: append([]buffer.Change(nil), cs...), after: after}
	lo, hiB, hiA := union(cs, before.after.Len())
	nb.loneCR = before.loneCR - countLoneCR(before.after, lo-1, hiB) + countLoneCR(after, lo-1, hiA)
	var out []Change
	// The whole text goes when the server wants it, when a lone CR makes
	// ranges doubtful, and when the changes are more than may wait.
	whole := d.opt.Full || before.loneCR > 0 || nb.loneCR > 0 || len(cs) > d.opt.MaxPending
	if !whole && ascending(cs) {
		out = exact(cs, before.after, after)
	}
	if out == nil && !whole {
		bs, as := before.after, after
		if !splitsCRLF(bs, lo, hiB) &&
			!straddles(bs.Slice(max(0, lo-3), lo), bs.Slice(lo, hiB), as.Slice(lo, hiA), bs.Slice(hiB, min(bs.Len(), hiB+3))) {
			t := NewText(before.after, false)
			r := t.Range(lo, hiB)
			out = []Change{{Range: &r, Text: string(after.Slice(lo, hiA))}}
		}
	}
	full := out == nil
	if full {
		out = []Change{{Text: after.String()}}
	}
	d.history = append(d.history, before)
	if len(d.history) > d.opt.MaxHistory {
		d.history[0] = batch{}
		d.history = d.history[1:]
	}
	d.cur = nb
	d.text = nil
	d.pend = append(d.pend, pending{nb.version, out})
	d.npend += len(out)
	if full || d.npend > d.opt.MaxPending {
		// The whole text replaces what waits: memory stays bounded when
		// the server does not keep up.
		d.pend = []pending{{nb.version, []Change{{Text: after.String()}}}}
		d.npend = 1
	}
}

// Take returns the content changes not yet sent for the versions up to
// upTo, and the version the server has once they are sent. ok is false
// when there is nothing to send. After pending changes were folded
// together, version may be newer than upTo.
func (d *Doc) Take(upTo int32) (version int32, changes []Change, ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for n < len(d.pend) && d.pend[n].version <= upTo {
		n++
	}
	if n == 0 && len(d.pend) > 0 && d.pend[0].version > upTo && len(d.pend[0].changes) == 1 &&
		d.pend[0].changes[0].Range == nil && d.pend[0].version > d.sent+1 {
		n = 1 // folded: the whole text stands for the versions before it too
	}
	if n == 0 {
		return d.sent, nil, false
	}
	for _, p := range d.pend[:n] {
		changes = append(changes, p.changes...)
		d.npend -= len(p.changes)
	}
	d.sent = d.pend[n-1].version
	d.pend = append(d.pend[:0], d.pend[n:]...)
	return d.sent, changes, true
}

// Sent returns the version the server has been sent.
func (d *Doc) Sent() int32 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sent
}

// At returns the converter for the text of version v; ok is false when v
// is no longer kept (or is newer than the current version).
func (d *Doc) At(v int32) (t *Text, ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if v == d.cur.version {
		if d.text == nil {
			d.text = NewText(d.cur.after, d.cur.loneCR > 0)
		}
		return d.text, true
	}
	b, ok := d.find(v)
	if !ok {
		return nil, false
	}
	return NewText(b.after, b.loneCR > 0), true
}

// find returns the kept batch of version v.
func (d *Doc) find(v int32) (batch, bool) {
	h := d.history
	if len(h) == 0 || v < h[0].version || v > d.cur.version {
		return batch{}, false
	}
	i := int(v - h[0].version)
	if i < len(h) && h[i].version == v {
		return h[i], true
	}
	return batch{}, false
}

// MapOffset moves off, a byte offset in the text of version from, to the
// current text. bias says where an offset goes when text is inserted
// exactly there. ok is false when from is not kept.
func (d *Doc) MapOffset(from int32, off int, bias buffer.Bias) (int, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.mapOffset(from, d.cur.version, off, bias)
}

// MapOffsetTo moves off from the text of version from to the text of the
// later version to. ok is false when from is not kept, or to is older
// than from or newer than the current version.
func (d *Doc) MapOffsetTo(from, to int32, off int, bias buffer.Bias) (int, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.mapOffset(from, to, off, bias)
}

func (d *Doc) mapOffset(from, to int32, off int, bias buffer.Bias) (int, bool) {
	if to < from || to > d.cur.version {
		return 0, false
	}
	if from == d.cur.version {
		return max(0, min(off, d.cur.after.Len())), true
	}
	h := d.history
	if len(h) == 0 || from < h[0].version {
		return 0, false
	}
	i := int(from - h[0].version)
	off = max(0, min(off, h[i].after.Len()))
	for j := i + 1; j <= int(to-h[0].version); j++ {
		b := d.cur
		if j < len(h) {
			b = h[j]
		}
		for _, c := range b.changes {
			off = adjust(off, c, bias)
		}
	}
	return off, true
}

// MapRange moves the range [start, end) from the text of version from to
// the current text, for an edit made against that older text. Text
// inserted exactly at start goes before the range and text inserted at
// end after it. ok is false when from is not kept or a later change
// touched the range: removed any of it, or inserted inside it.
func (d *Doc) MapRange(from int32, start, end int) (s, e int, ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.mapRange(from, d.cur.version, start, end)
}

// MapRangeTo is MapRange to the text of the later version to. ok is false
// too when to is older than from or newer than the current version.
func (d *Doc) MapRangeTo(from, to int32, start, end int) (s, e int, ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.mapRange(from, to, start, end)
}

func (d *Doc) mapRange(from, to int32, start, end int) (s, e int, ok bool) {
	if to < from || to > d.cur.version {
		return 0, 0, false
	}
	if from == d.cur.version {
		return start, end, true
	}
	h := d.history
	if len(h) == 0 || from < h[0].version {
		return 0, 0, false
	}
	for j := int(from-h[0].version) + 1; j <= int(to-h[0].version); j++ {
		b := d.cur
		if j < len(h) {
			b = h[j]
		}
		for _, c := range b.changes {
			switch {
			case c.Off+c.Removed <= start:
				delta := c.Inserted - c.Removed
				start, end = start+delta, end+delta
			case c.Off >= end:
				// after the range
			default:
				return 0, 0, false
			}
		}
	}
	return start, end, true
}

// adjust moves off through one change, as a buffer.Mark does.
func adjust(off int, c buffer.Change, bias buffer.Bias) int {
	switch {
	case off < c.Off:
		return off
	case off > c.Off+c.Removed || off == c.Off+c.Removed && c.Removed > 0:
		return off + c.Inserted - c.Removed
	case bias == buffer.After:
		return c.Off + c.Inserted
	}
	return c.Off
}

// union returns the region one batch touched: [lo, hiB) of the text
// before it became [lo, hiA) of the text after it.
func union(cs []buffer.Change, lenBefore int) (lo, hiB, hiA int) {
	lo = cs[0].Off
	l := lenBefore
	suffix := l
	for _, c := range cs {
		lo = min(lo, c.Off)
		suffix = min(suffix, l-c.Off-c.Removed)
		l += c.Inserted - c.Removed
	}
	return lo, lenBefore - suffix, l - suffix
}

// ascending reports whether each change starts at or after the end of
// the text the one before it inserted (typing, Apply).
func ascending(cs []buffer.Change) bool {
	for i := 1; i < len(cs); i++ {
		if cs[i].Off < cs[i-1].Off+cs[i-1].Inserted {
			return false
		}
	}
	return true
}

// exact turns ascending changes into one content change each, or
// returns nil when one of them splits a CRLF pair. Positions before a
// change are the same in the text after the batch; the removed text is
// read from the text before it.
func exact(cs []buffer.Change, before, after buffer.Snapshot) []Change {
	w := NewText(after, false).Walk() // reads each line once, however many changes it has
	out := make([]Change, 0, len(cs))
	delta := 0
	for _, c := range cs {
		bo := c.Off - delta // where the change starts in before
		// In the text the change applies to, the bytes before c.Off are
		// after's and those from c.Off on are before's from bo on.
		// A CR right before c.Off may end a line there but not in after.
		if c.Off > 0 && after.ByteAt(c.Off-1) == '\r' ||
			c.Removed > 0 && before.ByteAt(bo+c.Removed-1) == '\r' && bo+c.Removed < before.Len() && before.ByteAt(bo+c.Removed) == '\n' {
			return nil // splits a CRLF pair
		}
		if straddles(after.Slice(max(0, c.Off-3), c.Off), before.Slice(bo, bo+c.Removed),
			after.Slice(c.Off, c.Off+c.Inserted), before.Slice(bo+c.Removed, min(before.Len(), bo+c.Removed+3))) {
			return nil
		}
		start := w.Pos(c.Off)
		end := start
		if c.Removed > 0 {
			lines, last := extent(before.Slice(bo, bo+c.Removed))
			if lines == 0 {
				end.Character += uint32(last)
			} else {
				end = Position{Line: start.Line + uint32(lines), Character: uint32(last)}
			}
		}
		out = append(out, Change{Range: &Range{start, end}, Text: string(after.Slice(c.Off, c.Off+c.Inserted))})
		delta += c.Inserted - c.Removed
	}
	return out
}

// splitsCRLF reports whether [start, end) of s starts or ends between
// the CR and the LF of a pair, where LSP positions cannot point.
func splitsCRLF(s buffer.Snapshot, start, end int) bool {
	in := func(off int) bool {
		return off > 0 && off < s.Len() && s.ByteAt(off-1) == '\r' && s.ByteAt(off) == '\n'
	}
	return in(start) || in(end)
}

// straddles reports whether replacing old with new between left and
// right puts a change's edge inside a valid multi-byte character, before
// or after: the server, which gets the text as JSON (each invalid byte
// as U+FFFD), would then split the text differently from the buffer.
func straddles(left, old, new, right []byte) bool {
	for _, mid := range [][]byte{old, new} {
		head := mid[:min(len(mid), 3)]
		tail := mid[max(0, len(mid)-3):]
		w := append(append([]byte(nil), left...), head...)
		if len(mid) <= 3 {
			w = append(w, right...)
		}
		if inRune(w, len(left)) {
			return true
		}
		w = append(append(append([]byte(nil), left[max(0, len(left)-(3-min(3, len(mid)))):]...), tail...), right...)
		if inRune(w, len(w)-len(right)) {
			return true
		}
	}
	return false
}

// inRune reports whether offset k of b falls inside a valid multi-byte
// UTF-8 character.
func inRune(b []byte, k int) bool {
	for j := max(0, k-3); j < k; j++ {
		r, n := utf8.DecodeRune(b[j:])
		if (r != utf8.RuneError || n > 1) && j+n > k {
			return true
		}
	}
	return false
}
