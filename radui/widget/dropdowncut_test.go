package widget

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
)

// A choice wider than the box ends before the arrow, in both directions;
// the name and value stay whole (#432).
func TestDropdownLongChoice(t *testing.T) {
	long := "Quarterly revenue report, all regions"
	for _, c := range []struct {
		name string
		dir  Direction
		text string
	}{
		{"ltr", DirLTR, long},
		{"rtl", DirRTL, long},
		{"rtl Hebrew", DirRTL, "דוח הכנסות רבעוני לכל האזורים והמחוזות"},
		{"lines", DirLTR, "first\nsecond line of the choice"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// pixels draws the dropdown with option sel and returns the
			// part of the box from the arrow to the box's end.
			pixels := func(sel int) (*Root, []byte) {
				d := NewDropdown([]string{c.text}, sel, nil)
				d.SetDirection(c.dir)
				r, host := newTestRoot(t, 200, 60, Column(d))
				fb := host.Framebuffer()
				r.Paint(fb)
				pad, box := d.Theme().Padding, d.WindowRect()
				from, to := box.X+box.W-pad-8, box.X+box.W
				if c.dir == DirRTL {
					from, to = box.X, box.X+pad+8
				}
				var out []byte
				for y := int(box.Y); y < 60; y++ {
					for x := int(from); x < int(to); x++ {
						i := y*fb.Stride + x*4
						out = append(out, fb.Pix[i:i+4]...)
					}
				}
				return r, out
			}
			r, with := pixels(0)
			if _, without := pixels(-1); !slices.Equal(with, without) {
				t.Error("the choice draws over the arrow")
			}
			snapshot(t, r, "dropdown-cut-"+c.name)
			n := findNode(r.AccessTree("t"), a11y.RoleComboBox, "")
			if n == nil || n.Name != c.text {
				t.Errorf("accessible node %+v, want the whole choice", n)
			}
		})
	}
}
