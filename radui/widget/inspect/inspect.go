// Package inspect is a debugging overlay for a radui window, for app
// developers working on layout, focus, accessibility and repaint cost.
// It is opt-in: an app attaches it to a Root, usually only in debug
// builds or behind a flag, and a key (Ctrl+Shift+I, Cmd+Shift+I on
// macOS) shows and hides it.
//
//	ins := inspect.Attach(root, nil)
//	defer ins.Detach()
//
// While shown, the overlay
//   - outlines the bounds of every widget, and numbers the widgets Tab
//     moves the focus through (Root.FocusOrder), the focused one in
//     another colour;
//   - highlights the widget under the pointer, its margin (orange) and,
//     for a Flex, its padding (green);
//   - shows a panel with that widget's type, place in the tree, window
//     rectangle, the constraints of its last Measure and what it
//     returned, its Tab stop, and its accessibility node (role, name,
//     description, states, value), as widget.Inspect gives them;
//   - flashes the areas each frame repainted (Root.OnFrame), and shows
//     the last frame's time and the average and worst of the last 60.
//
// The overlay takes no input: the pointer and keyboard reach the app as
// before. Frames that only redraw the overlay itself are left out of the
// flashes and the frame times. A change of the focus or the Tab order
// redraws the badges over the whole window, so the frame that follows
// it counts as the overlay's own and is left out too, even when the app
// repainted something in it. It follows the pointer by polling
// Root.Pointer every 50 ms while shown, so it costs nothing while
// hidden. It is drawn inside the window: layers the Root shows as
// native popup windows (menus, on platforms with popups) are outlined
// where they would be in the window, if at all.
//
// # Status
//
// Experimental: new in 0.3; the overlay's look and the panel's text may
// change. Tested with the widgettest harness only, not yet in a real
// app on a real desktop.
package inspect

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

const (
	defaultFlash = 250 * time.Millisecond
	pollEvery    = 50 * time.Millisecond
	panelEvery   = 250 * time.Millisecond // at most this often for frame times
	maxFlashes   = 32
	frameRing    = 60
)

// Options configure an Inspector. The zero value is the default.
type Options struct {
	// Key and Mods show and hide the overlay. A zero Key means
	// Ctrl+Shift+I (Cmd+Shift+I on macOS: window.ModPrimary).
	Key  window.Key
	Mods window.Mods
	// Flash is how long a repainted area stays tinted: 0 means 250 ms,
	// a negative value turns flashing off.
	Flash time.Duration
}

// Inspector is the overlay of one Root (Attach). Use it on the Root's
// UI goroutine.
type Inspector struct {
	root      *widget.Root
	key       window.Key
	mods      window.Mods
	flashFor  time.Duration
	prevKey   func(*widget.KeyEvent) bool
	prevFrame func(widget.FrameInfo)
	attached  bool

	layer  *widget.Layer
	ov     *overlay
	shown  bool
	stop   func() // cancels the next poll
	panelT func() // cancels a scheduled panel refresh

	target    widget.Widget
	targetR   gfx.Rect
	winR      gfx.Rect        // the overlay's rectangle when the panel was placed
	order     []widget.Widget // FocusOrder when the overlay was last drawn
	focus     widget.Widget
	self      []gfx.Rect // what the inspector damaged since the last frame
	flashGen  int
	frames    [frameRing]time.Duration
	nFrames   int
	lastFrame time.Duration
}

// everything stands for the whole window in the self-damage list.
var everything = gfx.Rect{X: -1e9, Y: -1e9, W: 2e9, H: 2e9}

// Attach installs an Inspector on r, hidden: it chains r.OnKey for its
// key and r.OnFrame for the frame times, calling the functions that
// were set before. A nil o is the default Options.
//
// The key reaches the inspector only through Root.OnKey, so only when
// no widget took it first: a focused widget that handles Ctrl+Shift+I
// itself keeps the key, and Show or a different Options.Key is the way
// around that.
func Attach(r *widget.Root, o *Options) *Inspector {
	in := &Inspector{root: r, key: window.KeyI, mods: window.ModPrimary | window.ModShift, flashFor: defaultFlash, attached: true}
	if o != nil {
		if o.Key != window.KeyUnknown {
			in.key, in.mods = o.Key, o.Mods
		}
		if o.Flash != 0 {
			in.flashFor = o.Flash
		}
	}
	in.prevKey, in.prevFrame = r.OnKey, r.OnFrame
	r.OnKey, r.OnFrame = in.onKey, in.onFrame
	in.ov = newOverlay(in)
	in.layer = &widget.Layer{Widget: in.ov, Overlay: true, Place: func(_, _ widget.Size) gfx.Point { return gfx.Point{} }}
	return in
}

// Detach hides the overlay and puts back the Root's OnKey and OnFrame
// as they were before Attach. Detach inspectors and other tools that
// chain those hooks in the reverse order of attaching them.
func (in *Inspector) Detach() {
	if !in.attached {
		return
	}
	in.Hide()
	in.root.OnKey, in.root.OnFrame = in.prevKey, in.prevFrame
	in.attached = false
}

// Shown reports whether the overlay is showing.
func (in *Inspector) Shown() bool { return in.shown }

// Toggle shows the overlay if hidden and hides it if shown; the key
// calls it.
func (in *Inspector) Toggle() {
	if in.shown {
		in.Hide()
	} else {
		in.Show()
	}
}

// Show shows the overlay above every layer. It does nothing after
// Detach.
func (in *Inspector) Show() {
	if in.shown || !in.attached {
		return
	}
	in.shown = true
	in.target, in.targetR = nil, gfx.Rect{}
	in.self = append(in.self, everything)
	in.root.Push(in.layer)
	in.root.Layout() // the overlay's size, for the panel
	in.winR = gfx.Rect{}
	in.poll()
}

// Hide hides the overlay.
func (in *Inspector) Hide() {
	if !in.shown {
		return
	}
	in.shown = false
	if in.stop != nil {
		in.stop()
		in.stop = nil
	}
	if in.panelT != nil {
		in.panelT()
		in.panelT = nil
	}
	in.flashGen++
	for _, f := range in.ov.flashes {
		f.SetRect(gfx.Rect{})
		f.gen = 0
	}
	in.target = nil
	in.self = append(in.self, everything)
	in.root.Pop(in.layer)
}

// Target returns the widget under the pointer that the overlay
// describes, or nil when hidden or over nothing.
func (in *Inspector) Target() widget.Widget { return in.target }

// Report returns the text of the overlay's panel: the description of
// Target and the frame times. An app can log it or put it on the
// clipboard.
func (in *Inspector) Report() string { return strings.Join(in.report(), "\n") }

func (in *Inspector) onKey(e *widget.KeyEvent) bool {
	if e.Pressed && !e.Repeat && e.Key == in.key && e.Mods&^(window.ModCapsLock|window.ModNumLock) == in.mods {
		in.Toggle()
		return true
	}
	if in.prevKey != nil {
		return in.prevKey(e)
	}
	return false
}

// onFrame keeps the frame times of frames that painted more than the
// overlay, and flashes what they painted.
func (in *Inspector) onFrame(f widget.FrameInfo) {
	if in.prevFrame != nil {
		in.prevFrame(f)
	}
	self := in.self
	in.self = nil
	if !in.shown {
		return
	}
	var app []gfx.Rect
	for _, p := range f.Painted {
		if !covered(p, self) {
			app = append(app, p)
		}
	}
	if len(app) == 0 {
		return
	}
	in.frames[in.nFrames%frameRing] = f.Duration
	in.nFrames++
	in.lastFrame = f.Duration
	in.flash(app)
	if in.panelT == nil {
		in.panelT = in.root.After(panelEvery, func() {
			in.panelT = nil
			in.refreshPanel()
		})
	}
}

// covered reports whether at most a little of p (what region merging
// adds, and rounding to device pixels) lies outside the rectangles of
// self.
func covered(p gfx.Rect, self []gfx.Rect) bool {
	rest := []gfx.Rect{p}
	for _, s := range self {
		s = gfx.Rect{X: s.X - 1, Y: s.Y - 1, W: s.W + 2, H: s.H + 2}
		var next []gfx.Rect
		for _, r := range rest {
			next = append(next, subtract(r, s)...)
		}
		rest = next
		if len(rest) == 0 {
			return true
		}
	}
	var left float64
	for _, r := range rest {
		left += r.W * r.H
	}
	return left <= p.W*p.H/8
}

// subtract returns the parts of r outside s, as up to four rectangles.
func subtract(r, s gfx.Rect) []gfx.Rect {
	i := r.Intersect(s)
	if i.Empty() {
		return []gfx.Rect{r}
	}
	var out []gfx.Rect
	add := func(x0, y0, x1, y1 float64) {
		if x1 > x0 && y1 > y0 {
			out = append(out, gfx.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0})
		}
	}
	rx1, ry1 := r.X+r.W, r.Y+r.H
	ix1, iy1 := i.X+i.W, i.Y+i.H
	add(r.X, r.Y, rx1, i.Y) // above
	add(r.X, iy1, rx1, ry1) // below
	add(r.X, i.Y, i.X, iy1) // left
	add(ix1, i.Y, rx1, iy1) // right
	return out
}

// flash tints rs for the flash time.
func (in *Inspector) flash(rs []gfx.Rect) {
	if in.flashFor < 0 {
		return
	}
	in.flashGen++
	gen := in.flashGen
	for _, r := range rs {
		var box *flashBox
		for _, f := range in.ov.flashes {
			if f.gen == 0 {
				box = f
				break
			}
		}
		if box == nil {
			break // more areas than boxes: the rest go untinted
		}
		box.gen = gen
		in.place(box, r)
	}
	in.root.After(in.flashFor, func() {
		for _, f := range in.ov.flashes {
			if f.gen == gen {
				f.gen = 0
				in.place(f, gfx.Rect{})
			}
		}
	})
}

// place moves w, a child of the overlay, to r (window coordinates),
// noting the damage as the inspector's own.
func (in *Inspector) place(w widget.Widget, r gfx.Rect) {
	b := w.WidgetBase()
	if b.Rect() == r {
		return
	}
	in.self = append(in.self, b.Rect(), r)
	b.SetRect(r)
}

// repaint repaints w, a child of the overlay, as the inspector's own
// damage.
func (in *Inspector) repaint(w widget.Widget) {
	in.self = append(in.self, w.WidgetBase().Rect())
	w.WidgetBase().Invalidate()
}

// poll follows the pointer, the focus order and the layers.
func (in *Inspector) poll() {
	in.stop = nil
	if !in.shown {
		return
	}
	ls := in.root.Layers()
	if len(ls) > 0 && ls[len(ls)-1] != in.layer {
		// A layer was pushed over the overlay: go back on top.
		in.self = append(in.self, everything)
		in.root.Pop(in.layer)
		in.root.Push(in.layer)
	}
	order, focus := in.root.FocusOrder(), in.root.Focus()
	if !slices.Equal(order, in.order) || focus != in.focus {
		in.order, in.focus = order, focus
		in.self = append(in.self, everything)
		in.ov.Invalidate() // the badges' numbers and colours
	}
	t := in.hit(in.root.Pointer())
	var tr gfx.Rect
	if t != nil {
		tr = t.WidgetBase().WindowRect()
	}
	if t != in.target || tr != in.targetR {
		in.target, in.targetR = t, tr
		in.placeHover()
		in.refreshPanel()
	} else if in.ov.WidgetBase().Rect() != in.winR {
		in.refreshPanel() // the window was resized
	}
	in.stop = in.root.After(pollEvery, in.poll)
}

// hit returns the deepest shown widget under p, in the layers above the
// content first, leaving out the overlay.
func (in *Inspector) hit(p gfx.Point) widget.Widget {
	ls := in.root.Layers()
	for i := len(ls) - 1; i >= 0; i-- {
		if ls[i] == in.layer {
			continue
		}
		if w := hitIn(ls[i].Widget, p); w != nil {
			return w
		}
	}
	if c := in.root.Content(); c != nil {
		return hitIn(c, p)
	}
	return nil
}

func hitIn(w widget.Widget, p gfx.Point) widget.Widget {
	b := w.WidgetBase()
	if b.Hidden() || !inside(b.WindowRect(), p) {
		return nil
	}
	ch := b.Children()
	for i := len(ch) - 1; i >= 0; i-- {
		if h := hitIn(ch[i], p); h != nil {
			return h
		}
	}
	return w
}

func inside(r gfx.Rect, p gfx.Point) bool {
	return p.X >= r.X && p.Y >= r.Y && p.X < r.X+r.W && p.Y < r.Y+r.H
}

// placeHover puts the highlight over the target, margin included.
func (in *Inspector) placeHover() {
	h := in.ov.hover
	if in.target == nil || in.targetR.Empty() {
		in.place(h, gfx.Rect{})
		return
	}
	b := in.target.WidgetBase()
	h.margin = b.Margin
	h.padding = widget.Insets{}
	if f, ok := in.target.(*widget.Flex); ok {
		h.padding = f.Padding
	}
	m := h.margin
	r := in.targetR
	out := gfx.Rect{X: r.X - m.Left - 2, Y: r.Y - m.Top - 2, W: r.W + m.Left + m.Right + 4, H: r.H + m.Top + m.Bottom + 4}
	h.inner = gfx.Rect{X: r.X - out.X, Y: r.Y - out.Y, W: r.W, H: r.H}
	if h.WidgetBase().Rect() == out {
		in.repaint(h) // same box, new margin or padding
	}
	in.place(h, out)
}

// refreshPanel shows the report in the panel, in the corner away from
// the pointer.
func (in *Inspector) refreshPanel() {
	if !in.shown {
		return
	}
	p := in.ov.panel
	lines := in.report()
	if !slices.Equal(lines, p.lines) {
		p.lines = lines
		in.repaint(p)
	}
	s := p.size()
	win := in.ov.WidgetBase().Rect()
	in.winR = win
	const gap = 8
	r := gfx.Rect{X: win.W - s.W - gap, Y: win.H - s.H - gap, W: s.W, H: s.H}
	if ptr := in.root.Pointer(); inside(gfx.Rect{X: r.X - gap, Y: r.Y - gap, W: r.W + 2*gap, H: r.H + 2*gap}, ptr) {
		r.X, r.Y = gap, gap
	}
	r.X, r.Y = math.Max(r.X, 0), math.Max(r.Y, 0)
	in.place(p, r)
}

// report is the panel's text, one line each.
func (in *Inspector) report() []string {
	var out []string
	if w := in.target; w != nil {
		out = append(out, describe(w, in.order)...)
	} else {
		out = append(out, "(nothing under the pointer)")
	}
	if in.nFrames > 0 {
		n := min(in.nFrames, frameRing)
		var sum, worst time.Duration
		for _, d := range in.frames[:n] {
			sum += d
			worst = max(worst, d)
		}
		out = append(out, fmt.Sprintf("frame %s  avg %s  max %s  (last %d)", ms(in.lastFrame), ms(sum/time.Duration(n)), ms(worst), n))
	}
	return out
}

// describe is what the panel says about w; order is the Tab order.
func describe(w widget.Widget, order []widget.Widget) []string {
	b := w.WidgetBase()
	info := widget.Inspect(w)
	name := typeName(w)
	head := name
	if b.Label != "" {
		head += fmt.Sprintf(" %q", b.Label)
	}
	out := []string{head}
	var path []string
	for p := b.Parent(); p != nil && len(path) < 6; p = p.WidgetBase().Parent() {
		path = append(path, typeName(p))
	}
	if len(path) > 0 {
		slices.Reverse(path)
		out = append(out, "in "+strings.Join(path, " › "))
	}
	r := b.WindowRect()
	out = append(out, fmt.Sprintf("at %s,%s  size %s×%s", num(r.X), num(r.Y), num(r.W), num(r.H)))
	if info.MeasureValid {
		c := info.Constraints
		out = append(out, fmt.Sprintf("constraints w %s–%s h %s–%s  measured %s×%s",
			num(c.MinW), num(c.MaxW), num(c.MinH), num(c.MaxH), num(info.Measured.W), num(info.Measured.H)))
	} else {
		out = append(out, "constraints: not measured since the last change")
	}
	if m := b.Margin; m != (widget.Insets{}) {
		out = append(out, "margin "+insets(m))
	}
	if f, ok := w.(*widget.Flex); ok && f.Padding != (widget.Insets{}) {
		out = append(out, "padding "+insets(f.Padding))
	}
	if b.Grow != 0 || b.Shrink != 0 {
		out = append(out, fmt.Sprintf("grow %s  shrink %s", num(b.Grow), num(b.Shrink)))
	}
	if i := slices.Index(order, w); i >= 0 {
		out = append(out, fmt.Sprintf("Tab stop %d of %d", i+1, len(order)))
	}
	out = append(out, accessLine(info.Access))
	if d := info.Access.Description; d != "" {
		out = append(out, fmt.Sprintf("  description %q", d))
	}
	if len(info.Virtual) > 0 {
		out = append(out, fmt.Sprintf("  %d virtual parts", len(info.Virtual)))
	}
	return out
}

// accessLine is one line on an accessibility node.
func accessLine(n a11y.Node) string {
	if n.Role == a11y.RoleNone {
		return "a11y: no node of its own"
	}
	s := "a11y: " + roleName(n.Role)
	if n.Name != "" {
		s += fmt.Sprintf(" %q", n.Name)
	} else {
		s += " (no name)"
	}
	if st := stateNames(n.States); st != "" {
		s += " [" + st + "]"
	}
	if v := n.Value; v != nil {
		if v.Text != "" {
			s += fmt.Sprintf(" value %q", v.Text)
		} else {
			s += fmt.Sprintf(" value %s (%s–%s)", num(v.Now), num(v.Min), num(v.Max))
		}
	}
	return s
}

func typeName(w widget.Widget) string {
	return strings.TrimPrefix(fmt.Sprintf("%T", w), "*")
}

func num(v float64) string {
	switch {
	case math.IsInf(v, 1):
		return "inf"
	case math.IsInf(v, -1):
		return "-inf"
	}
	return fmt.Sprintf("%.4g", math.Round(v*10)/10)
}

func insets(i widget.Insets) string {
	return fmt.Sprintf("%s %s %s %s", num(i.Top), num(i.Right), num(i.Bottom), num(i.Left))
}

func ms(d time.Duration) string {
	return fmt.Sprintf("%.1f ms", float64(d)/float64(time.Millisecond))
}
