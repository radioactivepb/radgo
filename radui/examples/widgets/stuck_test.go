package main

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testfont/testtheme"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// sizedHost is a host whose window can be resized.
type sizedHost struct {
	w, h int
	fb   *gfx.Surface
}

func (h *sizedHost) Size() (int, int) { return h.w, h.h }
func (h *sizedHost) Scale() float64   { return 1 }
func (h *sizedHost) Framebuffer() *gfx.Surface {
	if h.fb == nil || h.fb.W != h.w || h.fb.H != h.h {
		h.fb = gfx.NewSurface(h.w, h.h)
	}
	return h.fb
}
func (h *sizedHost) Present() error          { return nil }
func (h *sizedHost) FramePending() bool      { return false }
func (h *sizedHost) SetCursor(window.Cursor) {}

// gallery is the real gallery, driven with the events a window sends.
type gallery struct {
	t    *testing.T
	h    *sizedHost
	root *widget.Root
	tabs *widget.Tabs
	log  []string
}

func newGallery(t *testing.T) *gallery {
	t.Helper()
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Skip(err)
	}
	g := &gallery{t: t, h: &sizedHost{w: 820, h: 600}}
	g.root = widget.NewRoot(g.h, th)
	g.root.SetContent(build(g.root, th))
	widget.Walk(g.root.Content(), func(w widget.Widget) bool {
		if x, ok := w.(*widget.Tabs); ok {
			g.tabs = x
		}
		return true
	})
	g.root.Layout()
	return g
}

func (g *gallery) send(ev window.Event) {
	g.log = append(g.log, fmt.Sprintf("%T%+v", ev, ev))
	g.root.Handle(ev)
	g.root.Layout()
}

func (g *gallery) move(x, y float64) {
	g.send(window.PointerEvent{Kind: window.PointerMove, X: x, Y: y})
}

func (g *gallery) button(b window.Button, down bool, x, y float64) {
	g.send(window.ButtonEvent{Button: b, Pressed: down, X: x, Y: y})
}

func (g *gallery) click(x, y float64) {
	g.move(x, y)
	g.button(window.ButtonLeft, true, x, y)
	g.button(window.ButtonLeft, false, x, y)
}

func (g *gallery) resize(w, h int) {
	g.h.w, g.h.h = w, h
	g.send(window.ResizeEvent{Width: w, Height: h, FramebufferWidth: w, FramebufferHeight: h})
}

// node returns the bounds of the node with a role and name.
func (g *gallery) node(role a11y.Role, name string) (gfx.Rect, bool) {
	for _, n := range g.root.AccessTree("gallery").Nodes {
		if n.Role == role && n.Name == name {
			return n.Bounds, true
		}
	}
	return gfx.Rect{}, false
}

// checkTabs clicks two tabs with the mouse and fails when one does not
// open.
func (g *gallery) checkTabs() bool {
	g.t.Helper()
	// Close what a click opened on purpose: a menu, a dialog.
	for range 8 {
		g.send(window.KeyEvent{Key: window.KeyEscape, Pressed: true})
		g.send(window.KeyEvent{Key: window.KeyEscape})
	}
	for _, name := range []string{"Text", "Lists"} {
		r, ok := g.node(a11y.RoleTab, name)
		if !ok {
			g.t.Errorf("no tab %q", name)
			return false
		}
		g.click(r.X+r.W/2, r.Y+r.H/2)
		if got := g.tabs.Title(g.tabs.Selected()); got != name {
			g.t.Errorf("a click on the tab %q left %q open, after\n%s", name, got, strings.Join(g.log, "\n"))
			return false
		}
	}
	return true
}

// TestResizeThenClick is radgo #104 as it was reported: on the SEA text
// tab, a drag of the window's corner whose release never comes (AppKit's
// resize loop keeps it), then a click in the text area. After that no
// tab and no button took a click.
func TestResizeThenClick(t *testing.T) {
	for _, edge := range []struct {
		name string
		x, y float64
	}{{"corner", 818, 598}, {"right edge", 818, 300}, {"bottom edge", 400, 598}, {"left edge", 1, 300}} {
		t.Run(edge.name, func(t *testing.T) {
			g := newGallery(t)
			r, _ := g.node(a11y.RoleTab, "SEA text")
			g.click(r.X+r.W/2, r.Y+r.H/2)
			g.button(window.ButtonLeft, true, edge.x, edge.y) // no release
			g.resize(700, 640)
			r, ok := g.node(a11y.RoleTextArea, "Soft-wrapped text")
			if !ok {
				t.Fatal("no text area")
			}
			g.click(r.X+20, r.Y+10)
			g.checkTabs()
		})
	}
}

// TestClicksNeverStuck drives the gallery with random input in which
// left releases are lost, any release may be doubled, and the window
// resizes, loses the focus and loses the pointer in the middle of a
// press. Whatever happened, the next clicks must work. The other buttons
// are released before that: a Root cannot tell a lost right release from
// a right button still held (the window package does that).
func TestClicksNeverStuck(t *testing.T) {
	n := 60
	if testing.Short() {
		n = 15
	}
	for seed := range uint64(n) {
		if !stuckRun(t, seed) {
			return
		}
	}
}

func stuckRun(t *testing.T, seed uint64) bool {
	g := newGallery(t)
	rng := rand.New(rand.NewPCG(seed, 104))
	r, _ := g.node(a11y.RoleTab, "SEA text")
	x, y := r.X+r.W/2, r.Y+r.H/2
	g.click(x, y)
	at := func() (float64, float64) {
		w, h := float64(g.h.w), float64(g.h.h)
		switch rng.IntN(6) {
		case 0: // the resize border
			return []float64{1, w - 2, w - 2, w * rng.Float64()}[rng.IntN(4)], h - 2
		case 1: // outside, as a drag goes
			return w * (rng.Float64()*2 - 0.5), h * (rng.Float64()*2 - 0.5)
		case 2: // the text area, when its tab is open
			if r, ok := g.node(a11y.RoleTextArea, "Soft-wrapped text"); ok {
				return r.X + r.W*rng.Float64(), r.Y + r.H*rng.Float64()
			}
		}
		return w * rng.Float64(), h * rng.Float64()
	}
	others := []window.Button{window.ButtonRight, window.ButtonMiddle, window.ButtonOther}
	btn := func() window.Button {
		if rng.IntN(4) == 0 {
			return others[rng.IntN(3)]
		}
		return window.ButtonLeft
	}
	for range 25 {
		switch rng.IntN(12) {
		case 0, 1:
			x, y = at()
			g.move(x, y)
		case 2, 3:
			x, y = at()
			g.button(btn(), true, x, y)
		case 4, 5:
			g.button(btn(), false, x, y)
		case 6:
			x, y = at()
			g.click(x, y)
			if rng.IntN(2) == 0 {
				g.button(window.ButtonLeft, false, x, y) // doubled
			}
		case 7:
			g.resize(480+rng.IntN(500), 360+rng.IntN(400))
		case 8:
			g.send(window.PointerEvent{Kind: window.PointerLeave, X: x, Y: y})
		case 9:
			g.send(window.FocusEvent{Focused: false})
			if rng.IntN(2) == 0 {
				g.button(window.ButtonLeft, false, x, y)
			}
			g.send(window.FocusEvent{Focused: true})
		case 10:
			g.tabs.Select(9) // the SEA tab, by key say
			g.root.Layout()
		case 11:
			g.send(window.ScrollEvent{DY: float64(rng.IntN(9) - 4), X: x, Y: y})
		}
		if rng.IntN(8) == 0 {
			g.root.Step(nil) // timers: a drag scrolling, tooltips
		}
	}
	for _, b := range others {
		g.button(b, false, x, y)
	}
	if !g.checkTabs() {
		t.Errorf("seed %d", seed)
		return false
	}
	return true
}
