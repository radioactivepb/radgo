package dock

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// deskHost is an offscreen window that takes part in drag and drop.
type deskHost struct {
	w, h     int
	fb       *gfx.Surface
	started  map[string][]byte // what StartDrag was given
	accepted string            // what AcceptDrop said last
}

func (h *deskHost) Size() (int, int)        { return h.w, h.h }
func (h *deskHost) Scale() float64          { return 1 }
func (h *deskHost) FramePending() bool      { return false }
func (h *deskHost) Present() error          { return nil }
func (h *deskHost) SetCursor(window.Cursor) {}
func (h *deskHost) Framebuffer() *gfx.Surface {
	if h.fb == nil {
		h.fb = gfx.NewSurface(h.w, h.h)
	}
	h.fb.ResetState()
	return h.fb
}
func (h *deskHost) AcceptDrop(m string) { h.accepted = m }
func (h *deskHost) StartDrag(data map[string][]byte) bool {
	h.started = data
	return true
}

var _ widget.Dragger = (*deskHost)(nil)

func deskRoot(t *testing.T, w, h int, content widget.Widget) (*widget.Root, *deskHost) {
	t.Helper()
	th, err := widgettest.Theme(widget.Light)
	if err != nil {
		t.Fatal(err)
	}
	host := &deskHost{w: w, h: h}
	r := widget.NewRoot(host, th)
	r.FollowSystem = false
	r.SetContent(content)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	return r, host
}

// anyDrop takes the first type it is offered.
type anyDrop struct{ *widget.Label }

func (anyDrop) AcceptDrop(mimes []string, _ gfx.Point) string {
	if len(mimes) == 0 {
		return ""
	}
	return mimes[0]
}

func (anyDrop) Drop(string, []byte, gfx.Point) {}

// A floating window's only tab, dragged with the pointer out of its
// window and through the desktop onto the main window, docks there
// (#107). The test plays the desktop between two Roots: it offers the
// main window exactly the types the drag carried out, so it fails when
// the drag carries nothing a window can recognize, or the main window
// does not accept it.
//
// The panels' contents take any type a drop offers, as a terminal may: they
// must not get the panel's drag in place of the dock (#313).
func TestDragFloatTabToMainWindow(t *testing.T) {
	for _, tc := range []struct {
		name string
		at   gfx.Point // in the main window, 800 by 600
		pad  string    // after the dropped data
		want string
		side float64 // pulled straight out to the left (-1) or right (1), not down first
	}{
		{"left edge", gfx.Point{X: 4, Y: 300}, "", "H([b] [a] C [d])", 0},
		{"bottom edge", gfx.Point{X: 400, Y: 597}, "", "V(H([a] C [d]) [b])", 0},
		{"out at the left", gfx.Point{X: 4, Y: 300}, "", "H([b] [a] C [d])", -1}, // #159
		{"out at the right", gfx.Point{X: 4, Y: 300}, "", "H([b] [a] C [d])", 1},
		// Windows gives a private format's whole memory block, which may
		// be larger than the data (GlobalSize).
		{"padded data", gfx.Point{X: 4, Y: 300}, "\x00\x00\x00", "H([b] [a] C [d])", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := openTool
			defer func() { openTool = old }()
			var fr *widget.Root
			var fh *deskHost
			openTool = func(_ *widget.Root, content widget.Widget, _ *widget.ToolWindowOptions) (*widget.Root, error) {
				fr, fh = deskRoot(t, 300, 200, content)
				return fr, nil
			}
			var ps []*Panel
			for _, id := range ids5 {
				ps = append(ps, &Panel{ID: id, Title: "Panel " + id, Content: &anyDrop{Label: widget.NewLabel("content " + id)}})
			}
			d := New(ps, Layout{Root: lay(t, "H([a b] C [d])")}, &Options{Center: widget.NewTextField("")})
			mr, mh := deskRoot(t, 800, 600, d)
			if !d.Float("b") {
				t.Fatal("Float")
			}
			if err := fr.Frame(); err != nil {
				t.Fatal(err)
			}
			if err := mr.Frame(); err != nil {
				t.Fatal(err)
			}

			// Press the tab, move down inside the float, then out at its left.
			g := d.groups[d.m.group("b")]
			p := winCenter(g.tabs)
			tr := g.tabs.TabRect(0)
			p.X = g.tabs.WindowRect().X + tr.X + tr.W/2
			move := func(x, y float64) {
				fr.Handle(window.PointerEvent{Kind: window.PointerMove, X: x, Y: y})
			}
			move(p.X, p.Y)
			fr.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: p.X, Y: p.Y})
			if tc.side != 0 {
				for x := p.X; x >= -60 && x <= 360; x += 10 * tc.side {
					move(x, p.Y)
				}
			} else {
				for y := p.Y; y <= 150; y += 10 {
					move(p.X, y)
				}
				if fr.Dragging() == nil {
					t.Fatal("no drag started from the float's only tab")
				}
				if fh.started != nil {
					t.Fatal("handed to the desktop inside the window")
				}
				for x := p.X; x >= -20; x -= 10 {
					move(x, 150)
				}
			}
			if fh.started == nil {
				t.Fatal("not handed to the desktop outside the window")
			}
			// Panels mean nothing to other applications.
			mimes := slices.Sorted(maps.Keys(fh.started))
			if len(mimes) != 1 || !strings.HasPrefix(mimes[0], "x-radui/") {
				t.Fatalf("the drag carries %q", mimes)
			}

			mr.Handle(window.DropEvent{Kind: window.DropEnter, X: 790, Y: 200, Mimes: mimes})
			mr.Handle(window.DropEvent{Kind: window.DropMove, X: tc.at.X, Y: tc.at.Y})
			if mh.accepted != mimes[0] || d.ind.r.Empty() {
				t.Fatalf("accepted %q, indicator %v", mh.accepted, d.ind.r)
			}
			mr.Handle(window.DropEvent{Kind: window.DropDrop, X: tc.at.X, Y: tc.at.Y, Mime: mh.accepted,
				Data: append(slices.Clone(fh.started[mh.accepted]), tc.pad...)})
			fr.Handle(window.DragEndEvent{Action: window.DragCopy, Kind: window.DragEndDropped})
			if err := mr.Frame(); err != nil {
				t.Fatal(err)
			}
			if d.Floating("b") || len(d.floats) != 0 || !d.ind.r.Empty() {
				t.Errorf("still floats, or the indicator stayed: %s", layStr(d))
			}
			if got := layStr(d); got != tc.want {
				t.Errorf("layout %s, want %s", got, tc.want)
			}
		})
	}
}
