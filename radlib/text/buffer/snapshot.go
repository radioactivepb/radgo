package buffer

import (
	"bytes"
	"io"
	"iter"
	"math"
	"unicode/utf16"
	"unicode/utf8"
)

// A Snapshot is an unchanging copy of a buffer's text at one moment.
// Taking one costs O(1) and shares memory with the buffer. Snapshots are
// values: they are safe to copy, to keep, and to read from any number of
// goroutines while the buffer goes on being edited.
//
// The zero Snapshot is empty text.
//
// Offsets are byte offsets into the UTF-8 text. Methods that take an
// offset or a line clamp it to the valid range rather than panic, except
// where noted.
type Snapshot struct {
	root    *node
	version uint64
}

// Pos is a position as a zero-based line and column. Col counts bytes from
// the start of the line unless a method says otherwise.
type Pos struct {
	Line, Col int
}

// A Unit is what a column counts.
type Unit int

const (
	Bytes Unit = iota // UTF-8 bytes
	Runes             // Unicode code points
	UTF16             // UTF-16 code units, as the Language Server Protocol counts by default
	// Graphemes counts grapheme clusters, what a reader sees as one
	// character (UAX #29): a letter with its accents, an emoji sequence, a
	// tab. It is the column to show people.
	//
	// Experimental: new in 1.4.
	Graphemes
)

func (s Snapshot) clamp(off int) int {
	return min(max(off, 0), size(s.root))
}

// Len returns the length of the text in bytes.
func (s Snapshot) Len() int { return size(s.root) }

// Version returns the buffer version the snapshot was taken at. Every
// change to a buffer, including undo and redo, gives it a new version.
func (s Snapshot) Version() uint64 { return s.version }

// LineCount returns the number of lines. Lines are separated by '\n', so
// text with n newlines has n+1 lines; empty text has one empty line.
func (s Snapshot) LineCount() int { return lines(s.root) + 1 }

// Bytes returns a copy of the whole text.
func (s Snapshot) Bytes() []byte { return s.Slice(0, s.Len()) }

// String returns the whole text.
func (s Snapshot) String() string { return string(s.Bytes()) }

// Slice returns a copy of the bytes in [start, end).
func (s Snapshot) Slice(start, end int) []byte {
	start, end = s.clamp(start), s.clamp(end)
	if start >= end {
		return []byte{}
	}
	out := make([]byte, 0, end-start)
	walk(s.root, start, end, func(b []byte) bool {
		out = append(out, b...)
		return true
	})
	return out
}

// Chunks yields the text in [start, end) as consecutive byte slices,
// without copying. The slices are shared with the buffer and must not be
// modified.
func (s Snapshot) Chunks(start, end int) iter.Seq[[]byte] {
	start, end = s.clamp(start), s.clamp(end)
	return func(yield func([]byte) bool) {
		walk(s.root, start, end, yield)
	}
}

// ChunksBackward is Chunks from the end of the range to its start. Each
// slice is still in forward byte order.
func (s Snapshot) ChunksBackward(start, end int) iter.Seq[[]byte] {
	start, end = s.clamp(start), s.clamp(end)
	return func(yield func([]byte) bool) {
		walkBack(s.root, start, end, yield)
	}
}

// ReadAt implements io.ReaderAt.
func (s Snapshot) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errNegative
	}
	if off >= int64(s.Len()) {
		if len(p) == 0 {
			return 0, nil
		}
		return 0, io.EOF
	}
	n := 0
	walk(s.root, int(off), int(min(off+int64(len(p)), int64(s.Len()))), func(b []byte) bool {
		n += copy(p[n:], b)
		return true
	})
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// WriteTo implements io.WriterTo, writing the whole text.
func (s Snapshot) WriteTo(w io.Writer) (int64, error) {
	var total int64
	var err error
	walk(s.root, 0, s.Len(), func(b []byte) bool {
		var n int
		n, err = w.Write(b)
		total += int64(n)
		return err == nil
	})
	return total, err
}

// ByteAt returns the byte at off. It panics if off is out of range.
func (s Snapshot) ByteAt(off int) byte {
	if off < 0 || off >= s.Len() {
		panic("buffer: offset out of range")
	}
	p, base := at(s.root, off)
	return p.data[off-base]
}

// RuneAt decodes the rune that starts at off and returns it and its length
// in bytes. At the end of the text it returns (utf8.RuneError, 0); for an
// invalid encoding, (utf8.RuneError, 1).
func (s Snapshot) RuneAt(off int) (rune, int) {
	off = s.clamp(off)
	if off == s.Len() {
		return utf8.RuneError, 0
	}
	p, base := at(s.root, off)
	if d := p.data[off-base:]; len(d) >= utf8.UTFMax || utf8.FullRune(d) {
		return utf8.DecodeRune(d)
	}
	var buf [utf8.UTFMax]byte
	n, _ := s.ReadAt(buf[:], int64(off))
	return utf8.DecodeRune(buf[:n])
}

// RuneBefore decodes the rune that ends at off, as utf8.DecodeLastRune
// does. At the start of the text it returns (utf8.RuneError, 0).
func (s Snapshot) RuneBefore(off int) (rune, int) {
	off = s.clamp(off)
	if off == 0 {
		return utf8.RuneError, 0
	}
	start := max(off-utf8.UTFMax, 0)
	var buf [utf8.UTFMax]byte
	n, _ := s.ReadAt(buf[:off-start], int64(start))
	return utf8.DecodeLastRune(buf[:n])
}

// LineStart returns the offset of the first byte of line.
func (s Snapshot) LineStart(line int) int {
	if line <= 0 {
		return 0
	}
	if line > lines(s.root) {
		line = lines(s.root)
		if line == 0 {
			return 0
		}
	}
	return nthNL(s.root, line) + 1
}

// LineEnd returns the offset just past the last byte of line's content:
// the offset of its "\n", or of "\r\n" when the line ends that way, or the
// end of the text for the last line.
func (s Snapshot) LineEnd(line int) int {
	if line < 0 {
		line = 0
	}
	if line >= lines(s.root) {
		return s.Len()
	}
	e := nthNL(s.root, line+1)
	if e > 0 && s.ByteAt(e-1) == '\r' {
		e--
	}
	return e
}

// LineEndFull returns the offset just past line's terminator, which is the
// start of the next line, or the end of the text for the last line.
func (s Snapshot) LineEndFull(line int) int {
	if line < 0 {
		line = 0
	}
	if line >= lines(s.root) {
		return s.Len()
	}
	return nthNL(s.root, line+1) + 1
}

// Line returns a copy of line's content without its terminator.
func (s Snapshot) Line(line int) []byte {
	return s.Slice(s.LineStart(line), s.LineEnd(line))
}

// LinesIn yields lines first through last-1 (clamped), each without
// its terminator, as a line number and a copy of its content.
func (s Snapshot) LinesIn(first, last int) iter.Seq2[int, []byte] {
	first = max(first, 0)
	last = min(last, s.LineCount())
	return func(yield func(int, []byte) bool) {
		for i := first; i < last; i++ {
			if !yield(i, s.Line(i)) {
				return
			}
		}
	}
}

// LineOf returns the line that holds off. An offset just past a "\n"
// belongs to the next line.
func (s Snapshot) LineOf(off int) int {
	return countNL(s.root, s.clamp(off))
}

// Pos returns the line and byte column of off.
func (s Snapshot) Pos(off int) Pos {
	off = s.clamp(off)
	l := s.LineOf(off)
	return Pos{l, off - s.LineStart(l)}
}

// Offset returns the offset of p, a line and byte column. A line past the
// end means the end of the text; a column past the line's content means
// the end of the content.
func (s Snapshot) Offset(p Pos) int {
	if p.Line < 0 {
		return 0
	}
	if p.Line >= s.LineCount() {
		return s.Len()
	}
	st := s.LineStart(p.Line)
	return st + min(max(p.Col, 0), s.LineEnd(p.Line)-st)
}

// PosUnits is Pos with the column counted in u. A column in the middle of
// an invalid UTF-8 sequence counts each byte as one rune (U+FFFD). With
// Graphemes, an offset inside a cluster gives the cluster's own column, and
// one between "\r" and "\n" gives the column of the line's end.
func (s Snapshot) PosUnits(off int, u Unit) Pos {
	p := s.Pos(off)
	if u == Bytes || p.Col == 0 {
		return p
	}
	st := s.LineStart(p.Line)
	if u == Graphemes {
		_, p.Col = s.graphemes(st, s.LineEnd(p.Line), s.clamp(off), math.MaxInt)
		return p
	}
	p.Col = countUnits(s.Slice(st, st+p.Col), u)
	return p
}

// OffsetUnits is Offset with p.Col counted in u. A column that falls
// inside a UTF-16 surrogate pair rounds down to the start of the rune. The
// offset of a Graphemes column is always the start of a cluster or the end
// of the line.
func (s Snapshot) OffsetUnits(p Pos, u Unit) int {
	if u == Bytes {
		return s.Offset(p)
	}
	if p.Line < 0 {
		return 0
	}
	if p.Line >= s.LineCount() {
		return s.Len()
	}
	st := s.LineStart(p.Line)
	if u == Graphemes {
		off, _ := s.graphemes(st, s.LineEnd(p.Line), s.Len(), p.Col)
		return off
	}
	line := s.Slice(st, s.LineEnd(p.Line))
	col, i := 0, 0
	for i < len(line) && col < p.Col {
		r, n := utf8.DecodeRune(line[i:])
		w := 1
		if u == UTF16 && utf16.RuneLen(r) == 2 {
			w = 2
		}
		if col+w > p.Col {
			break
		}
		col += w
		i += n
	}
	return st + i
}

// graphemes counts the grapheme clusters from start, where one begins, to
// end, and stops before the cluster that would reach past limit or be more
// than most. It returns where it stopped and how many it counted.
func (s Snapshot) graphemes(start, end, limit, most int) (off, n int) {
	off = start
	s.clusters(start, end, func(g []byte, run bool) bool {
		room := min(limit-off, most-n) // in a run, a byte is a cluster
		switch {
		case run:
			k := max(0, min(len(g), room))
			off += k
			n += k
			return k == len(g)
		case len(g) > limit-off || n >= most:
			return false
		}
		off += len(g)
		n++
		return true
	})
	return off, n
}

func countUnits(b []byte, u Unit) int {
	if u == Runes {
		return utf8.RuneCount(b)
	}
	n := 0
	for len(b) > 0 {
		r, sz := utf8.DecodeRune(b)
		if utf16.RuneLen(r) == 2 {
			n += 2
		} else {
			n++
		}
		b = b[sz:]
	}
	return n
}

// Index returns the offset of the first occurrence of sep at or after
// from, or -1.
func (s Snapshot) Index(sep []byte, from int) int {
	from = s.clamp(from)
	if len(sep) == 0 {
		return from
	}
	// Search each chunk, and also the last len(sep)-1 bytes of the text
	// before it joined to its start, so that matches across chunk edges
	// are found.
	k := len(sep) - 1
	var tail []byte
	off, found := from, -1
	walk(s.root, from, s.Len(), func(b []byte) bool {
		if len(tail) > 0 {
			w := append(append([]byte(nil), tail...), b[:min(len(b), k)]...)
			if i := bytes.Index(w, sep); i >= 0 {
				found = off - len(tail) + i
				return false
			}
		}
		if i := bytes.Index(b, sep); i >= 0 {
			found = off + i
			return false
		}
		if k > 0 {
			t := append(tail, b[max(0, len(b)-k):]...)
			tail = append([]byte(nil), t[max(0, len(t)-k):]...)
		}
		off += len(b)
		return true
	})
	return found
}

// LastIndex returns the offset of the last occurrence of sep that ends at
// or before before, or -1.
func (s Snapshot) LastIndex(sep []byte, before int) int {
	before = s.clamp(before)
	if len(sep) == 0 {
		return before
	}
	// Read backwards in windows that overlap by len(sep)-1 bytes.
	const win = 32 << 10
	end := before
	for end >= len(sep) {
		start := max(0, end-win-len(sep)+1)
		b := s.Slice(start, end)
		if i := bytes.LastIndex(b, sep); i >= 0 {
			return start + i
		}
		if start == 0 {
			break
		}
		end = start + len(sep) - 1
	}
	return -1
}

// NewReader returns a reader of the text from off to the end. It
// implements io.Reader, io.ByteReader and io.RuneReader, so it can be
// passed to regexp's FindReaderIndex.
func (s Snapshot) NewReader(off int) *Reader {
	return &Reader{s: s, off: s.clamp(off)}
}

// A Reader reads a snapshot. Create one with Snapshot.NewReader or
// Buffer.NewReader.
type Reader struct {
	s   Snapshot
	off int
	cur []byte // rest of the current piece
}

// Offset returns the offset of the next byte to be read.
func (r *Reader) Offset() int { return r.off }

func (r *Reader) fill() bool {
	if len(r.cur) > 0 {
		return true
	}
	if r.off >= r.s.Len() {
		return false
	}
	p, base := at(r.s.root, r.off)
	r.cur = p.data[r.off-base:]
	return true
}

// Read implements io.Reader.
func (r *Reader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	n := 0
	for n < len(p) && r.fill() {
		k := copy(p[n:], r.cur)
		r.cur = r.cur[k:]
		r.off += k
		n += k
	}
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

// ReadByte implements io.ByteReader.
func (r *Reader) ReadByte() (byte, error) {
	if !r.fill() {
		return 0, io.EOF
	}
	c := r.cur[0]
	r.cur = r.cur[1:]
	r.off++
	return c, nil
}

// ReadRune implements io.RuneReader.
func (r *Reader) ReadRune() (rune, int, error) {
	if !r.fill() {
		return 0, 0, io.EOF
	}
	if c := r.cur[0]; c < utf8.RuneSelf {
		r.cur = r.cur[1:]
		r.off++
		return rune(c), 1, nil
	}
	var c rune
	var n int
	if utf8.FullRune(r.cur) {
		c, n = utf8.DecodeRune(r.cur)
	} else {
		c, n = r.s.RuneAt(r.off)
	}
	r.off += n
	if n <= len(r.cur) {
		r.cur = r.cur[n:]
	} else {
		r.cur = nil
	}
	return c, n, nil
}

// Seek moves the reader. It implements io.Seeker.
func (r *Reader) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = int64(r.off) + offset
	case io.SeekEnd:
		abs = int64(r.s.Len()) + offset
	default:
		return 0, errWhence
	}
	if abs < 0 {
		return 0, errNegative
	}
	r.off = int(min(abs, int64(r.s.Len())))
	r.cur = nil
	return int64(r.off), nil
}
