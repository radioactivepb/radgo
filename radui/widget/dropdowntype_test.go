package widget

import (
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/window"
)

// typeKey types one character as the window reports it: the key, the
// text, the release.
func typeKey(r *Root, ch rune) {
	k := window.Key(0)
	if ch == ' ' {
		k = window.KeySpace
	}
	r.Handle(window.KeyEvent{Key: k, Pressed: true})
	r.Handle(window.TextEvent{Text: string(ch)})
	r.Handle(window.KeyEvent{Key: k})
}

var cities = []string{"Austin", "Berlin", "Bern", "", "New Delhi", "New York", "Ürümqi", "berlin"}

// A closed Dropdown picks the next option that starts with what is typed
// (#432).
func TestDropdownTypeAhead(t *testing.T) {
	var got []int
	d := NewDropdown(cities, 0, func(i int) { got = append(got, i) })
	r, _ := newTestRoot(t, 300, 400, Column(d).WithAlign(AlignStart))
	now := time.Unix(1000, 0)
	r.clock = func() time.Time { return now }
	d.Focus()
	for _, c := range []struct {
		typed string
		wait  time.Duration
		want  int
	}{
		{"b", 0, 1},
		{"b", 0, 2}, // the same letter again cycles
		{"b", 0, 7},
		{"b", 0, 1},
		{"bern", 2 * time.Second, 2},  // more letters narrow it down
		{"new y", 2 * time.Second, 5}, // a space is part of the search
		{"ü", 2 * time.Second, 6},
		{"z", 2 * time.Second, 6}, // no match
		{"A", 2 * time.Second, 0},
		{"a", 0, 0}, // the only match: no change
	} {
		now = now.Add(c.wait)
		for _, ch := range c.typed {
			typeKey(r, ch)
		}
		if d.Selected() != c.want || len(r.Layers()) != 0 {
			t.Fatalf("after %q: selected %d, %d layers; want %d, closed", c.typed, d.Selected(), len(r.Layers()), c.want)
		}
	}
	if want := []int{1, 2, 7, 1, 2, 4, 5, 6, 0}; !slices.Equal(got, want) {
		t.Errorf("OnChange got %v, want %v", got, want)
	}
	// Space opens it once nothing is being typed.
	now = now.Add(2 * time.Second)
	typeKey(r, ' ')
	if len(r.Layers()) != 1 || d.Selected() != 0 {
		t.Errorf("Space: %d layers, selected %d", len(r.Layers()), d.Selected())
	}
}

// With its list open, typing highlights the next option; Space or Enter
// picks it.
func TestDropdownTypeAheadInMenu(t *testing.T) {
	var got []int
	d := NewDropdown(cities, 1, func(i int) { got = append(got, i) })
	r, _ := newTestRoot(t, 300, 400, Column(d).WithAlign(AlignStart))
	now := time.Unix(1000, 0)
	r.clock = func() time.Time { return now }
	d.Focus()
	highlighted := func() int {
		m, ok := r.Focus().(*menu)
		if !ok {
			t.Fatalf("focus %T, want the menu", r.Focus())
		}
		return m.hover
	}
	press(r, window.KeyEnter, 0)
	// The search starts after the chosen option, Berlin.
	for i, want := range []int{2, 7, 1} {
		typeKey(r, 'b')
		if h := highlighted(); h != want {
			t.Fatalf("b %d: highlighted %d, want %d", i+1, h, want)
		}
	}
	press(r, window.KeyDown, 0)
	now = now.Add(2 * time.Second)
	for _, ch := range "new y" {
		typeKey(r, ch)
	}
	if h := highlighted(); h != 5 || len(got) != 0 {
		t.Fatalf("highlighted %d, OnChange %v; want 5 and no call yet", h, got)
	}
	now = now.Add(2 * time.Second)
	press(r, window.KeySpace, 0)
	if len(r.Layers()) != 0 || d.Selected() != 5 || !slices.Equal(got, []int{5}) {
		t.Fatalf("Space: %d layers, selected %d, OnChange %v", len(r.Layers()), d.Selected(), got)
	}
}

// A search does not outlive the focus: Space opens the menu right after
// a pick, and after Tab away and back.
func TestDropdownTypeAheadEnds(t *testing.T) {
	d, other := NewDropdown(cities, 0, nil), NewButton("x", nil)
	r, _ := newTestRoot(t, 300, 400, Column(d, other).WithAlign(AlignStart))
	now := time.Unix(1000, 0)
	r.clock = func() time.Time { return now }
	d.Focus()
	typeKey(r, 'b')
	other.Focus()
	d.Focus()
	press(r, window.KeySpace, 0)
	if len(r.Layers()) != 1 {
		t.Fatal("Space after the focus came back did not open")
	}
	typeKey(r, 'n')
	press(r, window.KeyEnter, 0)
	press(r, window.KeySpace, 0)
	if len(r.Layers()) != 1 || d.Selected() != 4 {
		t.Errorf("after a pick: %d layers, selected %d", len(r.Layers()), d.Selected())
	}
}

// Sels outside the options, no options and a DropdownOf.
func TestDropdownTypeAheadEdges(t *testing.T) {
	for _, sel := range []int{-1, 99, int(^uint(0) >> 1), -int(^uint(0)>>1) - 1} {
		d := NewDropdown([]string{"one", "two"}, sel, nil)
		r, _ := newTestRoot(t, 200, 100, Column(d))
		d.Focus()
		typeKey(r, 't')
		if d.Selected() != 1 {
			t.Errorf("sel %d: selected %d, want 1", sel, d.Selected())
		}
	}
	d := NewDropdown(nil, -1, nil)
	r, _ := newTestRoot(t, 200, 100, Column(d))
	d.Focus()
	typeKey(r, 'a')
	var got string
	of := NewDropdownOf([]Choice[string]{{"Red", "r"}, {"Green", "g"}}, "r", func(v string) { got = v })
	r, _ = newTestRoot(t, 200, 100, Column(of))
	of.Focus()
	typeKey(r, 'g')
	if got != "g" {
		t.Errorf("DropdownOf OnChange got %q", got)
	}
}
