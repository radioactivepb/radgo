package terminal

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/testhook"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// bufHost is a window that shows n framebuffers in turn, as a compositor
// does, so the Root repaints only damage. With keep it also offers the
// last frame's pixels, as radui's windows do.
type bufHost struct {
	w, h  int
	scale float64
	bufs  []*gfx.Surface
	shown []int // the frame each buffer was last shown in
	n     int
	keep  bool
}

func (h *bufHost) Size() (int, int)        { return h.w, h.h }
func (h *bufHost) Scale() float64          { return h.scale }
func (h *bufHost) FramePending() bool      { return false }
func (h *bufHost) SetCursor(window.Cursor) {}
func (h *bufHost) fb() (int, int) {
	return int(float64(h.w)*h.scale + 0.5), int(float64(h.h)*h.scale + 0.5)
}

func (h *bufHost) Framebuffer() *gfx.Surface {
	i := h.n % len(h.bufs)
	if w, ht := h.fb(); h.bufs[i] == nil || h.bufs[i].W != w || h.bufs[i].H != ht {
		h.bufs[i], h.shown[i] = gfx.NewSurface(w, ht), 0
		h.bufs[i].Clear(gfx.RGB(255, 0, 255)) // so that a part left out shows
	}
	h.bufs[i].ResetState()
	return h.bufs[i]
}

func (h *bufHost) FramebufferAge() int {
	if s := h.shown[h.n%len(h.bufs)]; s > 0 {
		return h.n + 1 - s
	}
	return 0
}

func (h *bufHost) PreviousFrame() *gfx.Surface {
	if !h.keep || h.n == 0 {
		return nil
	}
	return h.last()
}

func (h *bufHost) last() *gfx.Surface { return h.bufs[(h.n-1)%len(h.bufs)] }

func (h *bufHost) Present() error {
	h.n++
	h.shown[(h.n-1)%len(h.bufs)] = h.n
	return nil
}

func (h *bufHost) PresentDamage(...gfx.Rect) error { return h.Present() }

// dirtyRig is a terminal widget in a window whose frames are painted by
// damage.
type dirtyRig struct {
	t       testing.TB
	host    *bufHost
	root    *widget.Root
	c       *core
	now     time.Time
	painted float64 // area painted in the last frame, logical pixels
	full    *gfx.Surface
}

func newDirtyRig(t testing.TB, w widget.Widget, c *core, host *bufHost, s widget.Scheme) *dirtyRig {
	th, err := widgettest.Theme(s)
	if err != nil {
		t.Fatal(err)
	}
	r := &dirtyRig{t: t, host: host, c: c, now: time.Unix(1e9, 0)}
	host.shown = make([]int, len(host.bufs))
	r.root = widget.NewRoot(host, th)
	testhook.SetClock(r.root, func() time.Time { return r.now })
	r.root.OnFrame = func(f widget.FrameInfo) {
		for _, p := range f.Painted {
			r.painted += p.W * p.H
		}
	}
	r.root.SetContent(w)
	r.frame()
	return r
}

func (r *dirtyRig) frame() {
	r.painted = 0
	r.now = r.now.Add(16 * time.Millisecond)
	if err := r.root.Frame(); err != nil {
		r.t.Fatal(err)
	}
}

// check compares what the window shows with a full repaint.
func (r *dirtyRig) check(what string) {
	r.t.Helper()
	got := r.host.last()
	if r.full == nil || r.full.W != got.W || r.full.H != got.H {
		r.full = gfx.NewSurface(got.W, got.H)
	}
	r.full.ResetState()
	r.root.Paint(r.full)
	n, fx, fy := 0, 0, 0
	for y := 0; y < got.H; y++ {
		a, b := got.Pix[y*got.Stride:][:got.W*4], r.full.Pix[y*r.full.Stride:][:got.W*4]
		if string(a) == string(b) {
			continue
		}
		for x := 0; x < got.W; x++ {
			if string(a[x*4:x*4+4]) != string(b[x*4:x*4+4]) {
				if n == 0 {
					fx, fy = x, y
				}
				n++
			}
		}
	}
	if n > 0 {
		c := r.c
		r.t.Fatalf("after %s: %d pixels differ from a full repaint, first at %d,%d of %dx%d (cell %v, row %d of %d, follow %v, scrolled %d px)",
			what, n, fx, fy, got.W, got.H, c.cellPx, (fy-int(pad*c.mScale))/c.cellPx[1], c.rows, c.follow, c.fracPx())
	}
}

// randomOutput is a piece of program output that prints, moves, erases,
// scrolls or changes the state in every way that shows.
func randomOutput(rng *rand.Rand, cols, rows int) string {
	n := func(k int) int { return rng.IntN(k) }
	words := []string{"plain", "word ", "日本語", "é", "e\u0301\u0302\u0323", "👩‍👩‍👧", "│", "─┼─", "╭──╮", "█▓▒░", "⣿⠿⠇", "\ue0b0", "ÅÇ", "\ufdfd", "g̃j", "🇫🇷", "fi", "W"}
	text := func(k int) string {
		var b strings.Builder
		for range 1 + n(k) {
			b.WriteString(words[n(len(words))])
		}
		return b.String()
	}
	sgr := func() string {
		p := []string{"0", "1", "2", "3", "4", "4:2", "4:3", "4:4", "4:5", "7", "8", "9", "53", "24", "27",
			"31", "92", "43", "104", "38;5;200", "48;5;30", "48;2;10;90;60", "58;5;196", "39", "49"}
		return "\x1b[" + p[n(len(p))] + "m"
	}
	switch n(26) {
	case 0, 1, 2:
		return text(4)
	case 3, 4:
		return text(3) + "\r\n"
	case 5:
		return strings.Repeat(fmt.Sprintf("line %d\r\n", n(1000)), 1+n(rows+5))
	case 6, 7:
		return sgr() + text(3)
	case 8, 9:
		return fmt.Sprintf("\x1b[%d;%dH", 1+n(rows), 1+n(cols))
	case 10:
		return fmt.Sprintf("\x1b[%dJ", n(4))
	case 11:
		return fmt.Sprintf("\x1b[%dK", n(3))
	case 12:
		return fmt.Sprintf("\x1b[%d%c", 1+n(6), "LMP@X"[n(5)])
	case 13:
		return fmt.Sprintf("\x1b[%d%c", 1+n(6), "ST"[n(2)])
	case 14:
		a := 1 + n(rows)
		return fmt.Sprintf("\x1b[%d;%dr", a, a+n(rows))
	case 15:
		return "\x1b[r"
	case 16:
		return "\x1bM"
	case 17:
		return fmt.Sprintf("\x1b[?1049%c", "hl"[n(2)])
	case 18:
		return fmt.Sprintf("\x1b[?%d%c", []int{5, 7, 25, 12, 2027}[n(5)], "hhl"[n(3)])
	case 19:
		return fmt.Sprintf("\x1b[%d q", n(7))
	case 20:
		return fmt.Sprintf("\x1b]8;;https://example.com/%d\x1b\\%s\x1b]8;;\x1b\\", n(3), text(3))
	case 21:
		return []string{"\x1b]11;#202040\x1b\\", "\x1b]111\x1b\\", "\x1b]4;1;#00ff00\x1b\\", "\x1b]104\x1b\\", "\x1b]12;#ff0000\x1b\\"}[n(5)]
	case 22:
		return "\n\n\n"
	case 23:
		return fmt.Sprintf("\x1b]133;%c\x1b\\", "ABCD"[n(4)])
	case 24:
		if n(4) == 0 {
			return []string{"\x1b#8", "\x1bc", "\x1b[!p"}[n(3)]
		}
		return "\x1b[4h" + text(2) + "\x1b[4l"
	}
	return fmt.Sprintf("\x1b[%dA%s", 1+n(5), text(2))
}

// randomSized is a piece of text of another size, with or without a style
// and a line break.
func randomSized(rng *rand.Rand) string {
	n := rng.IntN
	texts := []string{"W", "ab", "日本", "│", "█▓", "e\u0301", "👩‍👩‍👧", "too long for its block", "שלום", " ", "\ufdfd"}
	var b strings.Builder
	fmt.Fprintf(&b, "\x1b[%sm", []string{"", "1", "4", "4:3", "4:4", "9", "53", "7", "8", "41"}[n(10)])
	for range 1 + n(3) {
		fmt.Fprintf(&b, "\x1b]66;s=%d:w=%d", 1+n(4), n(5))
		if n(2) == 0 {
			d := 2 + n(14)
			fmt.Fprintf(&b, ":n=%d:d=%d:v=%d:h=%d", 1+n(d-1), d, n(3), n(3))
		}
		fmt.Fprintf(&b, ";%s\x1b\\", texts[n(len(texts))])
	}
	b.WriteString([]string{"", "\b", "\r\n", "\x1b[m\r\n\n"}[n(4)])
	return b.String()
}

// randomLayout is output that changes where the cells of lines are drawn: the
// size of a line, or the order of right-to-left text.
func randomLayout(rng *rand.Rand, cols, rows int) string {
	n := rng.IntN
	var b strings.Builder
	if n(2) == 0 {
		fmt.Fprintf(&b, "\x1b[%d;%dH", 1+n(rows), 1+n(cols))
	}
	if n(2) == 0 {
		fmt.Fprintf(&b, "\x1b#%d", 3+n(4))
	}
	if n(6) == 0 {
		b.WriteString([]string{"\x1b[8l", "\x1b[8h", "\x1b[2 k", "\x1b[1 k", "\x1b[?2501h", "\x1b[?2501l"}[n(6)])
	}
	if n(3) == 0 {
		fmt.Fprintf(&b, "\x1b[%sm", []string{"", "1", "4", "4:3", "7", "9", "41"}[n(7)])
	}
	words := []string{"שלום ", "עולם", "سلام ", "لا", "بَيْت", "(ab) ", "12", "[", "│", "日", "👩‍👩‍👧", "x", "  ", "שָׁלוֹם ", "W"}
	for range n(12) {
		b.WriteString(words[n(len(words))])
	}
	b.WriteString([]string{"", "\b", "\r\n"}[n(3)])
	return b.String()
}

// TestDamageEqualsFullRepaint runs random output with scrolling,
// selections, hovered links, find marks, the focus, blinking, an input
// method, theme changes and resizes, and after each frame compares the
// window, painted by damage, with a full repaint. Half of them have text of
// other sizes too, half of them pictures and marks in the scroll bar, and the
// last ones lines of other sizes and right-to-left text.
func TestDamageEqualsFullRepaint(t *testing.T) {
	steps := 700
	if testing.Short() || testutil.RaceEnabled {
		steps = 150
	}
	for i, cfg := range []struct {
		scale   float64
		buffers int
		keep    bool
	}{{1, 1, false}, {1.25, 3, true}, {1.5, 2, false}, {2, 2, true}, {1.1, 1, false}, {1.6, 2, true}, {1.15, 3, false}, {1.75, 1, false}, {1, 2, true}, {1.25, 1, false}, {1.5, 3, true}} {
		t.Run(fmt.Sprintf("%v-%d", cfg.scale, cfg.buffers), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(63, uint64(i)))
			sizes, pictures, layouts := i%2 == 1, i >= 4 && i < 9, i >= 8
			opt := &Options{Scrollback: 40, OnLink: func(string) {}, TextSizing: sizes, PromptMarks: pictures}
			if layouts {
				opt.Bidi, opt.Fonts = true, arabicFonts(t)
			}
			v := NewView(opt)
			c := v.c
			host := &bufHost{w: 330, h: 190, scale: cfg.scale, bufs: make([]*gfx.Surface, cfg.buffers), keep: cfg.keep}
			// The widget lies at a fraction of a device pixel, beside
			// another that takes the focus.
			b := widget.NewButton("B", nil)
			r := newDirtyRig(t, widget.Column(b, v).WithGap(3.3).WithPadding(widget.Pad(2.7)), c, host, widget.Dark)
			th := [2]*widget.Theme{}
			th[0], _ = widgettest.Theme(widget.Dark)
			th[1], _ = widgettest.Theme(widget.Light)
			at := func() (x, y float64) {
				wr := v.WindowRect()
				return wr.X + rng.Float64()*wr.W, wr.Y + rng.Float64()*wr.H
			}
			mods := func() window.Mods {
				return []window.Mods{0, 0, window.ModPrimary, window.ModAlt}[rng.IntN(4)]
			}
			step := func() string {
				switch k := rng.IntN(40); {
				case k < 22:
					s := randomOutput(rng, c.cols, c.rows)
					if sizes && rng.IntN(3) == 0 {
						s = randomSized(rng)
					}
					if pictures && rng.IntN(3) == 0 {
						s = randomPicture(rng, c.cols, c.rows)
					}
					if layouts && rng.IntN(2) == 0 {
						s = randomLayout(rng, c.cols, c.rows)
					}
					c.write([]byte(s))
					return fmt.Sprintf("output %q", s)
				case k < 26:
					n := rng.IntN(9) - 4
					c.scrollLines(n)
					return fmt.Sprint("scroll ", n)
				case k < 29:
					x, y := at()
					dy := rng.Float64()*4 - 2
					r.root.Handle(window.ScrollEvent{X: x, Y: y, DY: dy, Precise: rng.IntN(2) == 0})
					return fmt.Sprint("wheel ", dy)
				case k < 30:
					c.setFollow(rng.IntN(2) == 0)
					return "follow"
				case k < 32:
					x0, y0 := at()
					x1, y1 := at()
					m := mods()
					r.root.Handle(window.PointerEvent{Kind: window.PointerMove, X: x0, Y: y0, Mods: m})
					r.root.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x0, Y: y0, Mods: m})
					r.root.Handle(window.PointerEvent{Kind: window.PointerMove, X: x1, Y: y1, Mods: m})
					r.root.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: x1, Y: y1, Mods: m})
					return "drag"
				case k < 34:
					x, y := at()
					m := mods()
					if m == window.ModPrimary {
						r.root.Handle(window.KeyEvent{Key: window.KeyLeftCtrl, Pressed: true, Mods: m})
					}
					r.root.Handle(window.PointerEvent{Kind: window.PointerMove, X: x, Y: y, Mods: m})
					return "hover"
				case k < 35:
					f := finder{c: c}
					if rng.IntN(3) == 0 {
						f.Mark(nil, [2]int{})
						return "no marks"
					}
					f.Mark(regexp.MustCompile("[a-l]+"), [2]int{0, 5})
					return "marks"
				case k < 36:
					if rng.IntN(2) == 0 {
						v.Focus()
					} else {
						b.Focus()
					}
					return "focus"
				case k < 37:
					r.now = r.now.Add(600 * time.Millisecond)
					return "blink"
				case k < 38:
					s := []string{"", "にほん", "abc"}[rng.IntN(3)]
					v.IME(window.IMEEvent{Preedit: s})
					return "preedit " + s
				case k < 39:
					r.root.SetTheme(th[rng.IntN(2)])
					return "theme"
				}
				host.w, host.h = 250+rng.IntN(120), 120+rng.IntN(110)
				r.root.Handle(window.ResizeEvent{Width: host.w, Height: host.h})
				return "resize"
			}
			for s := range steps {
				var did []string
				for range 1 + rng.IntN(3) {
					did = append(did, step())
				}
				r.frame()
				r.check(fmt.Sprintf("step %d, %s", s, strings.Join(did, ", ")))
			}
		})
	}
}

// TestDamageArea checks how little is repainted for common changes: the
// rows that changed, not the grid.
func TestDamageArea(t *testing.T) {
	v := NewView(&Options{Scrollback: 200})
	c := v.c
	host := &bufHost{w: 600, h: 400, scale: 1, bufs: make([]*gfx.Surface, 2), keep: true}
	r := newDirtyRig(t, v, c, host, widget.Dark)
	v.Focus()
	for i := range c.rows * 2 {
		c.write([]byte(fmt.Sprintf("line %d \x1b]8;;http://a/\x1b\\link\x1b]8;;\x1b\\\r\n", i)))
	}
	r.frame()
	r.frame()
	row := float64(host.w) * c.ch
	for _, tt := range []struct {
		name string
		do   func()
		rows float64 // the most rows' worth of area, the bar's strip included
	}{
		{"nothing", func() { c.write([]byte("\x1b[0m")) }, 0},
		{"one line", func() { c.write([]byte("\x1b[s\x1b[5;1Hchanged\x1b[u")) }, 1},
		{"cursor", func() { c.write([]byte("\x1b[3;3H")) }, 2},
		{"a new line", func() { c.write([]byte("\x1b[99;1Hmore\r\n")) }, 5},
		{"scrolling", func() { c.scrollLines(-3) }, 6},
		{"selection", func() {
			c.sel = selection{on: true, a: vt.Pos{Line: c.firstShown() + 2}, b: vt.Pos{Line: c.firstShown() + 3, Col: 4}}
			c.refresh()
		}, 2},
	} {
		tt.do()
		r.frame()
		if got := r.painted / row; got > tt.rows+0.01 {
			t.Errorf("%s: painted %.2f rows, want at most %v", tt.name, got, tt.rows)
		}
		r.check(tt.name)
	}
}

// TestCursorBlink checks that a cursor blinks when the program asks for
// it and the View has the focus, that a moving one stays on, and that a
// blink repaints one row.
func TestCursorBlink(t *testing.T) {
	v := NewView(nil)
	c := v.c
	host := &bufHost{w: 400, h: 200, scale: 1, bufs: make([]*gfx.Surface, 1)}
	r := newDirtyRig(t, v, c, host, widget.Dark)
	v.Focus()
	r.frame()
	pass := func(d time.Duration) {
		r.now = r.now.Add(d)
		r.frame()
		r.check("blink")
	}
	pass(blinkTime)
	if c.cursorLook() != cursorBlock || r.root.Deadline() >= 0 {
		t.Fatal("a steady cursor blinks")
	}
	c.write([]byte("\x1b[5 q"))
	if r.frame(); c.cursorLook() != cursorBar {
		t.Fatal("no bar")
	}
	pass(blinkTime)
	if c.cursorLook() != cursorHidden {
		t.Fatal("not off after a blink")
	}
	if want := 400 * c.ch; r.painted > want {
		t.Errorf("a blink painted %v, want %v", r.painted, want)
	}
	c.write([]byte("x"))
	r.frame()
	if c.cursorLook() != cursorBar {
		t.Fatal("off after it moved")
	}
	pass(blinkTime)
	if c.cursorLook() != cursorBar {
		t.Fatal("off just after it moved")
	}
	pass(blinkTime)
	if c.cursorLook() != cursorHidden {
		t.Fatal("not off again")
	}
	r.root.SetFocus(nil)
	r.frame()
	if c.cursorLook() != cursorHollow || c.stopBlink != nil {
		t.Fatal("blinks without the focus")
	}
}

// TestPartialRowClipped checks that a row half scrolled off is cut at the
// grid's edge and does not draw over what is above the widget.
func TestPartialRowClipped(t *testing.T) {
	g := newGridW(nil)
	c := g.c
	host := &bufHost{w: 300, h: 200, scale: 1, bufs: make([]*gfx.Surface, 1)}
	r := newDirtyRig(t, widget.Column(widget.NewLabel(""), g).WithGap(0), c, host, widget.Dark)
	c.write([]byte(strings.Repeat("\x1b[41mred\x1b[K\x1b[0m\r\n", 60)))
	c.bar.SetOffset(c.bar.Max() - c.ch*5 - 8)
	r.frame()
	r.check("scroll")
	if c.fracPx() == 0 {
		t.Fatal("no row is partly scrolled off")
	}
	wr := g.WindowRect()
	img := host.last()
	for y := 0; y < int(wr.Y)+pad; y++ {
		i := y*img.Stride + 100*4
		if p := img.Pix[i : i+4]; p[2] == DarkPalette.ANSI[1].R {
			t.Fatalf("row drawn at y %d, above the grid (%v)", y, wr.Y+pad)
		}
	}
}

// benchRig is a View of 200x60 cells of coloured text.
func benchRig(b *testing.B) (*dirtyRig, *View) {
	v := NewView(&Options{FontSize: 13, Scrollback: 1000})
	host := &bufHost{w: 100, h: 100, scale: 1, bufs: make([]*gfx.Surface, 2), keep: true}
	r := newDirtyRig(b, v, v.c, host, widget.Dark)
	host.w, host.h = int(200*v.c.cw+2*pad+1), int(60*v.c.ch+2*pad+1)
	r.root.Handle(window.ResizeEvent{Width: host.w, Height: host.h})
	r.frame()
	if v.c.cols != 200 || v.c.rows != 60 {
		b.Fatalf("grid %dx%d", v.c.cols, v.c.rows)
	}
	for i := range 1100 { // the history is full: the bar is steady
		v.c.write([]byte(benchLine(i)))
	}
	r.frame()
	r.frame()
	return r, v
}

func benchLine(i int) string {
	var sb strings.Builder
	sb.WriteString("\r\n")
	for x := range 20 {
		fmt.Fprintf(&sb, "\x1b[%dmword%05d ", 31+(x+i)%7, x*i%99999)
	}
	return sb.String()
}

// BenchmarkFrame measures a frame of a 200x60 grid of coloured text after
// common changes: painted by damage, and with the widget repainted whole
// as before.
func BenchmarkFrame(b *testing.B) {
	for _, bm := range []struct {
		name string
		do   func(c *core, i int)
	}{
		{"line", func(c *core, i int) { c.write([]byte("\x1b[30;1H" + benchLine(i)[2:])) }},
		{"cursor", func(c *core, i int) { c.write([]byte("\x1b[30;1H\x1b[" + fmt.Sprint(1+i%9) + "C")) }},
		{"scroll1", func(c *core, i int) { c.write([]byte("\x1b[60;200H" + benchLine(i))) }},
		{"scroll10", func(c *core, i int) {
			for j := range 10 {
				c.write([]byte("\x1b[60;200H" + benchLine(i+j)))
			}
		}},
		{"scroll100", func(c *core, i int) {
			for j := range 100 {
				c.write([]byte("\x1b[60;200H" + benchLine(i+j)))
			}
		}},
	} {
		for _, whole := range []bool{false, true} {
			name := bm.name + "/damage"
			if whole {
				name = bm.name + "/whole"
			}
			b.Run(name, func(b *testing.B) {
				r, v := benchRig(b)
				b.ResetTimer()
				for i := 0; b.Loop(); i++ {
					bm.do(v.c, i)
					if whole {
						v.Invalidate()
					}
					r.frame()
				}
			})
		}
	}
}

// TestDamageHover checks that hovering a link repaints the rows it is on,
// and leaving it repaints them again.
func TestDamageHover(t *testing.T) {
	v := NewView(&Options{OnLink: func(string) {}})
	c := v.c
	host := &bufHost{w: 400, h: 200, scale: 1, bufs: make([]*gfx.Surface, 1)}
	r := newDirtyRig(t, v, c, host, widget.Dark)
	c.write([]byte("\x1b]8;id=1;http://a/\x1b\\link\x1b]8;;\x1b\\\r\nplain\r\n\x1b]8;id=1;http://a/\x1b\\link\x1b]8;;\x1b\\"))
	r.frame()
	for _, step := range []struct {
		row  int
		link bool
	}{{0, true}, {1, false}, {2, true}, {4, false}} {
		q := c.cellRect(c.firstShown()+int64(step.row), 1)
		r.root.Handle(window.PointerEvent{Kind: window.PointerMove, X: q.X, Y: q.Y + 3, Mods: window.ModPrimary})
		r.frame()
		if (c.hoverLink != 0) != step.link {
			t.Fatalf("row %d: hovered link %d", step.row, c.hoverLink)
		}
		if want := 3 * c.ch * float64(host.w); r.painted > want {
			t.Errorf("row %d: painted %v, want at most %v", step.row, r.painted, want)
		}
		r.check(fmt.Sprint("hover ", step.row))
	}
}

// TestWideTextBounded checks that text far wider than its cell is cut a
// cell past it, which partial repaints rely on.
func TestWideTextBounded(t *testing.T) {
	g := newGridW(nil)
	h := harness(t, g, 400, 100, widget.Dark)
	c := g.c
	c.runs[runKey{s: "\u00a4"}] = textRun{run: c.face.Shape("WWWWWWWWWW", false), spill: true}
	c.write([]byte("     \u00a4"))
	h.Frame()
	img := h.Image()
	w, ht := c.cellPx[0], c.cellPx[1]
	bg := img.RGBAAt(pad, pad)
	ink := false
	for y := pad; y < pad+ht; y++ {
		for x := pad; x < 390; x++ {
			if img.RGBAAt(x, y) == bg {
				continue
			}
			ink = true
			if x >= pad+7*w {
				t.Fatalf("ink at %d,%d", x, y)
			}
		}
	}
	if !ink {
		t.Fatal("nothing drawn")
	}
	for _, r := range "!@MWm_~" {
		if run, w := c.face.Shape(string(r), false), c.face.Advance("M"); run.Advance > 2*w {
			t.Errorf("%q is %v wide, a cell %v", r, run.Advance, w)
		}
	}
}

// TestDamageScrollBackInFrame scrolls a row partly out of view, changes
// it, and scrolls back, all before one frame: nothing moved in the end,
// but the hidden part of the row changed too.
func TestDamageScrollBackInFrame(t *testing.T) {
	v := NewView(nil)
	c := v.c
	host := &bufHost{w: 400, h: 200, scale: 1, bufs: make([]*gfx.Surface, 1)}
	r := newDirtyRig(t, v, c, host, widget.Dark)
	c.write([]byte(strings.Repeat("line\r\n", 60)))
	c.bar.SetOffset(c.bar.Max() - 1)
	r.frame()
	r.check("scrolling")
	c.bar.SetOffset(c.bar.Max() - c.ch + 5)
	c.write([]byte("\x1b[99;1H\x1b[41mchanged\x1b[K"))
	c.bar.SetOffset(c.bar.Max() - 1)
	r.frame()
	r.check("scrolling away and back")
}

// BenchmarkWriteLine measures writing one short line to a 200x60 grid, as
// Output.Write does many times between two frames.
func BenchmarkWriteLine(b *testing.B) {
	r, v := benchRig(b)
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		v.c.write([]byte("a line of output\r\n"))
		if i%1000 == 999 {
			r.frame()
		}
	}
}

// TestDamageClippedView scrolls a View whose lower part an outer
// ScrollView hides, several times in one frame with changes between.
func TestDamageClippedView(t *testing.T) {
	v := NewView(&Options{Scrollback: 100})
	c := v.c
	sv := widget.NewScrollView(widget.Column(widget.WithSize(v, 0, 260), widget.WithSize(widget.NewLabel("end"), 0, 200)))
	host := &bufHost{w: 330, h: 190, scale: 1, bufs: make([]*gfx.Surface, 1)}
	r := newDirtyRig(t, sv, c, host, widget.Dark)
	v.Focus()
	for i := range 80 {
		c.write([]byte(fmt.Sprintf("line %d\r\n", i)))
	}
	r.frame()
	r.check("start")
	// The last row the window shows goes out of it, changes, and comes
	// back.
	edge := int((float64(host.h)-v.WindowRect().Y-pad)/c.ch) - 1
	c.write([]byte(fmt.Sprintf("\x1b[%d;1H", edge+1)))
	r.frame()
	r.check("cursor")
	c.scrollLines(-2)
	v.IME(window.IMEEvent{Preedit: "new"})
	c.scrollLines(2)
	r.frame()
	r.check("there and back")
	rng := rand.New(rand.NewPCG(63, 1))
	for i := range 200 {
		var did []string
		for range 2 + rng.IntN(4) {
			switch rng.IntN(5) {
			case 0:
				n := rng.IntN(7) - 3
				c.scrollLines(n)
				did = append(did, fmt.Sprint("scroll ", n))
			case 1:
				s := fmt.Sprintf("\x1b[%dS", 1+rng.IntN(4))
				c.write([]byte(s))
				did = append(did, fmt.Sprintf("%q", s))
			case 2:
				s := fmt.Sprintf("\x1b[%d;%dHx%d", 1+rng.IntN(c.rows), 1+rng.IntN(20), i)
				c.write([]byte(s))
				did = append(did, fmt.Sprintf("%q", s))
			case 3:
				v.IME(window.IMEEvent{Preedit: strings.Repeat("p", rng.IntN(4))})
				did = append(did, "preedit")
			case 4:
				p := gfx.Point{Y: float64(rng.IntN(200))}
				sv.ScrollTo(p)
				did = append(did, fmt.Sprint("outer ", p.Y))
			}
		}
		r.frame()
		r.check(fmt.Sprintf("step %d, %s", i, strings.Join(did, ", ")))
	}
}

// TestBlinkOtherRoot moves a View, its cursor off in a blink, to another
// window: the cursor blinks on there.
func TestBlinkOtherRoot(t *testing.T) {
	v := NewView(nil)
	c := v.c
	r := newDirtyRig(t, v, c, &bufHost{w: 400, h: 200, scale: 1, bufs: make([]*gfx.Surface, 1)}, widget.Dark)
	v.Focus()
	c.write([]byte("\x1b[5 q"))
	r.now = r.now.Add(blinkTime)
	r.frame()
	if !c.blinkOff {
		t.Fatal("not off")
	}
	r.root.SetContent(nil)
	r = newDirtyRig(t, widget.NewLabel(""), c, &bufHost{w: 400, h: 200, scale: 1, bufs: make([]*gfx.Surface, 1)}, widget.Dark)
	r.root.SetContent(v)
	v.Focus()
	for i := range 4 {
		r.frame()
		if off := i%2 == 1; c.blinkOff != off {
			t.Fatalf("blink %d: off %v", i, c.blinkOff)
		}
		r.now = r.now.Add(blinkTime)
	}
}

// TestHiddenCaretAccess checks that a screen reader is told where a
// hidden cursor moves.
func TestHiddenCaretAccess(t *testing.T) {
	v, h, p := newViewH(t)
	feed(t, h, p, v, "hello world\x1b[?25l\x1b[1G")
	e := h.Find(a11y.RoleTerminal, "Terminal")
	if got := e.Caret(); got != 0 {
		t.Fatalf("caret %d", got)
	}
	feed(t, h, p, v, "\x1b[1;6H")
	if got := e.Caret(); got != 5 {
		t.Fatalf("caret %d after a move, want 5", got)
	}
}

// TestDamageHistoryEdits takes rows of a prompt out of the history and puts
// them back while the view is scrolled up there: the lines keep their
// numbers but not what they say.
func TestDamageHistoryEdits(t *testing.T) {
	v := NewView(&Options{Scrollback: 100})
	c := v.c
	host := &bufHost{w: 400, h: 60, scale: 1, bufs: make([]*gfx.Surface, 1)}
	r := newDirtyRig(t, v, c, host, widget.Dark)
	s := c.scr
	s.SetShellEditing(true)
	s.SetShell(vt.ShellZsh)
	prompt := "\r\ntop of the prompt\r\nmiddle\r\nlower\r\n> "
	c.write([]byte("one\r\ntwo\r\nthree\r\n\r\x1b[J" + prompt + "\x1b[?2004h"))
	c.write([]byte("\r\x1b[Kjob says hello\r\nand more\r\n\r\x1b[J" + prompt)) // zsh erases before it draws anew
	redraw := "\r\nanother prompt\r\nin rows\r\nof its own\r\n> "
	edits := 0
	for _, p := range []string{"", "\r\r\x1b[A\x1b[A\x1b[J", redraw, "\r\nafter\r\n", "1\r\n2\r\n3\r\n"} {
		n := s.HistoryEdits()
		c.write([]byte(p))
		if s.HistoryEdits() != n {
			edits++
		}
		c.bar.SetOffset(4 * c.ch)
		r.frame()
		r.check(fmt.Sprintf("writing %q", p))
		if p == "" {
			s.ResizeAtRedraw(c.cols, c.rows)
		}
	}
	if edits < 2 {
		t.Errorf("the history was edited %d times, want 2: taken out and put back", edits)
	}
}
