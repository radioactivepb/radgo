package dock

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// An open list, submenu or popover moves with the panel it hangs from.
func TestPopupsMoveWithPanel(t *testing.T) {
	items := func() []*widget.MenuItem {
		return []*widget.MenuItem{{Label: "target"}, {Label: "more", Submenu: []*widget.MenuItem{{Label: "inner"}}}}
	}
	for name, open := range map[string]func() (widget.Widget, func(h *widgettest.Harness)){
		"dropdown": func() (widget.Widget, func(h *widgettest.Harness)) {
			d := widget.NewDropdown([]string{"target", "b"}, 0, nil)
			return d, func(h *widgettest.Harness) { h.Root().SetFocus(d); h.Press(window.KeySpace, 0) }
		},
		"menu button": func() (widget.Widget, func(h *widgettest.Harness)) {
			b := widget.NewMenuButton("menu", items()...)
			return b, func(h *widgettest.Harness) { h.Root().SetFocus(b); h.Press(window.KeySpace, 0) }
		},
		"popover": func() (widget.Widget, func(h *widgettest.Harness)) {
			b := widget.NewButton("open", nil)
			return b, func(*widgettest.Harness) { b.ShowPopover(widget.NewLabel("target"), window.PopupBelow, nil) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, show := open()
			d := New([]*Panel{{ID: "p", Title: "P", Content: widget.Column(w)}, {ID: "o", Title: "O", Content: widget.NewLabel("o")}},
				Layout{Root: lay(t, "H([p] C)")}, &Options{Center: widget.NewTextField("")})
			h := widgettest.New(t, d, &widgettest.Options{Width: 900, Height: 600})
			h.Frame()
			show(h)
			h.Frame()
			gap := func() gfx.Point {
				n := h.FindAll(a11y.RoleNone, "target")
				if len(n) == 0 {
					t.Fatal("the popup is closed")
				}
				b, r := n[len(n)-1].Node().Bounds, w.WidgetBase().WindowRect()
				return gfx.Point{X: b.X - r.X, Y: b.Y - r.Y}
			}
			was, y := gap(), w.WidgetBase().WindowRect().Y
			for range 5 { // past what the first accessibility tree sets off
				h.Frame()
			}
			d.Move("o", "", Top)
			h.Frame()
			h.Frame()
			if w.WidgetBase().WindowRect().Y == y {
				t.Fatal("the panel did not move")
			}
			if g := gap(); math.Abs(g.X-was.X) > 1 || math.Abs(g.Y-was.Y) > 1 {
				t.Errorf("the popup is at %v from its owner, was at %v", g, was)
			}
		})
	}
}
