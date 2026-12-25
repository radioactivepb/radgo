package columns

import (
	"errors"
	"io"
	"math"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/ansi"
)

const (
	// DefaultPadding is the number of spaces between two columns when
	// Options.Padding is zero.
	DefaultPadding = 2
	// DefaultMaxRows is the number of rows held before Flush when
	// Options.MaxRows is zero.
	DefaultMaxRows = 100000
	// DefaultMaxSize is the number of bytes held before Flush when
	// Options.MaxSize is zero: 16 MiB.
	DefaultMaxSize = 16 << 20
	// MaxColumns is the largest number of cells in a row.
	MaxColumns = 1024
)

// ErrTooLarge is returned by Write and Flush when the table is over a
// limit: Options.MaxRows, Options.MaxSize or MaxColumns.
var ErrTooLarge = errors.New("columns: table too large")

// Options sets how a Writer lays out its columns. The zero value is all
// defaults.
type Options struct {
	// Padding is the number of spaces between two columns. Zero (or less)
	// means DefaultPadding. It and MinWidth count as 1<<30 when they are
	// more.
	Padding int
	// MinWidth is the least width of a column in cells, padding not
	// included. Zero means none.
	MinWidth int
	// MaxWidth is the widest a line may be, in cells. Zero (or less)
	// means no limit. When a row is wider, its last cell is wrapped at
	// word boundaries into lines that start in the same column. The
	// columns before it are never cut, and they leave it at least 10
	// cells (or MaxWidth, if that is less), so lines are longer than
	// MaxWidth when those columns take nearly all of it.
	MaxWidth int
	// Truncate cuts the last cell of a row that is wider than MaxWidth,
	// ending it with "…", instead of wrapping it. When the columns
	// before it leave no room, the whole row is cut, so no line is ever
	// wider than MaxWidth.
	Truncate bool
	// AlignRight says for each column, from the first, whether its cells
	// are aligned right, as numbers are. Columns after its end are
	// aligned left.
	AlignRight []bool
	// Model says how the output counts the cells of emoji sequences. The
	// zero value is ansi.Runes, which suits most terminals.
	Model ansi.Model
	// Plain removes escape sequences, for output that is not a terminal.
	Plain bool
	// MaxRows is the largest number of rows held before Flush. Zero (or
	// less) means DefaultMaxRows.
	MaxRows int
	// MaxSize is the largest number of bytes held before Flush, and also
	// the most that padding and repeated styling may add to them in the
	// output. Zero (or less) means DefaultMaxSize.
	MaxSize int
}

// minLast is the least room, in cells, that the last cell is wrapped to.
const minLast = 10

// maxSpace caps Options.Padding and Options.MinWidth, so that the widths
// of MaxColumns columns add up in an int64. A table that needs more
// spaces than this is over any MaxSize below it anyway.
const maxSpace = 1 << 30

// Writer lines up the cells written to it. Make one with NewWriter. It is
// for one goroutine at a time.
type Writer struct {
	w    io.Writer
	opt  Options
	buf  []byte // the text since the last Flush
	rows int    // complete rows in buf
	tabs int    // tabs in the row that is not complete
}

// NewWriter returns a Writer that writes the finished table to w at each
// Flush. A nil opt means all defaults; opt is copied.
func NewWriter(w io.Writer, opt *Options) *Writer {
	t := &Writer{w: w}
	if opt != nil {
		t.opt = *opt
		t.opt.AlignRight = slices.Clone(opt.AlignRight)
	}
	o := &t.opt
	if o.Padding <= 0 {
		o.Padding = DefaultPadding
	}
	if o.MaxRows <= 0 {
		o.MaxRows = DefaultMaxRows
	}
	if o.MaxSize <= 0 {
		o.MaxSize = DefaultMaxSize
	}
	o.Padding = min(o.Padding, maxSpace)
	o.MinWidth = min(max(o.MinWidth, 0), maxSpace)
	o.MaxWidth = max(o.MaxWidth, 0)
	return t
}

// Write adds text to the table: a tab ends a cell and a newline ("\n" or
// "\r\n") ends a row. A cell may be written in pieces. Nothing reaches the
// output before Flush. When p would take the table over a limit, Write
// keeps none of it and returns ErrTooLarge; the rows before it are still
// there, so the caller can Flush and write p again as the start of a new
// table.
func (t *Writer) Write(p []byte) (int, error) {
	if len(p) > t.opt.MaxSize-len(t.buf) {
		return 0, ErrTooLarge
	}
	rows, tabs := t.rows, t.tabs
	for _, c := range p {
		switch c {
		case '\t':
			if tabs++; tabs >= MaxColumns {
				return 0, ErrTooLarge
			}
		case '\n':
			rows++
			tabs = 0
		}
	}
	held := rows
	if len(p) > 0 && p[len(p)-1] != '\n' {
		held++ // the row that is not complete
	}
	if held > t.opt.MaxRows {
		return 0, ErrTooLarge
	}
	t.buf = append(t.buf, p...)
	t.rows, t.tabs = rows, tabs
	return len(p), nil
}

// Flush lays out the rows written since the last Flush and writes them to
// the output in one Write. A last row without a newline is written
// without one. The rows are dropped whether Flush succeeds or not, and
// the next Write starts a new table with its own column widths.
//
// Flush returns ErrTooLarge, and writes nothing, when padding and
// repeated styling would add more than Options.MaxSize bytes, or when
// one cell would be wrapped into so many lines that they take many times
// that in memory. Any other error is the output's.
func (t *Writer) Flush() error {
	if len(t.buf) == 0 {
		return nil
	}
	text := string(t.buf)
	t.buf, t.rows, t.tabs = t.buf[:0], 0, 0
	text = strings.ReplaceAll(text, "\r\n", "\n")
	out, err := layout(text, &t.opt)
	if err != nil {
		return err
	}
	n, err := io.WriteString(t.w, out)
	if err == nil && n < len(out) {
		err = io.ErrShortWrite
	}
	return err
}

// cell is one cell of a table, with its styling closed at its end.
type cell struct {
	text string
	col  int
	last bool // the last cell of its row
}

// cells yields the cells of text in order, without escape sequences when
// plain is set.
func cells(text string, plain bool, yield func(cell) bool) {
	var cur cell // the piece that Isolate has asked for last
	pieces := func(yield func(string) bool) {
		if plain {
			// Before Isolate, which would repeat styling only for it to
			// be removed.
			all := yield
			yield = func(s string) bool { return all(ansi.Strip(s)) }
		}
		for row := range strings.SplitSeq(text, "\n") {
			cur.col = 0
			for {
				i := strings.IndexByte(row, '\t')
				if cur.last = i < 0; cur.last {
					break
				}
				if !yield(row[:i]) {
					return
				}
				row = row[i+1:]
				cur.col++
			}
			if !yield(row) {
				return
			}
		}
	}
	for s := range ansi.Isolate(pieces) {
		cur.text = s
		if !yield(cur) {
			return
		}
	}
}

// right reports whether column col is aligned right.
func (o *Options) right(col int) bool {
	return col < len(o.AlignRight) && o.AlignRight[col]
}

// layout returns text as a table. Work and memory are bounded by limit,
// the size of text plus Options.MaxSize: everything built on the way is
// counted against it before it is made.
func layout(text string, o *Options) (string, error) {
	body, ended := strings.CutSuffix(text, "\n")
	limit := int64(len(text)) + int64(min(o.MaxSize, math.MaxInt-len(text)))

	// widths[c] is the width of column c. Only cells that are padded
	// count.
	var widths []int
	var size int64
	for c := range func(yield func(cell) bool) { cells(body, o.Plain, yield) } {
		if size += int64(len(c.text)); size > limit {
			return "", ErrTooLarge
		}
		if c.col == len(widths) {
			widths = append(widths, o.MinWidth)
		}
		if !c.last || o.right(c.col) {
			widths[c.col] = max(widths[c.col], ansi.Width(c.text, o.Model))
		}
	}

	l := liner{o: o, limit: limit}
	first := true
	for c := range func(yield func(cell) bool) { cells(body, o.Plain, yield) } {
		if c.col == 0 {
			if !first {
				l.out.WriteByte('\n')
			}
			first = false
			l.start, l.pad = 0, 0
		}
		w := ansi.Width(c.text, o.Model)
		if c.last {
			l.last(c, w, widths[c.col])
			l.endRow()
		} else {
			free := int64(widths[c.col] - w)
			if o.right(c.col) {
				l.pad += free
				l.text(c.text, w)
			} else {
				l.text(c.text, w)
				l.pad += free
			}
			l.pad += int64(o.Padding)
			l.start += int64(widths[c.col]) + int64(o.Padding)
		}
		if l.over {
			return "", ErrTooLarge
		}
	}
	if ended {
		l.out.WriteByte('\n')
	}
	return l.out.String(), nil
}

// liner builds the output one row at a time.
type liner struct {
	o     *Options
	out   strings.Builder // finished rows
	row   strings.Builder // the current row
	start int64           // the column, in cells, where the next cell starts
	pad   int64           // spaces owed before the next text of the row
	used  int64           // bytes made so far
	limit int64           // the most that used may reach
	over  bool            // the limit was reached: nothing more is added
}

// charge counts n bytes and reports whether they may be made.
func (l *liner) charge(n int64) bool {
	if l.over || n > l.limit-l.used {
		l.over = true
		return false
	}
	l.used += n
	return true
}

// text adds s, which is w cells wide, after the spaces owed. The spaces
// are only written before something visible, so no line ends with them.
func (l *liner) text(s string, w int) {
	pad := int64(0)
	if w > 0 {
		pad, l.pad = l.pad, 0
		if m := int64(l.o.MaxWidth); l.o.Truncate && m > 0 && pad > m {
			// Whatever is past MaxWidth is cut anyway.
			pad = m + 1
		}
	}
	if l.charge(pad + int64(len(s))) {
		l.row.WriteString(strings.Repeat(" ", int(pad)))
		l.row.WriteString(s)
	}
}

// last adds the last cell of a row, w cells wide, in a column of width
// colw, wrapped or cut to MaxWidth.
func (l *liner) last(c cell, w, colw int) {
	o := l.o
	right := o.right(c.col)
	lines := slices.Values([]string{c.text})
	if o.MaxWidth > 0 {
		room := int64(o.MaxWidth) - l.start
		if !o.Truncate {
			room = max(room, int64(min(minLast, o.MaxWidth)))
		}
		if room >= 1 {
			n := int(room) // at most MaxWidth
			colw = min(colw, n)
			if w > n && o.Truncate {
				lines = slices.Values([]string{ansi.Truncate(c.text, n, "…", o.Model)})
			} else if w > n {
				if !l.mayWrap(c.text, w, n) {
					l.over = true
					return
				}
				lines = ansi.WrapSeq(c.text, n, o.Model)
			}
		}
	}
	first := true
	for s := range lines {
		if !first {
			if !l.charge(1) {
				return
			}
			l.row.WriteByte('\n')
			l.pad = l.start
		}
		first = false
		w := ansi.Width(s, o.Model)
		if right {
			l.pad += int64(max(colw-w, 0))
		}
		l.text(s, w)
	}
}

// mayWrap estimates whether the list of lines that wrapping s, w cells
// wide, to n cells makes is not many times the limit. The lines themselves
// are counted as they are made.
func (l *liner) mayWrap(s string, w, n int) bool {
	lines := 2*int64(w)/int64(n) + 2 // two neighbouring lines hold more than n cells
	for _, r := range s {
		switch r {
		case '\r', '\v', '\f', 0x85, 0x2028, 0x2029:
			lines++ // WrapSeq ends a line there
		}
	}
	return lines <= 1024+l.limit/4
}

// endRow moves the current row to the output.
func (l *liner) endRow() {
	s := l.row.String()
	l.row.Reset()
	if l.o.Truncate && l.o.MaxWidth > 0 && l.start >= int64(l.o.MaxWidth) {
		// The columns before the last cell left it no room.
		s = ansi.Truncate(s, l.o.MaxWidth, "…", l.o.Model)
	}
	l.out.WriteString(s)
}
