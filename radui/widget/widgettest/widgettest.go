// Package widgettest drives a widget tree in tests, with no window and no
// display: build the tree, give it a size, send key, mouse, text and
// input-method events, run frames on a fake clock, find widgets by role
// and accessible name, and check their text, focus, selection and
// pixels, against a golden image if wanted.
//
// A Harness is a widget.Root on an offscreen host. Its clock stands
// still until the test moves it (Advance, Settle), so timers, animations
// and double clicks happen when the test says, not when the machine
// gets round to them. Its default theme uses fonts bundled with this
// package (subsets of Inter and DejaVu Sans), never the machine's, so
// sizes, positions and pixels are the same on Linux, macOS and Windows
// and in CI without any fonts installed. Its locale is en-US unless
// Options say otherwise, and it does not follow the desktop's light or
// dark mode.
//
// Widgets are found through the accessibility tree (widget.Root.AccessTree),
// the same view a screen reader has: by role (a11y.RoleButton) and name
// (a button's label, a form field's label). A test that can find its
// controls this way also checks that they are accessible.
//
//	h := widgettest.New(t, form, nil)
//	h.Find(a11y.RoleTextField, "Name").Type("Ada")
//	h.Find(a11y.RoleButton, "Save").Click()
//	if got := h.Find(a11y.RoleLabel, "Saved").Text(); got != "Saved" { ... }
//	h.Golden("testdata/form.png", widgettest.Tolerance{Channel: 8, Pixels: 20})
//
// Every input method runs a frame after it, as the event loop would, so
// layout is current and callbacks posted with Root.Post have run when it
// returns. The methods that can fail call t.Fatal, and are meant to be
// called from the test's goroutine.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Pixel output is pure Go
// and identical across operating systems in practice; arm64 may differ
// from amd64 by a level or two in anti-aliased edges, which is what
// Tolerance is for. Not exercised yet: real app suites outside this
// module, and HiDPI scales other than 1 and 2.
package widgettest

import (
	"fmt"
	"image"
	"image/color"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testfont"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/testhook"
	"git.radon.win/radon/radgo/radui/window"
)

// Options configures New. A nil *Options means the zero Options.
type Options struct {
	// Width and Height are the window's content size in logical pixels;
	// zero means 800 by 600.
	Width, Height int
	// Scale is the device pixels per logical pixel; zero means 1.
	Scale float64
	// Theme is the theme to use; nil means Theme(widget.Light).
	Theme *widget.Theme
	// Start is the fake clock's first reading; zero means midnight UTC
	// on 1 January 2026.
	Start time.Time
	// FrameInterval is how far Advance and Settle move the clock per
	// frame; zero means 1/60 s.
	FrameInterval time.Duration
	// Locale is the BCP 47 tag of the locale for dates, numbers and
	// radui's built-in text, such as the labels of standard buttons
	// and menus (widget.Root.SetLocale); empty means "en-US", never
	// the environment's, so results do not depend on the machine.
	Locale string
}

// doubleClick is the Root's double-click interval (widget/root.go).
const doubleClick = 450 * time.Millisecond

// Harness is a widget.Root on an offscreen host with a fake clock.
type Harness struct {
	tb    testing.TB
	root  *widget.Root
	host  *host
	now   time.Time
	frame time.Duration

	pointer   gfx.Point
	lastPress struct {
		at  time.Time
		pos gfx.Point
		ok  bool
	}
}

// Theme returns widget.NewTheme's theme for scheme s with the fonts
// bundled with this package instead of the machine's, and with
// NoStemDarkening set. That gives text of every colour full gamma
// correction and nothing else on every system, where the text renderer's
// defaults differ between them (see package text), so golden images hold
// everywhere; the app's own text can look a little lighter or heavier.
func Theme(s widget.Scheme) (*widget.Theme, error) {
	fs, err := testfont.Fonts()
	if err != nil {
		return nil, err
	}
	th := widget.NewThemeFonts(s, fs.Regular, fs.Bold, fs.Mono).
		WithFonts(widget.Italic, fs.Italic).WithFonts(widget.BoldItalic, fs.BoldItalic)
	th.NoStemDarkening = true
	return th, nil
}

// New returns a harness showing content, laid out and with one frame
// run. content may be nil and set later with h.Root().SetContent.
func New(tb testing.TB, content widget.Widget, opt *Options) *Harness {
	tb.Helper()
	var o Options
	if opt != nil {
		o = *opt
	}
	if o.Width <= 0 {
		o.Width = 800
	}
	if o.Height <= 0 {
		o.Height = 600
	}
	if o.Scale <= 0 {
		o.Scale = 1
	}
	if o.Start.IsZero() {
		o.Start = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	if o.FrameInterval <= 0 {
		o.FrameInterval = time.Second / 60
	}
	if o.Locale == "" {
		o.Locale = "en-US"
	}
	loc, err := locale.Parse(o.Locale)
	if err != nil {
		tb.Fatalf("widgettest: locale: %v", err)
	}
	if o.Theme == nil {
		th, err := Theme(widget.Light)
		if err != nil {
			tb.Fatalf("widgettest: theme: %v", err)
		}
		o.Theme = th
	}
	h := &Harness{tb: tb, host: &host{w: o.Width, h: o.Height, scale: o.Scale}, now: o.Start, frame: o.FrameInterval}
	h.root = widget.NewRoot(h.host, o.Theme)
	h.root.FollowSystem = false
	h.root.SetLocale(loc)
	testhook.SetClock(h.root, func() time.Time { return h.now })
	if content != nil {
		h.root.SetContent(content)
	}
	h.Frame()
	return h
}

// Root returns the harness's Root, for what the harness has no method
// for: layers, dialogs, the clipboard, SetFocus.
func (h *Harness) Root() *widget.Root { return h.root }

// Now returns the fake clock's time.
func (h *Harness) Now() time.Time { return h.now }

// Size returns the window's content size in logical pixels.
func (h *Harness) Size() (w, ht int) { return h.host.w, h.host.h }

// Resize changes the window's content size and runs a frame.
func (h *Harness) Resize(w, ht int) {
	h.tb.Helper()
	h.host.w, h.host.h = w, ht
	h.root.Invalidate()
	h.Frame()
}

// Frame runs one frame without moving the clock: posted functions, due
// timers, animations, layout and paint.
func (h *Harness) Frame() {
	h.tb.Helper()
	if err := h.root.Frame(); err != nil {
		h.tb.Fatalf("widgettest: frame: %v", err)
	}
}

// Advance moves the clock forward by d one frame interval at a time,
// running a frame at each step, so timers fire and animations progress
// as they would on screen.
func (h *Harness) Advance(d time.Duration) {
	h.tb.Helper()
	for d > 0 {
		step := min(d, h.frame)
		h.now = h.now.Add(step)
		d -= step
		h.Frame()
	}
}

// Settle runs frames, moving the clock one frame interval each, until
// the Root needs none now (no animation, layout or repaint pending), or
// until maxFrames have run; zero means 600 (10 s at 60 frames per
// second). It reports whether the Root went idle. Pending timers do not
// count: use Advance to reach them. A widget that animates for ever
// (a busy Spinner) never settles.
func (h *Harness) Settle(maxFrames int) bool {
	h.tb.Helper()
	if maxFrames <= 0 {
		maxFrames = 600
	}
	for range maxFrames {
		if h.idle() {
			return true
		}
		h.now = h.now.Add(h.frame)
		h.Frame()
	}
	return h.idle()
}

func (h *Harness) idle() bool { return h.root.Deadline() != 0 && !testhook.Animating(h.root) }

// --- input ---

// Send hands ev to the Root and runs a frame. Use it for events the
// other methods do not make (drops, window focus, appearance changes).
// Events need no Window.
func (h *Harness) Send(ev window.Event) {
	h.tb.Helper()
	h.root.Handle(ev)
	h.Frame()
}

// Move moves the pointer to (x, y), window coordinates in logical
// pixels.
func (h *Harness) Move(x, y float64) {
	h.tb.Helper()
	h.pointer = gfx.Point{X: x, Y: y}
	h.Send(window.PointerEvent{Kind: window.PointerMove, X: x, Y: y, Mods: h.root.Mods()})
}

// MouseDown presses button b at (x, y) after moving the pointer there.
func (h *Harness) MouseDown(b window.Button, x, y float64) {
	h.tb.Helper()
	if h.pointer != (gfx.Point{X: x, Y: y}) {
		h.Move(x, y)
	}
	h.lastPress.at, h.lastPress.pos, h.lastPress.ok = h.now, h.pointer, true
	h.Send(window.ButtonEvent{Button: b, Pressed: true, X: x, Y: y, Mods: h.root.Mods()})
}

// MouseUp releases button b at (x, y) after moving the pointer there.
func (h *Harness) MouseUp(b window.Button, x, y float64) {
	h.tb.Helper()
	if h.pointer != (gfx.Point{X: x, Y: y}) {
		h.Move(x, y)
	}
	h.Send(window.ButtonEvent{Button: b, Pressed: false, X: x, Y: y, Mods: h.root.Mods()})
}

// Click clicks the left button at (x, y). It is always a single click:
// when the last press was near (x, y) within the double-click interval,
// the clock first advances past it.
func (h *Harness) Click(x, y float64) {
	h.tb.Helper()
	h.clickButton(window.ButtonLeft, x, y)
}

// RightClick clicks the right button at (x, y), as Click does.
func (h *Harness) RightClick(x, y float64) {
	h.tb.Helper()
	h.clickButton(window.ButtonRight, x, y)
}

func (h *Harness) clickButton(b window.Button, x, y float64) {
	h.tb.Helper()
	lp := h.lastPress
	if lp.ok && h.now.Sub(lp.at) < doubleClick && abs(lp.pos.X-x) < 5 && abs(lp.pos.Y-y) < 5 {
		h.Advance(doubleClick - h.now.Sub(lp.at))
	}
	h.MouseDown(b, x, y)
	h.MouseUp(b, x, y)
}

// DoubleClick double-clicks the left button at (x, y).
func (h *Harness) DoubleClick(x, y float64) {
	h.tb.Helper()
	h.Click(x, y)
	h.MouseDown(window.ButtonLeft, x, y)
	h.MouseUp(window.ButtonLeft, x, y)
}

// Drag presses the left button at (x0, y0), moves to (x1, y1) in steps
// pointer moves, and releases it there; steps below 1 means 1.
func (h *Harness) Drag(x0, y0, x1, y1 float64, steps int) {
	h.tb.Helper()
	steps = max(steps, 1)
	h.MouseDown(window.ButtonLeft, x0, y0)
	for i := 1; i <= steps; i++ {
		f := float64(i) / float64(steps)
		h.Move(x0+(x1-x0)*f, y0+(y1-y0)*f)
	}
	h.MouseUp(window.ButtonLeft, x1, y1)
}

// Scroll scrolls by (dx, dy) lines with the pointer at (x, y); positive
// dy scrolls down.
func (h *Harness) Scroll(x, y, dx, dy float64) {
	h.tb.Helper()
	if h.pointer != (gfx.Point{X: x, Y: y}) {
		h.Move(x, y)
	}
	h.Send(window.ScrollEvent{DX: dx, DY: dy, X: x, Y: y, Mods: h.root.Mods()})
}

// Press presses and releases key k with modifiers mods held, as a key
// press without text (for typing, use Type).
func (h *Harness) Press(k window.Key, mods window.Mods) {
	h.tb.Helper()
	h.KeyDown(k, mods)
	h.KeyUp(k, mods)
}

// KeyDown presses key k with modifiers mods.
func (h *Harness) KeyDown(k window.Key, mods window.Mods) {
	h.tb.Helper()
	h.Send(window.KeyEvent{Key: k, Pressed: true, Mods: mods})
}

// KeyUp releases key k with modifiers mods.
func (h *Harness) KeyUp(k window.Key, mods window.Mods) {
	h.tb.Helper()
	h.Send(window.KeyEvent{Key: k, Pressed: false, Mods: mods})
}

// Type types s into the focused widget as text input, as a keyboard
// does without an input method.
func (h *Harness) Type(s string) {
	h.tb.Helper()
	h.Send(window.TextEvent{Text: s})
}

// IME sends an input-method update to the focused widget, for testing
// composition: a Preedit, then a Commit (CursorBegin and CursorEnd -1
// hide the input method's cursor).
func (h *Harness) IME(ev window.IMEEvent) {
	h.tb.Helper()
	h.Send(ev)
}

// TextInput returns what the Root last told the input method: the
// focused field's spec, and whether text input is on.
func (h *Harness) TextInput() (window.TextInputSpec, bool) {
	return h.host.spec, h.host.textInput
}

// Cursor returns the pointer shape the Root last set.
func (h *Harness) Cursor() window.Cursor { return h.host.cursor }

// --- pixels ---

// Image paints the whole window and returns it, Size times the scale in
// device pixels.
func (h *Harness) Image() *image.RGBA {
	fw, fh := h.host.fbSize()
	s := gfx.NewSurface(fw, fh)
	h.root.Paint(s)
	img := image.NewRGBA(image.Rect(0, 0, s.W, s.H))
	for y := 0; y < s.H; y++ {
		src, dst := s.Pix[y*s.Stride:y*s.Stride+s.W*4], img.Pix[y*img.Stride:]
		for i := 0; i < len(src); i += 4 { // the surface is B, G, R, A
			dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], src[i+3]
		}
	}
	return img
}

// Pixel returns the colour painted at (x, y), window coordinates in
// logical pixels.
func (h *Harness) Pixel(x, y float64) color.RGBA {
	img := h.Image()
	s := h.host.scale
	return img.RGBAAt(int(x*s), int(y*s))
}

// Golden compares Image with the PNG at path, as package-level Golden
// does.
func (h *Harness) Golden(path string, tol Tolerance) {
	h.tb.Helper()
	Golden(h.tb, h.Image(), path, tol)
}

// --- finding widgets ---

// Tree builds the accessibility tree of the window as it is now.
func (h *Harness) Tree() *a11y.Tree { return h.root.AccessTree("") }

// FindAll returns the nodes with role role and name name, in tree
// order. RoleNone matches any role and an empty name any name.
func (h *Harness) FindAll(role a11y.Role, name string) []*Element {
	t := h.Tree()
	var out []*Element
	var walk func(id uint64)
	walk = func(id uint64) {
		n := t.Nodes[id]
		if n == nil {
			return
		}
		if id != t.Root && (role == a11y.RoleNone || n.Role == role) && (name == "" || n.Name == name) {
			out = append(out, &Element{h: h, id: id})
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(t.Root)
	return out
}

// Find returns the one node with role role and name name (see FindAll),
// and fails the test if there is none or more than one.
func (h *Harness) Find(role a11y.Role, name string) *Element {
	h.tb.Helper()
	all := h.FindAll(role, name)
	switch len(all) {
	case 1:
		return all[0]
	case 0:
		h.tb.Fatalf("widgettest: no %s named %q", roleName(role), name)
	default:
		h.tb.Fatalf("widgettest: %d of %s named %q", len(all), roleName(role), name)
	}
	return nil
}

// Focused returns the node with the keyboard focus, or nil.
func (h *Harness) Focused() *Element {
	t := h.Tree()
	if t.Focus == 0 {
		return nil
	}
	return &Element{h: h, id: t.Focus}
}

func roleName(r a11y.Role) string {
	if r == a11y.RoleNone {
		return "node"
	}
	return fmt.Sprintf("role %d node", r)
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

// --- the host ---

// host is an offscreen widget.Host that records what the Root asks of
// the window.
type host struct {
	w, h      int
	scale     float64
	fb        *gfx.Surface
	cursor    window.Cursor
	spec      window.TextInputSpec
	textInput bool
}

func (h *host) fbSize() (int, int) {
	return int(float64(h.w)*h.scale + 0.5), int(float64(h.h)*h.scale + 0.5)
}

func (h *host) Size() (int, int)          { return h.w, h.h }
func (h *host) Scale() float64            { return h.scale }
func (h *host) FramePending() bool        { return false }
func (h *host) Present() error            { return nil }
func (h *host) SetCursor(c window.Cursor) { h.cursor = c }
func (h *host) Framebuffer() *gfx.Surface {
	fw, fh := h.fbSize()
	if h.fb == nil || h.fb.W != fw || h.fb.H != fh {
		h.fb = gfx.NewSurface(fw, fh)
	}
	h.fb.ResetState()
	return h.fb
}
func (h *host) EnableTextInput(s window.TextInputSpec) { h.spec, h.textInput = s, true }
func (h *host) DisableTextInput()                      { h.textInput = false }

var (
	_ widget.Host          = (*host)(nil)
	_ widget.TextInputHost = (*host)(nil)
)
