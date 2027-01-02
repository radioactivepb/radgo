package widget_test

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// Tabs.Side puts the tabs under the pages or beside them, mirrored in a
// right-to-left layout; clicks, arrow keys, the mark of the selected
// tab and what a screen reader is told follow.
func TestTabsSide(t *testing.T) {
	const W, H = 400, 200
	for _, side := range []widget.TabSide{widget.TabsTop, widget.TabsBottom, widget.TabsStart, widget.TabsEnd} {
		for _, dir := range []widget.Direction{widget.DirLTR, widget.DirRTL} {
			one, two := widget.NewLabel("first page"), widget.NewLabel("second page")
			tabs := widget.NewTabs().AddTab("General", one).AddTab("Advanced", two)
			tabs.Side = side
			h := widgettest.New(t, tabs, &widgettest.Options{Width: W, Height: H})
			h.Root().SetDirection(dir)
			h.Frame()
			name := func() string { return [...]string{"top", "bottom", "start", "end"}[side] }

			upright := side == widget.TabsStart || side == widget.TabsEnd
			left := side == widget.TabsStart && dir == widget.DirLTR || side == widget.TabsEnd && dir == widget.DirRTL
			a, b := h.Find(a11y.RoleTab, "General").Bounds(), h.Find(a11y.RoleTab, "Advanced").Bounds()
			page := one.Rect()
			switch {
			case side == widget.TabsTop:
				if a.Y != 0 || page.Y != a.H || page.W != W {
					t.Errorf("%s %v: tab %v page %v", name(), dir, a, page)
				}
			case side == widget.TabsBottom:
				if a.Y+a.H != H || page.Y != 0 || page.H != a.Y || page.W != W {
					t.Errorf("%s %v: tab %v page %v", name(), dir, a, page)
				}
			case left:
				if a.X != 0 || b.Y <= a.Y || page.X != a.W || page.W != W-a.W || page.H != H {
					t.Errorf("%s %v: tabs %v %v page %v", name(), dir, a, b, page)
				}
			default:
				if a.X+a.W != W || b.Y <= a.Y || page.X != 0 || page.W != a.X || page.H != H {
					t.Errorf("%s %v: tabs %v %v page %v", name(), dir, a, b, page)
				}
			}
			if got := h.Find(a11y.RoleTabList, "").Has(a11y.Vertical); got != upright {
				t.Errorf("%s %v: vertical %v", name(), dir, got)
			}

			// The accent mark is on the selected tab, next to the page.
			th := tabs.Theme()
			accent := func(r gfx.Rect) bool {
				x, y := r.X+r.W/2, r.Y+r.H-2.5
				switch {
				case side == widget.TabsBottom:
					y = r.Y + 1.5
				case upright && left:
					x, y = r.X+r.W-1.5, r.Y+r.H/2-2
				case upright:
					x, y = r.X+1.5, r.Y+r.H/2-2
				}
				c := h.Pixel(x, y)
				return c.R == th.Accent.R && c.G == th.Accent.G && c.B == th.Accent.B
			}
			if !accent(a) || accent(b) {
				t.Errorf("%s %v: mark on first %v, on second %v", name(), dir, accent(a), accent(b))
			}

			h.Click(b.X+b.W/2, b.Y+b.H/2)
			if tabs.Selected() != 1 {
				t.Fatalf("%s %v: click on the second tab: %d", name(), dir, tabs.Selected())
			}
			back, on := window.KeyLeft, window.KeyRight
			if dir == widget.DirRTL {
				back, on = on, back
			}
			other := window.KeyUp
			if upright {
				back, on, other = window.KeyUp, window.KeyDown, window.KeyLeft
			}
			h.Press(other, 0)
			if tabs.Selected() != 1 {
				t.Errorf("%s %v: %v moved to %d", name(), dir, other, tabs.Selected())
			}
			h.Press(back, 0)
			if tabs.Selected() != 0 {
				t.Errorf("%s %v: %v: %d", name(), dir, back, tabs.Selected())
			}
			h.Press(on, 0)
			if tabs.Selected() != 1 {
				t.Errorf("%s %v: %v: %d", name(), dir, on, tabs.Selected())
			}
		}
	}
}
