package widget

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// An action on Alt with a navigation key runs while a list, a grid, a
// table or a tree has the focus, and the selection stays (#680).
func TestAltKeysReachActions(t *testing.T) {
	label := func(i int) string { return "item" }
	l := NewList(9, label)
	g := NewGridView(9, label)
	tb := NewTable([]TableColumn{{Title: "Name"}}, 9, func(row, col int) string { return "item" })
	nodes := []int{0, 1, 2, 3, 4, 5, 6, 7, 8}
	tr := NewTree(nodes, func(n int) []int { return nil }, label)
	for _, c := range []struct {
		name     string
		w        Widget
		sel      func(int)
		selected func() []int
	}{
		{"List", l, l.Select, l.Selected},
		{"GridView", g, g.Select, g.Selected},
		{"Table", tb, tb.List().Select, tb.List().Selected},
		{"Tree", tr, tr.Select, tr.List.Selected},
	} {
		r, _ := newTestRoot(t, 300, 400, c.w)
		ran := ""
		keys := []struct {
			spec string
			key  window.Key
			mods window.Mods
		}{
			{"Alt+Up", window.KeyUp, window.ModAlt},
			{"Alt+Down", window.KeyDown, window.ModAlt},
			{"Alt+Left", window.KeyLeft, window.ModAlt},
			{"Alt+Right", window.KeyRight, window.ModAlt},
			{"Alt+Home", window.KeyHome, window.ModAlt},
			{"Alt+End", window.KeyEnd, window.ModAlt},
			{"Alt+PageUp", window.KeyPageUp, window.ModAlt},
			{"Alt+PageDown", window.KeyPageDown, window.ModAlt},
			{"Alt+Enter", window.KeyEnter, window.ModAlt},
			{"Alt+Shift+Left", window.KeyLeft, window.ModAlt | window.ModShift},
		}
		for _, k := range keys {
			a := NewAction(k.spec, k.spec, func() { ran = k.spec })
			a.SetShortcuts(k.spec)
			r.AddActions(a)
		}
		r.SetFocus(r.content)
		c.sel(5)
		for _, k := range keys {
			if macKeys && (k.key == window.KeyUp || k.key == window.KeyDown) {
				continue // the list's own, as in Finder
			}
			ran = ""
			press(r, k.key, k.mods)
			if ran != k.spec {
				t.Errorf("%s: %s ran %q", c.name, k.spec, ran)
			}
			if got := c.selected(); !slices.Equal(got, []int{5}) {
				t.Errorf("%s: %s left %v selected", c.name, k.spec, got)
				c.sel(5)
			}
		}
	}
}

// Alt+Up and Alt+Down still move the rows of a Reorderable list.
func TestAltMovesReorderableRows(t *testing.T) {
	l := NewList(3, func(i int) string { return "item" })
	l.Reorderable = true
	var moves [][]int
	l.OnMove = func(from []int, to int) { moves = append(moves, append(slices.Clone(from), to)) }
	r, _ := newTestRoot(t, 300, 200, l)
	r.SetFocus(l)
	l.Select(1)
	press(r, window.KeyUp, window.ModAlt)
	press(r, window.KeyDown, window.ModAlt)
	if len(moves) != 2 {
		t.Errorf("moves = %v, want two", moves)
	}
}

func TestAltNav(t *testing.T) {
	const alt, shift, ctrl = window.ModAlt, window.ModShift, window.ModCtrl
	for _, c := range []struct {
		k    window.Key
		m    window.Mods
		mac  bool
		want window.Key
		take bool
	}{
		{window.KeyUp, 0, false, window.KeyUp, true},
		{window.KeyUp, shift, true, window.KeyUp, true},
		{window.KeyUp, alt, false, window.KeyUp, false},
		{window.KeyUp, alt, true, window.KeyHome, true},
		{window.KeyDown, alt | shift, true, window.KeyEnd, true},
		{window.KeyDown, alt | ctrl, true, window.KeyDown, false},
		{window.KeyUp, alt | window.ModSuper, true, window.KeyUp, false},
		{window.KeyLeft, alt, true, window.KeyLeft, false},
		{window.KeyHome, alt, true, window.KeyHome, false},
		{window.KeyEnter, alt, false, window.KeyEnter, false},
	} {
		if k, take := altNav(c.k, c.m, c.mac); k != c.want || take != c.take {
			t.Errorf("altNav(%v, %v, %v) = %v, %v, want %v, %v", c.k, c.m, c.mac, k, take, c.want, c.take)
		}
	}
}
