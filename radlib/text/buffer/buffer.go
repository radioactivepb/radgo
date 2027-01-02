package buffer

import (
	"bytes"
	"cmp"
	"errors"
	"io"
	"slices"
	"unsafe"
	"weak"

	"git.radon.win/radon/radgo/internal/undojoin"
)

var (
	errNegative = errors.New("buffer: negative offset")
	errWhence   = errors.New("buffer: invalid whence")

	// ErrOverlap is returned by Apply when two edits overlap.
	ErrOverlap = errors.New("buffer: overlapping edits")
)

// A Buffer is editable text with undo and redo.
//
// Edits cost O(log n) time and memory in the number of pieces, whatever
// the size of the text. Old states share memory with new ones, which makes
// Snapshot and every undo step cheap.
//
// The zero Buffer is empty and ready to use. A Buffer must not be used
// from several goroutines at once; hand other goroutines a Snapshot
// instead.
//
// Edit methods panic if an offset or range is outside the text, like
// slice expressions do.
type Buffer struct {
	// UndoLimit caps the number of undo steps kept. Zero means no limit.
	UndoLimit int

	// MergeTyping folds runs of small edits into one undo step the way
	// editors group typing: inserts without a newline that each continue
	// where the last one ended, and deletions that each continue the last
	// one backward (Backspace) or forward (Delete). Call Seal to end a run,
	// for example when the cursor moves by other means.
	MergeTyping bool

	cur      Snapshot
	add      []byte // the current block of the add area (see appendText)
	addBase  int    // the add area offset of add[0]
	undo     []step
	redo     []step
	group    *step
	depth    int
	sealed   bool
	join     bool // the next step pushed goes into the one on top (internal/undojoin)
	marks    []*Mark
	watchers []watcher
	nextID   int
	editWs   []editWatcher
	batch    []Change // changes of the edit call in progress, for editWs

	// clean is the text SetClean marked. Every version of the text is a
	// tree of its own that undo and redo bring back, so the same tree is the
	// same state. The pointer is weak: a mark that no undo step leads back
	// to does not keep its text in memory. The zero Pointer stands for the
	// empty text, which has no tree.
	clean weak.Pointer[node]
}

// A Change describes one edit: Removed bytes at Off were replaced by
// Inserted bytes. The line fields say the same in lines, which lets a
// line-based cache (such as syntax highlighting state) shift and
// invalidate just the affected lines.
type Change struct {
	Off      int // byte offset of the change
	Removed  int // bytes removed
	Inserted int // bytes inserted in their place

	Line          int // line that holds Off
	RemovedLines  int // newlines removed
	InsertedLines int // newlines inserted
}

func (c Change) inverse() Change {
	return Change{
		Off: c.Off, Removed: c.Inserted, Inserted: c.Removed,
		Line: c.Line, RemovedLines: c.InsertedLines, InsertedLines: c.RemovedLines,
	}
}

// An Edit is a replacement for Apply: Len bytes at Off become Text.
type Edit struct {
	Off  int
	Len  int
	Text []byte
}

type stepKind uint8

const (
	kindOther stepKind = iota
	kindType
	kindDelete
	kindTypeMany   // typing at several places (undojoin.Run)
	kindDeleteMany // deleting at several places
	kindTypeOver   // typing over a selection (undojoin.Type), kindType once it is made
)

type step struct {
	before, after *node
	changes       []Change
	kind          stepKind
	tag           any // undojoin.Run's
}

type watcher struct {
	id int
	f  func(Change)
}

type editWatcher struct {
	id int
	f  func([]Change)
}

func init() {
	undojoin.Last = func(buf any, f func()) {
		b := buf.(*Buffer)
		b.join = b.depth == 0
		defer func() { b.join = false }()
		// Not by growing the step on top as typing does: push joins.
		b.sealed = true
		f()
	}
	undojoin.Type = func(buf any, off, n int, text string) {
		b := buf.(*Buffer)
		b.sealed = true
		b.edit(off, n, []byte(text), kindTypeOver)
	}
	undojoin.Run = func(buf any, kind undojoin.Kind, tag any, f func()) any {
		return buf.(*Buffer).runStep(kind, tag, f)
	}
	undojoin.Tag = func(buf any, redo bool) any {
		b := buf.(*Buffer)
		steps := b.undo
		if redo {
			steps = b.redo
		}
		if len(steps) == 0 {
			return nil
		}
		return steps[len(steps)-1].tag
	}
}

// runStep is undojoin.Run.
func (b *Buffer) runStep(kind undojoin.Kind, tag any, f func()) any {
	if b.depth > 0 {
		f()
		return nil
	}
	want := kindOther
	switch kind {
	case undojoin.Typing:
		want = kindTypeMany
	case undojoin.Delete:
		want = kindDeleteMany
	}
	n := 0 // the changes in the step that is joined
	if want != kindOther && b.MergeTyping && !b.sealed && len(b.undo) > 0 {
		if top := &b.undo[len(b.undo)-1]; top.kind == want {
			b.join, n = true, len(top.changes)
		}
	}
	version := b.cur.version
	func() {
		defer func() { b.join = false }()
		b.Group(f)
	}()
	if b.cur.version == version || len(b.undo) == 0 {
		return nil
	}
	top := &b.undo[len(b.undo)-1]
	top.kind = want
	if n > 0 {
		if len(top.changes) == 2*n && foldChanges(top.changes[:n], top.changes[n:]) {
			clear(top.changes[n:])
			top.changes = top.changes[:n]
		}
	} else {
		top.tag = tag
	}
	b.sealed = want == kindOther
	return top.tag
}

// foldChanges makes old the changes that do what old and then next do,
// when each of next goes on where the same one of old ended, as typing or
// deleting at several cursors does. Both are in the order of the text. It
// reports false, leaving old alone, when they do not fit. So a long run
// of typing keeps one change for each cursor.
func foldChanges(old, next []Change) bool {
	out := make([]Change, len(old))
	shift := 0 // what those of next so far add to the offsets after them
	for i, c := range old {
		d := next[i]
		at := c.Off + shift
		switch {
		case d.Removed == 0 && d.Off == at+c.Inserted:
			c.Off = at
			c.Inserted += d.Inserted
			c.InsertedLines += d.InsertedLines
		case c.Inserted == 0 && d.Inserted == 0 && (d.Off == at || d.Off+d.Removed == at):
			c.Off, c.Line = d.Off, d.Line
			c.Removed += d.Removed
			c.RemovedLines += d.RemovedLines
		default:
			return false
		}
		out[i] = c
		shift += d.Inserted - d.Removed
	}
	copy(old, out)
	return true
}

// New returns a buffer holding text. The buffer takes ownership of text:
// the caller must not modify it afterwards.
func New(text []byte) *Buffer {
	b := new(Buffer)
	b.cur.root = build(chunk(text, -1))
	b.clean = weak.Make(b.cur.root)
	return b
}

// NewString returns a buffer holding s, which it keeps as InsertString does.
func NewString(s string) *Buffer {
	if len(s) < sharedText {
		return New([]byte(s))
	}
	return New(stringBytes(s))
}

// NewFromReader returns a buffer holding everything read from r.
func NewFromReader(r io.Reader) (*Buffer, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return New(data), nil
}

// Snapshot returns the current text as an unchanging Snapshot, in O(1).
func (b *Buffer) Snapshot() Snapshot { return b.cur }

// stringBytes returns the bytes of s, which nothing may write to. Nothing in
// this package writes to the bytes of a piece.
func stringBytes(s string) []byte { return unsafe.Slice(unsafe.StringData(s), len(s)) }

// Insert inserts text at off.
func (b *Buffer) Insert(off int, text []byte) {
	b.edit(off, 0, text, kindType)
}

// InsertString inserts s at off. A long string, of a megabyte and more, isn't
// copied, so it costs no memory beside the string itself. One that was made of
// bytes with package unsafe must keep them as they are for as long as the
// Buffer, or a Snapshot of it, is in use.
func (b *Buffer) InsertString(off int, s string) {
	b.editString(off, 0, s, kindType)
}

// Delete removes n bytes at off.
func (b *Buffer) Delete(off, n int) {
	b.edit(off, n, nil, kindDelete)
}

// Replace replaces n bytes at off with text.
func (b *Buffer) Replace(off, n int, text []byte) {
	b.edit(off, n, text, kindOther)
}

// ReplaceString replaces n bytes at off with s, which it keeps as
// InsertString does.
func (b *Buffer) ReplaceString(off, n int, s string) {
	b.editString(off, n, s, kindOther)
}

// SetText replaces the whole text with text, as one undo step. Marks move
// to offset 0 or to the end, by their bias.
func (b *Buffer) SetText(text []byte) {
	b.edit(0, b.Len(), text, kindOther)
}

// Apply makes several edits as one undo step, the way multiple cursors or
// a list of language-server text edits need. Every offset refers to the
// text before any of the edits. Edits may come in any order but must not
// overlap; inserts at the same offset are made in the order given.
// Watchers see the changes in ascending order, each relative to the text
// after the ones before it.
func (b *Buffer) Apply(edits []Edit) error {
	idx := make([]int, len(edits))
	for i := range idx {
		idx[i] = i
	}
	slices.SortStableFunc(idx, func(x, y int) int { return cmp.Compare(edits[x].Off, edits[y].Off) })
	n := b.Len()
	prevEnd := 0
	for _, i := range idx {
		e := edits[i]
		if e.Off < 0 || e.Len < 0 || e.Off > n || e.Len > n-e.Off {
			panic("buffer: edit out of range")
		}
		if e.Off < prevEnd {
			return ErrOverlap
		}
		prevEnd = e.Off + e.Len
	}
	b.BeginGroup()
	delta := 0
	for _, i := range idx {
		e := edits[i]
		b.edit(e.Off+delta, e.Len, e.Text, kindOther)
		delta += len(e.Text) - e.Len
	}
	b.EndGroup()
	return nil
}

func (b *Buffer) edit(off, n int, text []byte, kind stepKind) {
	b.editShared(off, n, text, kind, false)
}

// sharedText is the length from which an inserted string is used where it
// is, rather than copied: a file that an app holds as a string, and that an
// editor and its highlighter each have a Buffer of, is then in memory once.
// Shorter ones are copied, as they may be small parts of a long string, which
// they would keep.
const sharedText = 1 << 20

func (b *Buffer) editString(off, n int, s string, kind stepKind) {
	b.editShared(off, n, stringBytes(s), kind, len(s) >= sharedText)
}

// editShared is edit. With shared set text never changes, and is kept.
func (b *Buffer) editShared(off, n int, text []byte, kind stepKind, shared bool) {
	if off < 0 || n < 0 || off+n > b.Len() || off+n < off {
		panic("buffer: edit out of range")
	}
	if n == 0 && len(text) == 0 {
		return
	}
	old := b.cur.root
	c := Change{Off: off, Removed: n, Inserted: len(text)}
	c.Line = countNL(old, off)
	if n > 0 {
		c.RemovedLines = countNL(old, off+n) - c.Line
	}
	c.InsertedLines = bytes.Count(text, nl)

	l, rest := split(old, off)
	_, r := split(rest, n)
	if shared {
		l = join2(l, build(chunk(text, -1)))
	} else if len(text) > 0 {
		l = b.appendText(l, text)
	}
	b.cur.root = join2(l, r)

	switch {
	case kind == kindTypeOver:
		kind = kindType
	case n > 0 && len(text) > 0:
		kind = kindOther
	}
	if kind == kindType && c.InsertedLines > 0 {
		kind = kindOther
	}
	b.record(old, c, kind)
	b.applied([]Change{c})
}

// addBlock is the size of each block of the add area, where inserted
// text is kept. A new block is started when the current one is full,
// rather than growing it by copying: pieces hold slices of their block,
// so a block lives as long as some version of the text (the current one
// or an undo step) uses it, and no longer.
var addBlock = 64 << 10

// appendText adds text to the add area and returns l followed by it,
// extending l's last piece when it ends where the add area ends. Text
// longer than a quarter block (a pasted or loaded file, SetText) gets
// an allocation of its own instead, freed with the last version that
// holds it.
func (b *Buffer) appendText(l *node, text []byte) *node {
	if len(text) > addBlock/4 {
		own := make([]byte, len(text))
		copy(own, text)
		return join2(l, build(chunk(own, -1)))
	}
	if len(b.add)+len(text) > cap(b.add) {
		// addOff counts from the start of the first block, so a piece
		// of an old block never looks like it ends where this one does.
		b.addBase += len(b.add)
		b.add = make([]byte, 0, addBlock)
	}
	at := len(b.add)
	start := b.addBase + at
	b.add = append(b.add, text...)
	if l != nil {
		l2, last := splitLast(l)
		if last.addOff >= b.addBase && last.addOff+len(last.data) == start && len(last.data)+len(text) <= maxPiece {
			ext := piece{
				data:   b.add[last.addOff-b.addBase : at+len(text)],
				addOff: last.addOff,
				nl:     last.nl + bytes.Count(text, nl),
			}
			return join(l2, ext, nil)
		}
	}
	return join2(l, build(chunk(b.add[at:], start)))
}

func (b *Buffer) record(before *node, c Change, kind stepKind) {
	b.redo = b.redo[:0]
	if b.depth > 0 {
		b.group.changes = append(b.group.changes, c)
		b.group.after = b.cur.root
		return
	}
	if b.MergeTyping && !b.sealed && kind != kindOther && len(b.undo) > 0 {
		top := &b.undo[len(b.undo)-1]
		if top.kind == kind && len(top.changes) == 1 {
			p := &top.changes[0]
			switch {
			case kind == kindType && c.Off == p.Off+p.Inserted:
				p.Inserted += c.Inserted
				top.after = b.cur.root
				return
			case kind == kindDelete && c.Off+c.Removed == p.Off:
				p.Off = c.Off
				p.Line = c.Line
				p.Removed += c.Removed
				p.RemovedLines += c.RemovedLines
				top.after = b.cur.root
				return
			case kind == kindDelete && c.Off == p.Off:
				p.Removed += c.Removed
				p.RemovedLines += c.RemovedLines
				top.after = b.cur.root
				return
			}
		}
	}
	b.sealed = kind == kindOther
	b.push(step{before: before, after: b.cur.root, changes: []Change{c}, kind: kind})
}

func (b *Buffer) push(s step) {
	if join := b.join; join && len(b.undo) > 0 {
		b.join = false
		top := &b.undo[len(b.undo)-1]
		top.after, top.kind = s.after, kindOther
		top.changes = append(slices.Clip(top.changes), s.changes...)
		return
	}
	b.undo = append(b.undo, s)
	if b.UndoLimit > 0 && len(b.undo) > b.UndoLimit {
		k := len(b.undo) - b.UndoLimit
		clear(b.undo[:k])
		b.undo = slices.Delete(b.undo, 0, k)
	}
}

// applied moves marks, bumps the version and tells watchers.
func (b *Buffer) applied(cs []Change) {
	b.cur.version++
	for _, c := range cs {
		for _, m := range b.marks {
			m.adjust(c)
		}
	}
	if len(b.editWs) > 0 {
		b.batch = append(b.batch, cs...)
	}
	if len(b.watchers) > 0 {
		ws := slices.Clone(b.watchers)
		for _, c := range cs {
			for _, w := range ws {
				w.f(c)
			}
		}
	}
	if b.depth == 0 {
		b.flushEdits()
	}
}

// flushEdits tells the edit watchers about the changes of the edit call
// that just ended.
func (b *Buffer) flushEdits() {
	if len(b.batch) == 0 {
		return
	}
	cs := b.batch
	b.batch = nil
	for _, w := range slices.Clone(b.editWs) {
		w.f(cs)
	}
}

// BeginGroup starts a group: every edit until the matching EndGroup forms
// one undo step. Groups nest; only the outermost one makes a step.
func (b *Buffer) BeginGroup() {
	if b.depth == 0 {
		b.group = &step{before: b.cur.root, after: b.cur.root}
	}
	b.depth++
}

// EndGroup ends the group started by the matching BeginGroup. It panics
// if no group is open.
func (b *Buffer) EndGroup() {
	if b.depth == 0 {
		panic("buffer: EndGroup without BeginGroup")
	}
	b.depth--
	if b.depth > 0 {
		return
	}
	g := b.group
	b.group = nil
	if len(g.changes) > 0 {
		b.push(*g)
		b.sealed = true
	}
	b.flushEdits()
}

// Group runs f with a group open, so its edits form one undo step.
func (b *Buffer) Group(f func()) {
	b.BeginGroup()
	defer b.EndGroup()
	f()
}

// Seal ends the current run of merged typing (see MergeTyping): the next
// edit starts a new undo step.
func (b *Buffer) Seal() { b.sealed = true }

// SetClean marks the current text as the saved one: call it after saving
// or loading the document. IsClean then reports true until the text
// changes, and again whenever undo or redo brings this state back. It ends
// a run of merged typing, as Seal does, so that undo stops here. The mark
// costs nothing to keep: it holds no copy of the text, nor the text itself
// once the undo steps that lead to it are gone. Watchers are not told.
//
// Experimental: new in 1.4.
func (b *Buffer) SetClean() {
	b.Seal()
	b.clean = weak.Make(b.cur.root)
}

// IsClean reports whether the text is in the state last marked with
// SetClean; a new Buffer is clean. It takes the same short time for any
// text, as it does not compare it: text that is typed again by hand counts
// as a change, unless it is empty.
//
// Experimental: new in 1.4.
func (b *Buffer) IsClean() bool {
	if b.cur.root == nil {
		return b.clean == weak.Pointer[node]{} // not Value, nil also for a mark that is gone
	}
	return b.clean.Value() == b.cur.root
}

// CanUndo reports whether there is a step to undo.
func (b *Buffer) CanUndo() bool { return len(b.undo) > 0 }

// CanRedo reports whether there is a step to redo.
func (b *Buffer) CanRedo() bool { return len(b.redo) > 0 }

// Undo reverts the last undo step and returns the changes it made, in the
// order made, or nil if there was nothing to undo. Undo closes any open
// group first.
func (b *Buffer) Undo() []Change {
	b.closeGroups()
	if len(b.undo) == 0 {
		return nil
	}
	s := b.undo[len(b.undo)-1]
	b.undo = b.undo[:len(b.undo)-1]
	b.cur.root = s.before
	cs := make([]Change, len(s.changes))
	for i, c := range s.changes {
		cs[len(cs)-1-i] = c.inverse()
	}
	b.redo = append(b.redo, s)
	b.sealed = true
	b.applied(cs)
	return cs
}

// Redo makes the last undone step again and returns its changes, or nil
// if there was nothing to redo. Any edit other than Undo and Redo clears
// the steps that can be redone.
func (b *Buffer) Redo() []Change {
	b.closeGroups()
	if len(b.redo) == 0 {
		return nil
	}
	s := b.redo[len(b.redo)-1]
	b.redo = b.redo[:len(b.redo)-1]
	b.cur.root = s.after
	b.undo = append(b.undo, s)
	b.sealed = true
	cs := slices.Clone(s.changes)
	b.applied(cs)
	return cs
}

// ClearHistory forgets every undo and redo step.
func (b *Buffer) ClearHistory() {
	b.undo, b.redo = nil, nil
	b.sealed = true
}

func (b *Buffer) closeGroups() {
	for b.depth > 0 {
		b.EndGroup()
	}
}

// Watch registers f to be called after every change, including those made
// by Undo and Redo. When one call makes several changes, f is called once
// for each, in order, after all of them are made. f must not edit the
// buffer. The returned function unregisters f.
func (b *Buffer) Watch(f func(Change)) (cancel func()) {
	b.nextID++
	id := b.nextID
	b.watchers = append(b.watchers, watcher{id, f})
	return func() {
		b.watchers = slices.DeleteFunc(b.watchers, func(w watcher) bool { return w.id == id })
	}
}

// WatchEdits registers f to be called once per edit call (Insert,
// Delete, Replace, SetText, Apply, Undo, Redo, or the end of the
// outermost group), with all of that call's changes in the order made,
// each relative to the text after the ones before it, after all of them
// are made: Snapshot then holds the text after the last. A language
// server client uses it to send one batch of changes per edit. f must
// not edit the buffer, and must not keep cs. The returned function
// unregisters f.
func (b *Buffer) WatchEdits(f func(cs []Change)) (cancel func()) {
	b.nextID++
	id := b.nextID
	b.editWs = append(b.editWs, editWatcher{id, f})
	return func() {
		b.editWs = slices.DeleteFunc(b.editWs, func(w editWatcher) bool { return w.id == id })
		if len(b.editWs) == 0 {
			b.batch = nil
		}
	}
}

// The read methods below are shorthands for the same methods on
// b.Snapshot().

// Len returns the length of the text in bytes.
func (b *Buffer) Len() int { return b.cur.Len() }

// Version returns a number that changes with every change to the text.
func (b *Buffer) Version() uint64 { return b.cur.version }

// LineCount returns the number of lines; see Snapshot.LineCount.
func (b *Buffer) LineCount() int { return b.cur.LineCount() }

// Bytes returns a copy of the text.
func (b *Buffer) Bytes() []byte { return b.cur.Bytes() }

// String returns the text.
func (b *Buffer) String() string { return b.cur.String() }

// Slice returns a copy of the bytes in [start, end).
func (b *Buffer) Slice(start, end int) []byte { return b.cur.Slice(start, end) }

// ReadAt implements io.ReaderAt.
func (b *Buffer) ReadAt(p []byte, off int64) (int, error) { return b.cur.ReadAt(p, off) }

// WriteTo implements io.WriterTo.
func (b *Buffer) WriteTo(w io.Writer) (int64, error) { return b.cur.WriteTo(w) }

// ByteAt returns the byte at off. It panics if off is out of range.
func (b *Buffer) ByteAt(off int) byte { return b.cur.ByteAt(off) }

// RuneAt decodes the rune at off; see Snapshot.RuneAt.
func (b *Buffer) RuneAt(off int) (rune, int) { return b.cur.RuneAt(off) }

// LineStart returns the offset where line starts.
func (b *Buffer) LineStart(line int) int { return b.cur.LineStart(line) }

// LineEnd returns the offset where line's content ends; see
// Snapshot.LineEnd.
func (b *Buffer) LineEnd(line int) int { return b.cur.LineEnd(line) }

// Line returns a copy of line's content without its terminator.
func (b *Buffer) Line(line int) []byte { return b.cur.Line(line) }

// LineOf returns the line that holds off.
func (b *Buffer) LineOf(off int) int { return b.cur.LineOf(off) }

// Pos returns the line and byte column of off.
func (b *Buffer) Pos(off int) Pos { return b.cur.Pos(off) }

// Offset returns the offset of a line and byte column; see
// Snapshot.Offset.
func (b *Buffer) Offset(p Pos) int { return b.cur.Offset(p) }

// Index returns the offset of the first sep at or after from, or -1.
func (b *Buffer) Index(sep []byte, from int) int { return b.cur.Index(sep, from) }

// NewReader returns a reader of the current text from off; see
// Snapshot.NewReader. Later edits do not affect it.
func (b *Buffer) NewReader(off int) *Reader { return b.cur.NewReader(off) }
