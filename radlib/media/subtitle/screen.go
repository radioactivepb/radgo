package subtitle

// Closed captions and teletext subtitles are not a list of cues: they are a
// screen that is written on and cleared, and what is on it is known only as it
// comes. Their decoders give TextScreens; this file has them and what makes
// cues of a grid of characters.

import (
	"image/color"
	"math"
	"strings"
	"time"
)

// TextScreen is what closed captions or teletext subtitles show from a time
// on. It takes the place of the TextScreen before it of the same Channel.
//
// Experimental: new in 1.5.
type TextScreen struct {
	// Channel says which captions these are; 0 for teletext.
	Channel CaptionChannel
	Start   time.Duration
	// Cues is what to show; none clears the screen. They begin at Start and
	// end 16 seconds later, when a receiver gives up on captions that
	// nothing has taken away; end them at the Start of the next TextScreen.
	Cues []Cue
}

// textHold is how long a screen stays when nothing takes its place.
const textHold = 16 * time.Second

// maxScreens bounds the TextScreens that one packet gives. A damaged or
// hostile one could ask for one at every byte.
const maxScreens = 64

// cell is a character of a screen; r is 0 where nothing was written.
type cell struct {
	r     rune
	style Style
}

// gridRow is a row of a screen that has something to show.
type gridRow struct {
	at     int // the row, 0 at the top
	height int // in rows: 2 for teletext's double height
	cells  []cell
}

// grid says where the cells of a screen lie on the picture. Captions and
// teletext keep to the middle of it, as old sets cut off the edges.
type grid struct{ rows, cols int }

const safeEdge, safeSize = 0.1, 0.8

// ink returns the first column of a row that has a character, and the one
// past the last: 0, 0 for an empty row.
func ink(cells []cell) (from, to int) {
	from = -1
	for i, c := range cells {
		if c.r != 0 && c.r != ' ' {
			if from < 0 {
				from = i
			}
			to = i + 1
		}
	}
	return max(from, 0), to
}

// cues makes a cue of every run of rows that touch each other. The rows must
// be in order from the top.
func (g grid) cues(rows []gridRow, start time.Duration) []Cue {
	var out []Cue
	var block []gridRow
	flush := func() {
		if len(block) > 0 {
			out = append(out, g.cue(block, start))
			block = block[:0]
		}
	}
	for _, r := range rows {
		if _, to := ink(r.cells); to == 0 {
			continue
		}
		if n := len(block); n > 0 && r.at > block[n-1].at+block[n-1].height {
			flush()
		}
		block = append(block, r)
	}
	flush()
	return out
}

func (g grid) cue(rows []gridRow, start time.Duration) Cue {
	// Lines that stand in the middle of the screen are centred, which holds
	// with any font; other lines keep their columns.
	centred, left := true, g.cols
	for _, r := range rows {
		from, to := ink(r.cells)
		left = min(left, from)
		centred = centred && math.Abs(float64(from-(g.cols-to))) <= 3
	}
	var b builder
	for i, r := range rows {
		from, to := ink(r.cells)
		if i > 0 {
			b.add("\n", b.last())
		}
		if !centred && from > left {
			b.add(strings.Repeat("\u00a0", from-left), Style{})
		}
		for _, c := range r.cells[from:to] {
			if c.r == 0 {
				b.add(" ", c.style)
			} else {
				b.add(string(c.r), c.style)
			}
		}
	}
	first, last := rows[0].at, rows[len(rows)-1].at+rows[len(rows)-1].height
	c := Cue{Start: start, End: start + textHold}
	// A block in the lower half hangs from its last line, so that larger
	// letters grow upwards and stay on the picture.
	x, y := safeEdge+float64(left)*safeSize/float64(g.cols), safeEdge+float64(first)*safeSize/float64(g.rows)
	c.Align = TopLeft
	if first+last > g.rows {
		c.Align, y = BottomLeft, safeEdge+float64(last)*safeSize/float64(g.rows)
	}
	if centred {
		c.Align, x = c.Align+1, 0.5
	}
	c.Position = &Point{X: x, Y: y}
	b.plain(&c)
	return c
}

// last returns the style of the text added last.
func (b *builder) last() Style {
	if len(b.runs) == 0 {
		return Style{}
	}
	return b.runs[len(b.runs)-1].style
}

// plain puts the text and the runs into c as they are, without the trimming
// that finish does: here spaces place the words.
func (b *builder) plain(c *Cue) {
	c.Text = b.text.String()
	styled := false
	for _, r := range b.runs {
		styled = styled || r.style != Style{}
	}
	if !styled {
		return
	}
	from := 0
	c.Runs = make([]Run, 0, len(b.runs)) // screens are kept by the thousand
	for _, r := range b.runs {
		c.Runs = append(c.Runs, Run{c.Text[from:r.end], r.style})
		from = r.end
	}
}

// boxColor is behind the letters of captions and teletext.
var boxColor = color.NRGBA{A: 0xc0}

// sameCues reports whether two screens look the same.
func sameCues(a, b []Cue) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := &a[i], &b[i]
		if x.Text != y.Text || x.Align != y.Align || len(x.Runs) != len(y.Runs) ||
			x.Position != nil && y.Position != nil && *x.Position != *y.Position {
			return false
		}
		for k := range x.Runs {
			if x.Runs[k] != y.Runs[k] {
				return false
			}
		}
	}
	return true
}
