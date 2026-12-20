// Package live keeps a region of rows at the bottom of a terminal's
// output and redraws it in place: the line editor's prompt and text, or
// progress bars. Output written above the region with WriteAbove scrolls
// up and the region is drawn again below it.
//
// Rows are written with explicit line breaks, never by letting the
// terminal wrap, so the region knows how many rows it holds. Callers cut
// long lines into rows of at most the terminal width (ansi.Cut).
package live

import (
	"io"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/ansi"
)

// Region is the live rows. It is not safe for concurrent use.
type Region struct {
	w     io.Writer
	cols  int
	model ansi.Model
	rows  []string // as last drawn
	crow  int      // cursor row and column within the region
	ccol  int
	up    int // rows from the cursor up to the region's top
}

// New returns an empty Region that writes to w, for a terminal cols
// cells wide that counts width with model m.
func New(w io.Writer, cols int, m ansi.Model) *Region {
	return &Region{w: w, cols: max(cols, 1), model: m}
}

// Cols returns the width the region was last told.
func (r *Region) Cols() int { return r.cols }

func csi(b *strings.Builder, n int, final byte) {
	if n <= 0 {
		return
	}
	b.WriteString("\x1b[")
	if n > 1 {
		b.WriteString(strconv.Itoa(n))
	}
	b.WriteByte(final)
}

// clear moves to the region's top-left cell and erases from there to the
// end of the screen.
func (r *Region) clear(b *strings.Builder) {
	b.WriteByte('\r')
	csi(b, r.up, 'A')
	b.WriteString("\x1b[J")
	r.up = 0
}

// draw writes rows from the region's top and puts the cursor at (crow,
// ccol).
func (r *Region) draw(b *strings.Builder) {
	for i, row := range r.rows {
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString(row)
	}
	last := max(len(r.rows)-1, 0)
	csi(b, last-r.crow, 'A')
	b.WriteByte('\r')
	csi(b, r.ccol, 'C')
	r.up = r.crow
}

// Draw replaces the region's rows and puts the cursor at row crow,
// column ccol (cells) within them. Each row must fit the width.
func (r *Region) Draw(rows []string, crow, ccol int) error {
	var b strings.Builder
	r.clear(&b)
	r.rows = append(r.rows[:0], rows...)
	r.crow = min(max(crow, 0), max(len(rows)-1, 0))
	r.ccol = max(ccol, 0)
	r.draw(&b)
	_, err := io.WriteString(r.w, b.String())
	return err
}

// WriteAbove writes p above the region and draws the region again below
// it. Line feeds in p are written as CR LF, so it works in raw mode, and
// a missing final line feed is added.
func (r *Region) WriteAbove(p []byte) error {
	var b strings.Builder
	r.clear(&b)
	s := strings.ReplaceAll(strings.ReplaceAll(string(p), "\r\n", "\n"), "\n", "\r\n")
	b.WriteString(s)
	if !strings.HasSuffix(s, "\n") {
		b.WriteString("\r\n")
	}
	r.draw(&b)
	_, err := io.WriteString(r.w, b.String())
	return err
}

// Clear erases the region and leaves the cursor where it started. The
// region is empty afterwards.
func (r *Region) Clear() error {
	var b strings.Builder
	r.clear(&b)
	r.rows, r.crow, r.ccol = nil, 0, 0
	_, err := io.WriteString(r.w, b.String())
	return err
}

// Done leaves the rows on the screen as ordinary output and puts the
// cursor at the start of the line below them. The region is empty
// afterwards.
func (r *Region) Done() error {
	var b strings.Builder
	if len(r.rows) > 0 {
		csi(&b, len(r.rows)-1-r.crow, 'B')
		b.WriteString("\r\n")
	}
	r.rows, r.crow, r.ccol, r.up = nil, 0, 0, 0
	_, err := io.WriteString(r.w, b.String())
	return err
}

// Resize tells the region the terminal is now cols cells wide. Terminals
// that reflow (Konsole, Windows Terminal, kitty, VTE, iTerm2) re-wrap the
// rows already drawn, so the rows above the cursor may now take more
// screen rows; the next draw goes up that far before it clears. On a
// terminal that does not reflow (xterm) the next draw may also clear rows
// of earlier output just above the region.
func (r *Region) Resize(cols int) {
	cols = max(cols, 1)
	if cols != r.cols {
		up := 0
		for i := 0; i < r.crow && i < len(r.rows); i++ {
			up += max(1, (ansi.Width(r.rows[i], r.model)+cols-1)/cols)
		}
		up += r.ccol / cols
		r.up = up
	}
	r.cols = cols
}
