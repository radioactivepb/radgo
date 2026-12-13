package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/window"
)

func TestTabBar(t *testing.T) {
	tb := NewTabBar()
	var picked, closed []int
	tb.OnSelect = func(i int) { picked = append(picked, i) }
	tb.OnClose = func(i int) { closed = append(closed, i) }
	for _, s := range []string{"Shopping", "Plan", "A rather long note title that will not fit"} {
		tb.Add(s)
	}
	tb.SetModified(1, true)
	tb.SetIcon(0, searchIcon)
	r, _ := newTestRoot(t, 600, 80, Column(tb, NewSpacer()))
	if tb.Selected() != 0 {
		t.Fatalf("first tab not selected: %d", tb.Selected())
	}
	tr1 := tb.tabRect(1)
	click(r, tr1.X+20, tr1.Y+tr1.H/2)
	if tb.Selected() != 1 || len(picked) != 1 || picked[0] != 1 {
		t.Fatalf("click: sel %d picked %v", tb.Selected(), picked)
	}
	cr := tb.closeRect(2)
	click(r, cr.X+cr.W/2, cr.Y+cr.H/2)
	if len(closed) != 1 || closed[0] != 2 || tb.Selected() != 1 {
		t.Fatalf("close button: closed %v sel %d", closed, tb.Selected())
	}
	snapshot(t, r, "tabbar")
	// Removing keeps the selection on the same tab.
	tb.Remove(0)
	if tb.Selected() != 0 || tb.Title(0) != "Plan" {
		t.Fatalf("after Remove(0): sel %d %q", tb.Selected(), tb.Title(0))
	}
	tb.Remove(0) // selected: moves to the neighbour
	if tb.Selected() != 0 || tb.Len() != 1 {
		t.Fatalf("after removing the selected tab: sel %d len %d", tb.Selected(), tb.Len())
	}
	tb.Remove(0)
	if tb.Selected() != -1 {
		t.Fatal("empty bar has a selection")
	}
	// Many tabs shrink, then scroll; the selected one stays visible.
	for i := 0; i < 20; i++ {
		tb.Add("Note")
	}
	tb.Select(19)
	r.Layout()
	if rr := tb.tabRect(19); rr.X+rr.W > tb.Rect().W+0.5 || rr.X < 0 {
		t.Errorf("selected tab off screen: %v", rr)
	}
	tb.Focus()
	press(r, window.KeyHome, 0)
	if tb.Selected() != 0 {
		t.Errorf("Home: %d", tb.Selected())
	}
	tree := r.AccessTree("t")
	if n := find(tree, a11y.RoleTab, "Note"); n == nil {
		t.Errorf("no tab nodes:\n%s", dump(tree))
	}
}
