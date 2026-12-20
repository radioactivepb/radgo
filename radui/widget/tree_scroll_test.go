package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/window"
)

func scrollTestTree() *Tree[int] {
	kids := func(n int) []int {
		if n == 0 {
			c := make([]int, 40)
			for i := range c {
				c[i] = i + 1
			}
			return c
		}
		return nil
	}
	return NewTree([]int{0}, kids, func(n int) string { return "node" })
}

// Issue #68: the End key in a laid-out Tree taller than its view must not
// panic (the scroll area pointed at a discarded List).
func TestTreeEndKeyScrolls(t *testing.T) {
	tr := scrollTestTree()
	r, _ := newTestRoot(t, 300, 200, tr)
	tr.SetExpanded(0, true)
	r.Layout()
	tr.Focus()
	press(r, window.KeyEnd, 0)
	r.Layout()
	if want := 41*tr.rowH() - tr.Bounds().H; tr.s.off.Y != want {
		t.Fatalf("off.Y = %v, want %v", tr.s.off.Y, want)
	}
}

// Issue #68: SetExpanded then SelectNode before the next layout scrolls.
func TestTreeSelectNodeBeforeLayout(t *testing.T) {
	tr := scrollTestTree()
	r, _ := newTestRoot(t, 300, 200, tr)
	tr.SetExpanded(0, true)
	if !tr.SelectNode(40) {
		t.Fatal("node 40 not found")
	}
	r.Layout()
	if tr.s.off.Y <= 0 {
		t.Fatalf("off.Y = %v, want > 0", tr.s.off.Y)
	}
}
