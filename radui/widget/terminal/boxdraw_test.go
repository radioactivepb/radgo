package terminal

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// boxRunes are the characters the package draws itself.
func boxRunes() (rs []rune) {
	for r := rune(0); r < 0x10000; r++ {
		if drawsBox(r) {
			rs = append(rs, r)
		}
	}
	return rs
}

// TestBoxEdges checks, for many cell sizes, that every line of a box
// character meets the cell's edge at the place its weight has there and
// nowhere else, so that lines join whatever the neighbour is.
func TestBoxEdges(t *testing.T) {
	for w := 3; w <= 34; w++ {
		for _, h := range []int{2*w - 1, 2 * w, 2*w + 3} {
			th := lineThick(h)
			if w < 3*th+2 {
				continue
			}
			for r := rune(0x2500); r < 0x2580; r++ {
				a := boxArms[5*int(r-0x2500):]
				arms := [4]int{int(a[0] - '0'), int(a[1] - '0'), int(a[2] - '0'), int(a[3] - '0')}
				switch r {
				case 0x256d:
					arms = [4]int{0, 1, 0, 1}
				case 0x256e:
					arms = [4]int{1, 0, 0, 1}
				case 0x256f:
					arms = [4]int{1, 0, 1, 0}
				case 0x2570:
					arms = [4]int{0, 1, 1, 0}
				}
				if arms == ([4]int{}) {
					continue // a dash or a diagonal
				}
				b := &box{m: drawBox(r, w, h, th), w: w, h: h, t: th}
				for side, weight := range arms {
					n, at := h, func(i int) uint8 { return b.m.Pix[i*w] }
					switch side {
					case 1:
						at = func(i int) uint8 { return b.m.Pix[i*w+w-1] }
					case 2:
						n, at = w, func(i int) uint8 { return b.m.Pix[i] }
					case 3:
						n, at = w, func(i int) uint8 { return b.m.Pix[(h-1)*w+i] }
					}
					lo, hi := mid(n, b.thick(weight))
					g0, g1 := mid(n, th)
					for i := range n {
						want := uint8(0)
						if weight != armNone && i >= lo && i < hi && !(weight == armDouble && i >= g0 && i < g1) {
							want = 255
						}
						if got := at(i); got != want {
							t.Fatalf("%c (%U) in %dx%d, side %d: pixel %d is %d, want %d", r, r, w, h, side, i, got, want)
						}
					}
				}
			}
		}
	}
}

// TestBoxBlocks checks that blocks that complete each other cover the
// cell exactly once, and that the shades are even.
func TestBoxBlocks(t *testing.T) {
	for w := 2; w <= 33; w++ {
		for h := 2; h <= 66; h += 3 {
			for _, set := range []string{"█", "▀▄", "▌▐", "▘▝▖▗", "▚▞", "▙▝", "▟▘", "▛▗", "▜▖"} {
				sum := make([]int, w*h)
				for _, r := range set {
					for i, v := range drawBox(r, w, h, 1).Pix {
						sum[i] += int(v)
					}
				}
				for i, v := range sum {
					if v != 255 {
						t.Fatalf("%s in %dx%d: pixel %d,%d has %d", set, w, h, i%w, i/w, v)
					}
				}
			}
			for i, r := range []rune{'░', '▒', '▓'} {
				for _, v := range drawBox(r, w, h, 1).Pix {
					if int(v) != 64*(i+1) {
						t.Fatalf("%c has coverage %d", r, v)
					}
				}
			}
		}
	}
}

// TestBoxSizes draws every character in cells of any size, however odd,
// and checks that all but the blank Braille pattern show something.
func TestBoxSizes(t *testing.T) {
	for _, sz := range [][2]int{{1, 1}, {1, 9}, {9, 1}, {2, 3}, {7, 15}, {8, 17}, {19, 41}, {60, 20}} {
		for _, r := range boxRunes() {
			ink := false
			for _, v := range drawBox(r, sz[0], sz[1], lineThick(sz[1])).Pix {
				ink = ink || v != 0
			}
			if !ink && r != 0x2800 && min(sz[0], sz[1]) >= 7 {
				t.Errorf("%U in %v is empty", r, sz)
			}
		}
	}
}

// boxSheet is a page of every character, and frames of each kind whose
// lines join, one with colours and styles.
func boxSheet() string {
	var b strings.Builder
	for i, r := range boxRunes() {
		if i%64 == 0 && i > 0 {
			b.WriteString("\n")
		}
		if r >= 0xe0b0 && r <= 0xe0b1 {
			fmt.Fprintf(&b, "\x1b[44m \x1b[0m\x1b[34m%c\x1b[0m", r)
			continue
		}
		b.WriteRune(r)
	}
	b.WriteString("\n" + strings.Join([]string{
		"┌─┬─┐ ┏━┳━┓ ╔═╦═╗ ╒═╤═╕ ╓─╥─╖ ╭─┬─╮ ┍━┯━┑ ┎─┰─┒ ░░▒▒▓▓██ ╱╲╱╲ ┄┄┄┅┅┅",
		"│ │ │ ┃ ┃ ┃ ║ ║ ║ │ │ │ ║ ║ ║ │ │ │ │ │ │ ┃ ┃ ┃ ░░▒▒▓▓██ ╲╱╲╱ ┈┈┈┉┉┉",
		"├─┼─┤ ┣━╋━┫ ╠═╬═╣ ╞═╪═╡ ╟─╫─╢ ├─┼─┤ ┝━┿━┥ ┠─╂─┨ ▄▀▄▀▄▀▄▀ ╱╲╱╲ ╌╌╌╍╍╍",
		"│ │ │ ┃ ┃ ┃ ║ ║ ║ │ │ │ ║ ║ ║ │ │ │ │ │ │ ┃ ┃ ┃ ▌▐▌▐▌▐▌▐ ╲╱╲╱ ┆┇┊┋╎╏",
		"└─┴─┘ ┗━┻━┛ ╚═╩═╝ ╘═╧═╛ ╙─╨─╜ ╰─┴─╯ ┕━┷━┙ ┖─┸─┚ ▚▚▚▚▞▞▞▞ ╳╳╳╳ ┆┇┊┋╎╏",
		"\x1b[1;31m┌─┐\x1b[0m\x1b[31m┌─┐\x1b[0m \x1b[2m╔═╗█\x1b[0m \x1b[7m╭─╮▒\x1b[0m \x1b[42;30m┏━┓\x1b[0m \x1b[4m───\x1b[0m \x1b[8m███\x1b[0m select these: ┌─┐██",
		"\x1b[1;31m└─┘\x1b[0m\x1b[31m└─┘\x1b[0m \x1b[2m╚═╝█\x1b[0m \x1b[7m╰─╯▒\x1b[0m \x1b[42;30m┗━┛\x1b[0m \x1b[9m───\x1b[0m \x1b[8m███\x1b[0m select these: └─┘██",
	}, "\n") + "\n\x1b[8;20H\x1b[?25h")
	return b.String()
}

// TestBoxGolden compares the drawn characters with stored images, at
// three scales: all of them, frames that join, styles, a selection and a
// block cursor on a box character.
func TestBoxGolden(t *testing.T) {
	for _, scale := range []float64{1, 1.25, 2} {
		g := newGridW(nil)
		g.c.showCursor = true
		th, err := widgettest.Theme(widget.Dark)
		if err != nil {
			t.Fatal(err)
		}
		h := widgettest.New(t, g, &widgettest.Options{Width: 660, Height: 330, Scale: scale, Theme: th})
		h.Frame()
		g.Focus()
		c := g.c
		c.write([]byte(crlf(boxSheet())))
		first := c.scr.FirstLine()
		for ln := first; ln <= c.scr.LastLine(); ln++ {
			if s := lineText(c, c.scr.AbsLine(ln)); strings.Contains(s, "select") {
				c.sel = selection{on: true, block: true, a: vt.Pos{Line: ln, Col: 40}, b: vt.Pos{Line: ln + 1, Col: 46}}
				break
			}
		}
		c.refresh()
		h.Frame()
		h.Golden(fmt.Sprintf("testdata/box-%g.png", scale), widgettest.Tolerance{Channel: 2, Pixels: 40})
	}
}

// TestBoxOptions checks Options.FontBoxDrawing, and that a block cursor
// and a full block take the whole cell.
func TestBoxOptions(t *testing.T) {
	cell := func(opt *Options, s string) (*image.RGBA, image.Rectangle) {
		g := newGridW(opt)
		h := harness(t, g, 200, 100, widget.Dark)
		g.c.write([]byte(s))
		h.Frame()
		c := g.c
		return h.Image(), image.Rect(pad, pad, pad+c.cellPx[0], pad+c.cellPx[1])
	}
	differ := false
	own, r := cell(nil, "\x1b[37m█")
	font, _ := cell(&Options{FontBoxDrawing: true}, "\x1b[37m╋")
	drawn, _ := cell(nil, "\x1b[37m╋")
	want := DarkPalette.ANSI[7]
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if p := own.RGBAAt(x, y); p.R != want.R || p.G != want.G || p.B != want.B {
				t.Fatalf("full block: pixel %d,%d is %v", x, y, p)
			}
			differ = differ || font.RGBAAt(x, y) != drawn.RGBAAt(x, y)
		}
	}
	if bg := own.RGBAAt(r.Max.X, r.Min.Y); bg.R != DarkPalette.Background.R {
		t.Errorf("full block reaches past its cell: %v", bg)
	}
	if !differ {
		t.Error("FontBoxDrawing draws the same as the default")
	}
}
