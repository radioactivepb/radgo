//go:build (linux && (amd64 || arm64)) || windows || (darwin && arm64)

package gpu

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/hangtest"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/internal/testfont/testtheme"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/chart"
	"git.radon.win/radon/radgo/radui/widget/icon"
	"git.radon.win/radon/radgo/radui/widget/terminal"
	"git.radon.win/radon/radgo/radui/window"
)

// Two Roots get the same events. One draws on the graphics card's canvas,
// repainting only what changed; the other on a gfx.Surface, repainting all
// of it every frame. After every frame the two pictures must agree.

// widgetHost is an offscreen host; with a surface it is a CanvasHost.
type widgetHost struct {
	t        *testing.T
	w, h     int
	scale    float64
	lcd      bool
	presents int

	fb *gfx.Surface // of the CPU host

	s      *surface // of the card's host
	chain  *testChain
	copies int // CopyArea calls
	full   int // frames whose canvas wasn't kept
	masks  int // DrawMask calls, mostly glyphs

	backdrops [2]int // how often one was saved and drawn
}

func (h *widgetHost) Size() (int, int)        { return h.w, h.h }
func (h *widgetHost) Scale() float64          { return h.scale }
func (h *widgetHost) FramePending() bool      { return false }
func (h *widgetHost) SetCursor(window.Cursor) {}

func (h *widgetHost) pixels() image.Point {
	return image.Pt(int(float64(h.w)*h.scale+0.5), int(float64(h.h)*h.scale+0.5))
}

func (h *widgetHost) TextRendering() widget.TextRendering {
	r := widget.TextRendering{Hinting: text.HintingSlight, LCDFilter: text.LCDFilterLight}
	if h.lcd {
		r.Subpixel = text.SubpixelRGB
	}
	return r
}

func (h *widgetHost) Framebuffer() *gfx.Surface {
	if h.s != nil {
		h.t.Fatal("the Root asked for a framebuffer on the card's host")
	}
	z := h.pixels()
	if h.fb == nil || h.fb.W != z.X || h.fb.H != z.Y {
		h.fb = gfx.NewSurface(z.X, z.Y)
	}
	h.fb.ResetState()
	return h.fb
}

func (h *widgetHost) Present() error { h.presents++; return h.end(nil) }

// cardHost is a widgetHost whose frames are drawn by a surface.
type cardHost struct{ *widgetHost }

// countCalls notes what the Root copies for a scroll and more. All else that
// widgets can ask the canvas of a window for goes through it.
type countCalls struct {
	*frame
	h *widgetHost
}

func (c countCalls) SaveBackdrop() bool {
	c.h.backdrops[0]++
	return c.frame.SaveBackdrop()
}

func (c countCalls) DrawBackdrop(r image.Rectangle) bool {
	ok := c.frame.DrawBackdrop(r)
	if ok {
		c.h.backdrops[1]++
	}
	return ok
}

func (c countCalls) CopyArea(r image.Rectangle, to image.Point) {
	c.h.copies++
	c.frame.CopyArea(r, to)
}

func (c countCalls) DrawMask(m *gfx.Mask, x, y int, p gfx.Paint) {
	c.h.masks++
	c.frame.DrawMask(m, x, y, p)
}

func (h cardHost) BeginFrame() window.FrameCanvas {
	z := h.pixels()
	if ok, err := h.s.Ready(z); !ok || err != nil {
		h.t.Fatalf("Ready = %v, %v", ok, err)
	}
	c, err := h.s.Begin(z, image.Rectangle{Max: z})
	if err != nil {
		h.t.Fatal(err)
	}
	if !c.Kept() {
		h.full++
	}
	return countCalls{c.(*frame), h.widgetHost}
}

func (h cardHost) PresentDamage(rs ...gfx.Rect) error {
	h.presents++
	pixels := []image.Rectangle{}
	for _, r := range rs {
		q := image.Rect(int(math.Floor(r.X*h.scale)), int(math.Floor(r.Y*h.scale)),
			int(math.Ceil((r.X+r.W)*h.scale)), int(math.Ceil((r.Y+r.H)*h.scale))).Intersect(image.Rectangle{Max: h.pixels()})
		if !q.Empty() {
			pixels = append(pixels, q)
		}
	}
	return h.end(pixels)
}

func (h *widgetHost) end(damage []image.Rectangle) error {
	if h.s == nil {
		return nil
	}
	return h.s.End(damage, nil)
}

// setClock gives a Root a clock that stands still, so that animations and
// timers are at the same point in both. Package widget offers this only to
// tests under it.
func setClock(r *widget.Root, now func() time.Time) {
	f := reflect.ValueOf(r).Elem().FieldByName("clock")
	reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem().Set(reflect.ValueOf(now))
}

type pair struct {
	t    *testing.T
	now  time.Time
	cpu  *widget.Root
	card *widget.Root
	ch   *widgetHost
	gh   cardHost
	seen int // presents of the card's host at the last comparison

	// The most pixels of a frame that may differ by more than 2 levels, and
	// what the run met.
	allow, frames, most, worst int
	// fading is set while a transition draws through a layer, where the
	// card shows LCD text in grey and a Surface in colour; grey counts the
	// most such pixels of a frame.
	fading bool
	grey   int
}

// transition runs do, which starts a transition, and frames until it is
// over. What differs then must do so as grey does from LCD text; after it
// the pictures agree again.
func (p *pair) transition(name string, do func()) {
	p.t.Helper()
	p.fading = true
	do()
	p.wait(name, 300*time.Millisecond)
	p.fading = false
	p.wait(name+" over", 50*time.Millisecond)
	p.whole(name)
}

// newPair builds the two Roots. build is called once for each.
func newPair(t *testing.T, w, h int, scale float64, lcd bool, build func(*widget.Root) widget.Widget) *pair {
	t.Helper()
	// The validation layer watches one run of each test; in all of them it
	// would add a fifth to the time.
	if scale != 1 || lcd {
		t.Setenv("VK_INSTANCE_LAYERS", "")
	}
	f := newFixture(t, 3) // three pictures, so that each has to catch up
	s := f.window(render.WindowOptions{})
	t.Cleanup(s.Close)
	p := &pair{t: t, now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	p.ch = &widgetHost{t: t, w: w, h: h, scale: scale, lcd: lcd}
	p.gh = cardHost{&widgetHost{t: t, w: w, h: h, scale: scale, lcd: lcd, s: s, chain: f.last()}}
	for i, host := range []widget.Host{p.ch, p.gh} {
		th, err := testtheme.New(widget.Light)
		if err != nil {
			t.Fatal(err)
		}
		r := widget.NewRoot(host, th)
		setClock(r, func() time.Time { return p.now })
		r.Transitions = true // pages and toasts fade in through layers
		r.SetContent(build(r))
		if i == 0 {
			p.cpu = r
		} else {
			p.card = r
		}
	}
	p.frame("first")
	// The status bar's text is grey on grey: it has colour only with LCD
	// text, which would otherwise go unnoticed if it were off.
	for name, s := range map[string]*gfx.Surface{"card": p.gh.chain.read(), "CPU": p.ch.fb} {
		if n := coloured(s, image.Rect(0, s.H-int(20*scale), s.W, s.H)); (n > 0) != lcd {
			t.Errorf("%s: %d coloured pixels in the status bar with lcd=%v", name, n, lcd)
		}
	}
	return p
}

// coloured counts the pixels of r that are far from grey.
func coloured(s *gfx.Surface, r image.Rectangle) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			i := y*s.Stride + 4*x
			if d := int(s.Pix[i]) - int(s.Pix[i+2]); d > 24 || d < -24 {
				n++
			}
		}
	}
	return n
}

// frame runs a frame of each Root and compares what they show.
func (p *pair) frame(name string) {
	p.t.Helper()
	p.now = p.now.Add(16 * time.Millisecond)
	// The CPU's Root is told that nothing of its last frame is left.
	p.ch.fb = nil
	p.cpu.Invalidate()
	if err := p.cpu.Frame(); err != nil {
		p.t.Fatal(err)
	}
	if err := p.card.Frame(); err != nil {
		hangtest.Check(p.t, err)
		p.t.Fatalf("%s: %v", name, err)
	}
	if p.gh.presents == p.seen {
		if p.ch.fb == nil {
			return
		}
		// Nothing changed for the card's Root; the CPU's picture must
		// then be what was shown before.
	}
	p.seen = p.gh.presents
	p.compare(name)
}

func (p *pair) compare(name string) {
	p.t.Helper()
	got, want := p.gh.chain.read(), p.ch.fb
	if got.W != want.W || got.H != want.H {
		p.t.Fatalf("%s: %dx%d on the card, %dx%d on the CPU", name, got.W, got.H, want.W, want.H)
	}
	p.frames++
	n, grey, worst, at := 0, 0, 0, image.Point{}
	for y := range want.H {
		g, w := got.Pix[y*got.Stride:][:4*want.W], want.Pix[y*want.Stride:][:4*want.W]
		if bytes.Equal(g, w) {
			continue // most rows are the same
		}
		for x := range want.W {
			if binary.LittleEndian.Uint32(g[4*x:]) == binary.LittleEndian.Uint32(w[4*x:]) {
				continue
			}
			off := 0
			for k := range 3 { // the window can't be seen through
				off = max(off, int(g[4*x+k])-int(w[4*x+k]), int(w[4*x+k])-int(g[4*x+k]))
			}
			if off > 2 {
				if p.fading && p.ch.lcd && greyFor(g[4*x:], w[4*x:]) {
					grey++
					continue
				}
				n++
			}
			if off > worst {
				worst, at = off, image.Pt(x, y)
			}
		}
	}
	p.most, p.worst, p.grey = max(p.most, n), max(p.worst, worst), max(p.grey, grey)
	if grey > want.W*want.H/8 {
		p.t.Errorf("%s: %d pixels of %d differ as grey does from LCD text", name, grey, want.W*want.H)
	}
	allow := p.allow
	switch runtime.GOOS { // whose shader compilers round sums in another order
	case "windows":
		allow += 3
	case "darwin":
		allow += 10
	}
	if n <= allow {
		return
	}
	i := at.Y*want.Stride + 4*at.X
	p.t.Errorf("%s: %d pixels differ by more than 2, at most %d may; %v is %v on the card, %v on the CPU",
		name, n, allow, at, got.Pix[at.Y*got.Stride+4*at.X:][:4], want.Pix[i:i+4])
	if dir := os.Getenv("RADUI_SNAP"); dir != "" {
		for suffix, s := range map[string]*gfx.Surface{"card": got, "cpu": want} {
			file := strings.ReplaceAll(fmt.Sprintf("%s-%s-%s.png", p.t.Name(), name, suffix), "/", "_")
			if f, err := os.Create(dir + "/" + file); err == nil {
				png.Encode(f, s)
				f.Close()
			}
		}
	}
	p.t.FailNow()
}

// greyFor reports whether got can be the grey of text that want has in
// LCD colours: no channel of got is far outside the range of want's three.
// Black or white text stays within 6 levels of it, the coloured text of a
// toast's button within 37.
func greyFor(got, want []byte) bool {
	const far = 40
	lo, hi := int(min(want[0], want[1], want[2])), int(max(want[0], want[1], want[2]))
	return int(min(got[0], got[1], got[2])) >= lo-far && int(max(got[0], got[1], got[2])) <= hi+far
}

// whole checks that what the partial repaints have left on the card is
// exactly what a repaint of all of it gives.
func (p *pair) whole(name string) {
	p.t.Helper()
	before := p.gh.chain.read()
	p.card.Invalidate()
	if err := p.card.Frame(); err != nil {
		hangtest.Check(p.t, err)
		p.t.Fatal(err)
	}
	p.seen = p.gh.presents
	same(p.t, name+": partial and full repaint", p.gh.chain.read(), before)
}

// both does the same to both Roots, then runs a frame.
func (p *pair) both(name string, do func(*widget.Root)) {
	p.t.Helper()
	do(p.cpu)
	do(p.card)
	p.frame(name)
}

func (p *pair) send(name string, ev window.Event) {
	p.t.Helper()
	p.both(name, func(r *widget.Root) { r.Handle(ev) })
}

// wait runs frames for d.
func (p *pair) wait(name string, d time.Duration) {
	p.t.Helper()
	for i := range int(d / (50 * time.Millisecond)) {
		p.now = p.now.Add(34 * time.Millisecond)
		p.frame(fmt.Sprint(name, " ", i))
	}
}

func (p *pair) find(role a11y.Role, name string) gfx.Rect {
	p.t.Helper()
	for _, n := range p.cpu.AccessTree("").Nodes {
		if n.Role == role && (name == "" || n.Name == name) && !n.Bounds.Empty() {
			return n.Bounds
		}
	}
	p.t.Fatalf("no %v %q", role, name)
	return gfx.Rect{}
}

func (p *pair) move(name string, x, y float64) {
	p.t.Helper()
	p.send(name, window.PointerEvent{Kind: window.PointerMove, X: x, Y: y})
}

func (p *pair) click(name string, r gfx.Rect) {
	p.t.Helper()
	x, y := r.X+r.W/2, r.Y+r.H/2
	p.move(name+" move", x, y)
	p.send(name+" down", window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	p.send(name+" up", window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y})
}

func (p *pair) key(name string, k window.Key) {
	p.t.Helper()
	p.send(name, window.KeyEvent{Key: k, Pressed: true})
	p.send(name+" release", window.KeyEvent{Key: k, Pressed: false})
}

// scroll turns the wheel over r by whole and by fractional pixels, down
// and up again. What it shows must move.
func (p *pair) scroll(name string, r gfx.Rect) {
	p.t.Helper()
	x, y := r.X+r.W/2, r.Y+r.H/2
	p.move(name+" move", x, y)
	moved, last := 0, string(p.ch.fb.Pix)
	for i, dy := range []float64{40, 17, 7.25, 0.5, 120, 1.0 / 3, -2.4, -33, -120.5} {
		p.send(fmt.Sprintf("%s %d by %g", name, i, dy), window.ScrollEvent{DY: dy, Precise: dy != math.Trunc(dy), X: x, Y: y})
		if last != string(p.ch.fb.Pix) {
			moved, last = moved+1, string(p.ch.fb.Pix)
		}
		if i%4 == 3 {
			p.wait(name+" settle", 100*time.Millisecond)
		}
	}
	p.whole(name)
	if moved < 4 {
		p.t.Errorf("%s: only %d of the turns moved anything", name, moved)
	}
}

func (p *pair) resize(name string, w, h int) {
	p.t.Helper()
	p.ch.w, p.ch.h, p.gh.w, p.gh.h = w, h, w, h
	p.send(name, window.ResizeEvent{Width: w, Height: h})
}

func (p *pair) theme(name string, s widget.Scheme, scrimBlur float64) {
	p.t.Helper()
	p.both(name, func(r *widget.Root) {
		th, err := testtheme.New(s)
		if err != nil {
			p.t.Fatal(err)
		}
		th.ScrimBlur = scrimBlur
		r.SetTheme(th)
	})
}

// testPattern is a gradient with hard edges to look at scaled.
func testPattern() *gfx.Surface {
	s := gfx.NewSurface(60, 40)
	for y := range s.H {
		for x := range s.W {
			i := y*s.Stride + 4*x
			s.Pix[i], s.Pix[i+1], s.Pix[i+2], s.Pix[i+3] = byte(4*x), byte(6*y), byte(((x/10)^(y/10))&1*255), 255
		}
	}
	return s
}

// gallery is a window with many kinds of widgets.
func gallery(root *widget.Root) widget.Widget {
	bar := widget.NewMenuBar().
		AddMenu("File",
			&widget.MenuItem{Label: "New", Shortcut: "Primary+N"},
			&widget.MenuItem{Label: "Open…", Shortcut: "Primary+O"},
			&widget.MenuItem{Label: "Recent", Submenu: []*widget.MenuItem{{Label: "notes.txt"}, {Label: "plan.md"}}},
			widget.Sep(),
			&widget.MenuItem{Label: "Quit"},
		).
		AddMenu("Help", &widget.MenuItem{Label: "About"})
	toolbar := widget.NewToolbar(
		widget.NewIconButton(icon.NewFile, "New file", nil),
		widget.NewIconButton(icon.Folder, "Open folder", nil),
		widget.NewSeparator(),
		widget.NewIconButton(icon.Undo, "Undo", nil),
		widget.NewSpacer(),
		widget.NewSearchField("Search", nil),
	)
	group := widget.NewRadioGroup(nil)
	group.Select(0)
	spinner := widget.NewSpinner()
	controls := widget.Column(
		widget.NewHeading("Buttons"),
		widget.Row(
			widget.NewButton("Normal", nil),
			widget.NewPrimaryButton("Primary", nil),
			widget.WithTooltip(widget.NewButton("Hint", nil), "A tooltip with some words"),
			spinner,
		),
		widget.Row(widget.NewCheckbox("Check me", nil), widget.NewSwitch("Wi-Fi", nil), group.NewRadio("One"), group.NewRadio("Two")),
		widget.Row(widget.Grow(widget.NewSlider(0, 100, 40, nil), 1), widget.NewSpinBox(1, 99, 7, 1, nil)),
		widget.NewExpander("Details", widget.NewParagraph("Some details that were folded away.")),
		widget.NewProgressBar(0.6),
		widget.Row(widget.NewDropdown([]string{"Small", "Medium", "Large"}, 1, nil), widget.NewCountBadge(7), widget.NewChip("Chip"), widget.NewAvatar("Ada Lovelace")),
		widget.NewBanner(widget.BannerKind(0), "A banner that says something."),
		widget.Row(widget.NewImage(testPattern()), widget.NewColorButton(gfx.RGB(30, 140, 200), nil)),
		widget.NewColorPicker(gfx.RGB(200, 60, 120), nil),
		widget.NewParagraph(strings.Repeat("Wrapped text that goes on for several lines, so that the view can scroll. ", 8)),
	).WithPadding(widget.Pad(10)).WithAlign(widget.AlignStretch)

	area := widget.NewTextArea()
	var long strings.Builder
	for i := range 60 {
		fmt.Fprintf(&long, "Line %d: the quick brown fox jumps over the lazy dog, שלום.\n", i)
	}
	area.SetText(long.String())
	rich := widget.NewRichText(widget.Plain("Rich "), widget.B("bold "), widget.I("italic "), widget.Code("code "),
		widget.Span{Text: "large ", Scale: 1.4}, widget.Span{Text: "colour ", Color: gfx.RGB(200, 60, 120)}, widget.Link("link", "x"))
	textPage := widget.Column(
		widget.NewTextField("Your name"),
		widget.NewPasswordField("Password"),
		widget.Grow(area, 1),
		rich,
	).WithPadding(widget.Pad(10)).WithAlign(widget.AlignStretch)

	list := widget.NewList(1000, func(i int) string { return fmt.Sprintf("Row %d of the list", i+1) })
	table := widget.NewTable([]widget.TableColumn{{Title: "Name"}, {Title: "Size", Width: 70, Align: text.AlignRight}}, 200, func(r, c int) string {
		if c == 0 {
			return fmt.Sprintf("file-%03d", r)
		}
		return fmt.Sprint((r * 7919) % 100000)
	})
	lists := widget.Row(widget.Grow(list, 1), widget.Grow(table, 1)).WithPadding(widget.Pad(10)).WithAlign(widget.AlignStretch)

	tabs := widget.NewTabs().
		AddTab("Controls", widget.NewScrollView(controls)).
		AddTab("Text", textPage).
		AddTab("Lists", lists)
	status := widget.NewStatusBar(widget.NewLabel("Ready"))
	return widget.Column(bar, toolbar, widget.Grow(tabs, 1), status).WithGap(0).WithAlign(widget.AlignStretch)
}

// report says what a run met, for setting the limits.
func (p *pair) report() {
	p.t.Logf("%d frames compared, %d copies, %d full frames; at most %d pixels over 2 levels, worst %d levels; %d grey for LCD in transitions",
		p.frames, p.gh.copies, p.gh.full, p.most, p.worst, p.grey)
}

// runs are the settings the pictures are compared in, with the pixels that
// may differ by more than 2 levels in a frame, apart from LCD text in a
// transition (see pair.transition).
type run struct {
	scale float64
	lcd   bool
	allow int
}

func (r run) String() string { return fmt.Sprintf("scale=%g,lcd=%v", r.scale, r.lcd) }

func compareRuns(t *testing.T, runs []run, w, h int, do func(p *pair)) {
	t.Helper()
	for _, r := range runs {
		var scene func(t *testing.T)
		scene = func(t *testing.T) {
			defer hangtest.Scene(t, func() { scene(t) })()
			p := newPair(t, w, h, r.scale, r.lcd, gallery)
			p.allow = r.allow
			do(p)
			p.whole("at the end")
			p.report()
		}
		t.Run(r.String(), scene)
	}
}

// Hover, clicks, typing and the menu.
func TestWidgetsInput(t *testing.T) {
	compareRuns(t, []run{{1, false, 0}, {1, true, 0}, {1.25, true, 0}}, 420, 320, func(p *pair) {
		for _, b := range []string{"Normal", "Primary", "Hint"} {
			r := p.find(a11y.RoleButton, b)
			p.move("hover "+b, r.X+r.W/2, r.Y+r.H/2)
		}
		p.wait("tooltip", 900*time.Millisecond)
		p.move("away", 5, 315)
		p.transition("expanding", func() { p.click("expander", p.find(a11y.RoleButton, "Details")) })
		p.click("check", p.find(a11y.RoleCheckBox, "Check me"))
		p.click("switch", p.find(a11y.RoleToggleButton, "Wi-Fi"))
		p.click("radio", p.find(a11y.RoleRadioButton, "Two"))
		p.click("primary", p.find(a11y.RoleButton, "Primary"))
		p.wait("after clicks", 150*time.Millisecond)
		p.transition("text tab", func() { p.click("text tab", p.find(a11y.RoleTab, "Text")) })
		p.click("field", p.find(a11y.RoleTextField, "Your name"))
		for i, s := range []string{"A", "d", "a", " ", "Love", "lace"} {
			p.send(fmt.Sprint("type ", i), window.TextEvent{Text: s})
		}
		p.wait("caret", 1200*time.Millisecond)
		p.key("left", window.KeyLeft)
		p.key("backspace", window.KeyBackspace)

		p.click("file menu", p.find(a11y.RoleMenuItem, "File"))
		p.wait("menu", 200*time.Millisecond)
		r := p.find(a11y.RoleMenuItem, "Recent")
		p.move("submenu", r.X+r.W/2, r.Y+r.H/2)
		p.wait("submenu", 600*time.Millisecond)
		p.find(a11y.RoleMenuItem, "notes.txt") // it opened
		p.key("escape", window.KeyEscape)
		p.key("escape again", window.KeyEscape)
		p.wait("closed", 200*time.Millisecond)
	})
}

// Scrolling copies pixels on the canvas.
func TestWidgetsScroll(t *testing.T) {
	compareRuns(t, []run{{1, false, 0}, {1.25, true, 0}, {2, false, 0}}, 420, 320, func(p *pair) {
		p.scroll("view", gfx.Rect{X: 100, Y: 120, W: 200, H: 100})
		p.transition("text tab", func() { p.click("text tab", p.find(a11y.RoleTab, "Text")) })
		p.scroll("area", p.find(a11y.RoleTextArea, ""))
		p.transition("lists tab", func() { p.click("lists tab", p.find(a11y.RoleTab, "Lists")) })
		p.scroll("list", gfx.Rect{X: 30, Y: 140, W: 100, H: 100})
		p.scroll("table", gfx.Rect{X: 280, Y: 140, W: 100, H: 100})
		if p.gh.copies == 0 {
			p.t.Error("scrolling copied nothing on the canvas")
		}
	})
}

// A dialog with its shadow, with and without a blurred scrim, the dark
// theme, a toast that fades in, and resizing.
func TestWidgetsDialog(t *testing.T) {
	compareRuns(t, []run{{1, false, 0}, {1.25, true, 0}, {2, false, 0}}, 420, 320, func(p *pair) {
		for _, v := range []struct {
			scheme widget.Scheme
			blur   float64
		}{{widget.Light, 0}, {widget.Light, 6}, {widget.Dark, 0}} {
			name := fmt.Sprintf("scheme %d blur %g", v.scheme, v.blur)
			p.theme(name, v.scheme, v.blur)
			p.both(name+" confirm", func(r *widget.Root) { r.Confirm("Delete file?", "This cannot be undone.", "Delete", "", nil) })
			p.wait(name+" open", 100*time.Millisecond)
			r := p.find(a11y.RoleButton, "Delete")
			p.move(name+" hover", r.X+r.W/2, r.Y+r.H/2)
			p.key(name+" escape", window.KeyEscape)
			p.wait(name+" gone", 100*time.Millisecond)
		}
		p.transition("toast", func() {
			p.both("toast", func(r *widget.Root) { r.ShowToast(widget.Toast{Text: "Saved", Action: "Undo"}) })
		})
		for _, z := range []image.Point{{500, 360}, {501, 361}, {320, 260}, {420, 320}} {
			p.resize(fmt.Sprint("resize ", z), z.X, z.Y)
			p.wait("after resize", 100*time.Millisecond)
		}
	})
}

// The blurred window behind a dialog is drawn once, and again when it
// changes.
func TestWidgetsBackdrop(t *testing.T) {
	defer hangtest.Scene(t, func() { TestWidgetsBackdrop(t) })()
	var labels []*widget.Label
	p := newPair(t, 420, 320, 1.25, false, func(*widget.Root) widget.Widget {
		l := widget.NewLabel("Behind the dialog")
		labels = append(labels, l)
		return widget.Column(widget.NewHeading("Title"), l, widget.NewButton("Button", nil)).WithPadding(widget.Pad(10))
	})
	p.theme("blur", widget.Light, 6)
	was := p.gh.backdrops
	step := func(what string, saved, drawn bool) {
		t.Helper()
		b := p.gh.backdrops
		if (b[0] != was[0]) != saved || (b[1] != was[1]) != drawn {
			t.Errorf("%s: backdrops saved and drawn: %v, before %v", what, b, was)
		}
		was = b
	}
	step("no dialog", false, false)
	p.both("dialog", func(r *widget.Root) { r.Confirm("Delete file?", "This cannot be undone.", "Delete", "", nil) })
	step("dialog", true, false)
	r := p.find(a11y.RoleButton, "Delete")
	p.move("hover", r.X+r.W/2, r.Y+r.H/2)
	p.wait("hovered", 300*time.Millisecond)
	step("hover", false, true)
	i := 0
	p.both("change behind", func(*widget.Root) { labels[i].SetText("Changed behind it"); i++ })
	step("change behind", true, false)
	p.move("leave", 2, 2)
	step("leave", false, true)
	p.key("escape", window.KeyEscape)
	p.wait("gone", 100*time.Millisecond)
	step("closed", false, false)
}

// views is a window with the widgets that draw their content themselves,
// and with pointers to change it.
type views struct {
	terminal *terminal.Output
	points   *chart.Series
	zoom     *widget.ZoomView
}

func (v *views) build(cache *widget.ImageCache, file string) widget.Widget {
	v.terminal = terminal.NewOutput(&terminal.Options{FontSize: 12, Bidi: true})
	for i := range 40 {
		switch i % 10 { // the last ten are in view
		case 2:
			fmt.Fprintf(v.terminal, "\x1b#6twice as wide \x1b[4:3munder\x1b[0m ┌─┐ ░▒▓ \x1b[41mשלום\x1b[0m\r\n")
		case 4, 5:
			fmt.Fprintf(v.terminal, "\x1b#%dand high \x1b[4munder\x1b[0m ┌─┐ ░▒▓ \x1b[41mשלום\x1b[0m\r\n", i%10-1)
			continue
		}
		fmt.Fprintf(v.terminal, "\x1b[%dmline %02d\x1b[0m \x1b[4;1;%dm under \x1b[0m ┌─┬─┐ ░▒▓█ \x1b[7mreverse\x1b[0m\r\n", 31+i%7, i, 41+i%7)
	}
	v.points = chart.NewSeries("Load", nil)
	other := chart.NewSeries("Fan", nil)
	for i := range 50 {
		v.points.Append(float64(i), 50+40*math.Sin(float64(i)/5))
		other.Append(float64(i), float64(i*i%97))
	}
	charts := widget.Row(
		widget.Grow(chart.NewLineChart(v.points, other), 2),
		widget.Grow(chart.NewBarChart([]string{"Mon", "Tue", "Wed"}, chart.BarSeries{Name: "In", Values: []float64{3, 7, 5}}, chart.BarSeries{Name: "Out", Values: []float64{4, 2, 6}}), 2),
		widget.Grow(chart.NewDonut(chart.Slice{Label: "One", Value: 3}, chart.Slice{Label: "Two", Value: 5}, chart.Slice{Label: "Three", Value: 1}), 1),
		widget.Grow(chart.NewGauge(0, 100, 62), 1),
	).WithAlign(widget.AlignStretch)

	v.zoom = widget.NewZoomView()
	v.zoom.SetImage(testPattern())
	v.zoom.PixelGrid = true
	thumb := widget.NewAsyncImage(file)
	thumb.Cache = cache
	var blocks []widget.Block
	for i := range 6 {
		blocks = append(blocks,
			widget.Block{Kind: widget.BlockHeading, Level: 1 + i%3, Spans: []widget.Span{widget.Plain(fmt.Sprint("Part ", i+1))}},
			widget.Block{Kind: widget.BlockParagraph, Spans: []widget.Span{widget.Plain("Some "), widget.B("bold"), widget.Plain(" words, "), widget.Code("code"), widget.Plain(" and a "), widget.Link("link", "x"), widget.Plain(" that wrap around.")}},
			widget.Block{Kind: widget.BlockQuote, Children: []widget.Block{{Kind: widget.BlockParagraph, Spans: []widget.Span{widget.Plain("A quote.")}}}},
			widget.Block{Kind: widget.BlockCode, Code: "func main() {\n\tprintln(1)\n}\n"},
			widget.Block{Kind: widget.BlockTable, HeaderRows: 1, Rows: [][]widget.Block{
				{{Spans: []widget.Span{widget.Plain("Name")}}, {Spans: []widget.Span{widget.Plain("Size")}}},
				{{Spans: []widget.Span{widget.Plain("a.txt")}}, {Spans: []widget.Span{widget.Plain("12")}}},
			}},
		)
	}
	doc := widget.NewScrollView(widget.NewDocView(blocks...))
	bottom := widget.Row(widget.Grow(doc, 2), widget.Grow(v.zoom, 1), widget.Column(widget.WithSize(thumb, 90, 60))).WithAlign(widget.AlignStretch)
	return widget.Column(widget.Grow(v.terminal, 1), widget.Grow(charts, 1), widget.Grow(bottom, 1), widget.NewStatusBar(widget.NewLabel("Ready"))).
		WithGap(4).WithAlign(widget.AlignStretch)
}

// The widgets that draw their content themselves: a terminal, charts, a
// document, a picture to zoom, and one that comes from a cache.
func TestWidgetsViews(t *testing.T) {
	file := filepath.Join(t.TempDir(), "picture.png")
	var b bytes.Buffer
	if err := png.Encode(&b, testPattern()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, r := range []run{{1, false, 0}, {1.25, true, 0}, {2, false, 0}} {
		var scene func(t *testing.T)
		scene = func(t *testing.T) {
			defer hangtest.Scene(t, func() { scene(t) })()
			// Loaded before, so that both Roots show it in the same frame.
			cache := widget.NewImageCache(nil)
			if _, err := cache.Load(context.Background(), file, int(90*r.scale+0.5), int(60*r.scale+0.5)); err != nil {
				t.Fatal(err)
			}
			var both []*views
			p := newPair(t, 640, 480, r.scale, r.lcd, func(*widget.Root) widget.Widget {
				v := new(views)
				both = append(both, v)
				return v.build(cache, file)
			})
			p.allow = r.allow
			change := func(name string, do func(v *views)) {
				t.Helper()
				i := 0
				p.both(name, func(*widget.Root) { do(both[i]); i++ })
			}
			for i := range 5 {
				change(fmt.Sprint("output ", i), func(v *views) { fmt.Fprintf(v.terminal, "more \x1b[3%dmoutput %d\x1b[0m\r\n", 1+i, i) })
			}
			// What the canvas clips away isn't drawn: a whole screen has a
			// hundred glyphs and more.
			masks := p.gh.masks
			change("a letter", func(v *views) { v.terminal.WriteString("x") })
			if n := p.gh.masks - masks; n < 1 || n > 80 {
				t.Errorf("a letter in the terminal took %d masks", n)
			}
			change("rewrite", func(v *views) { fmt.Fprintf(v.terminal, "\x1b[3A\x1b[2Kchanged\x1b[3B\r") })
			p.move("over the terminal", 200, 70)
			p.send("back", window.ScrollEvent{DY: -300, X: 200, Y: 70})
			p.wait("back", 200*time.Millisecond)
			p.scroll("terminal", gfx.Rect{X: 100, Y: 40, W: 200, H: 60})
			for i := range 3 {
				change(fmt.Sprint("point ", i), func(v *views) { v.points.Append(float64(50+i), float64(20*i)) })
			}
			for i, x := range []float64{60, 120, 300, 480, 590} { // each chart shows what is under the pointer
				p.move(fmt.Sprint("chart ", i), x, 230)
				p.wait("tip", 100*time.Millisecond)
			}
			p.scroll("document", gfx.Rect{X: 40, Y: 340, W: 200, H: 80})
			for _, z := range []float64{0.7, 3, 11.5} {
				change(fmt.Sprint("zoom ", z), func(v *views) { v.zoom.SetZoom(z) })
			}
			// A column of pixels right between two of the picture's goes to
			// either of them, by the last bit of a float64.
			p.allow += p.ch.fb.H
			change("turned", func(v *views) { v.zoom.SetRotation(90) })
			p.allow = r.allow
			change("turned back", func(v *views) { v.zoom.SetRotation(0) })
			p.theme("dark", widget.Dark, 0)
			p.whole("at the end")
			p.report()
		}
		t.Run(r.String(), scene)
	}
}
