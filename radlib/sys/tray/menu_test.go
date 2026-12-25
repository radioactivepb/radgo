package tray

import (
	"reflect"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func TestMacSameShape(t *testing.T) {
	item := func(s string) *MenuItem { return &MenuItem{Label: s} }
	sep := &MenuItem{Separator: true}
	hiddenSep := &MenuItem{Separator: true, Hidden: true}
	sub := func(items ...*MenuItem) *MenuItem { return &MenuItem{Label: "s", Submenu: items} }
	base := []*MenuItem{item("a"), sep, sub(item("b"))}
	for _, c := range []struct {
		name string
		b    []*MenuItem
		same bool
	}{
		{"other labels and states", []*MenuItem{
			{Label: "x", Disabled: true, Check: Radio, Checked: true}, sep, sub(item("y"))}, true},
		{"a hidden item still has its NSMenuItem", []*MenuItem{{Hidden: true}, sep, sub(item("b"))}, true},
		{"a hidden separator has none", []*MenuItem{item("a"), hiddenSep, sep, sub(item("b"))}, true},
		{"separator hidden", []*MenuItem{item("a"), hiddenSep, sub(item("b"))}, false},
		{"one more item", []*MenuItem{item("a"), sep, sub(item("b")), item("c")}, false},
		{"one more in a submenu", []*MenuItem{item("a"), sep, sub(item("b"), item("c"))}, false},
		{"item for separator", []*MenuItem{item("a"), item("-"), sub(item("b"))}, false},
		{"item for submenu", []*MenuItem{item("a"), sep, item("s")}, false},
	} {
		if got := macSameShape(base, c.b); got != c.same {
			t.Errorf("%s: same shape %v, want %v", c.name, got, c.same)
		}
	}
}

func TestMenuSync(t *testing.T) {
	one := []*MenuItem{{Label: "one"}}
	uno := []*MenuItem{{Label: "uno"}}
	two := []*MenuItem{{Label: "1"}, {Label: "2"}}
	s := &menuSync{inPlace: true}
	step := func(c []*MenuItem, main bool, want menuStep) {
		t.Helper()
		if got := s.set(c, main); got != want {
			t.Errorf("set(%q, main %v) = %d, want %d", c[0].Label, main, got, want)
		}
	}
	nothingWaits := func() {
		t.Helper()
		if c, ok := s.take(); ok {
			t.Errorf("%q waits", c[0].Label)
		}
	}
	step(one, true, menuBuild)
	step(uno, true, menuChange)
	step(one, false, menuChange) // queued to the main thread
	nothingWaits()
	// A queued change may still be on its way: the main thread must not
	// change the same NSMenuItems ahead of it.
	step(uno, true, menuBuild)
	step(one, true, menuChange)

	step(two, false, menuLater)
	if c, ok := s.take(); !ok || len(c) != 2 {
		t.Fatalf("take %v %v", c, ok)
	}
	nothingWaits()
	// What waits is dropped for a newer menu, however it is shown.
	step(two, false, menuLater)
	step(uno, false, menuChange)
	nothingWaits()
	step(two, false, menuLater)
	step(uno, true, menuBuild)
	nothingWaits()

	// An empty menu has no NSMenu to change.
	if got := s.set(nil, true); got != menuBuild {
		t.Errorf("set(nil) = %d", got)
	}
	if got := s.set(nil, true); got != menuBuild {
		t.Errorf("set(nil) again = %d", got)
	}
	step(one, false, menuLater)
	if c, ok := s.take(); !ok || s.set(c, true) != menuBuild {
		t.Errorf("Poll: %v %v", c, ok)
	}
	// An empty menu can wait too.
	s.set(nil, false)
	if c, ok := s.take(); !ok || c != nil {
		t.Errorf("take %v %v, want the empty menu", c, ok)
	}

	// Without in place changes every menu is built.
	s = &menuSync{}
	step(one, true, menuBuild)
	step(uno, true, menuBuild)
	step(one, false, menuLater)
}

func TestMenuEvents(t *testing.T) {
	got := make(chan bool, 16)
	hold := make(chan struct{})
	e := newMenuEvents(func(open bool) {
		got <- open
		<-hold
	})
	next := func() bool {
		t.Helper()
		select {
		case v := <-got:
			return v
		case <-time.After(testutil.Scale(5 * time.Second)):
			t.Fatal("no call")
			return false
		}
	}
	// false first and repeats are dropped; push waits for no call.
	for _, v := range []bool{false, true, true, false, false, true} {
		e.push(v)
	}
	var seen []bool
	for range 3 {
		seen = append(seen, next())
		hold <- struct{}{}
	}
	if !reflect.DeepEqual(seen, []bool{true, false, true}) {
		t.Errorf("calls %v", seen)
	}
	// Nothing starts after close, not even what was queued.
	e.push(false)
	next()
	e.push(true)
	e.close()
	e.close()
	close(hold)
	e.push(false)
	select {
	case v := <-got:
		t.Errorf("call %v after close", v)
	case <-time.After(100 * time.Millisecond):
	}

	none := newMenuEvents(nil)
	none.push(true)
	none.close()
}
