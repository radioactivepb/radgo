package widget_test

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// The "+" button follows the last tab, stays at the end of a full bar,
// is clicked by pointer and screen reader, and is mirrored right to
// left.
func TestTabBarNew(t *testing.T) {
	for _, dir := range []widget.Direction{widget.DirLTR, widget.DirRTL} {
		bar := widget.NewTabBar()
		bar.Add("One")
		added := 0
		bar.OnNew = func() { added++; bar.Add(fmt.Sprint("New ", added)) }
		h := widgettest.New(t, widget.Column(bar), &widgettest.Options{Width: 400, Height: 100})
		h.Root().SetDirection(dir)
		h.Frame()
		check := func(when string) {
			t.Helper()
			one := h.Find(a11y.RoleTab, "One").Bounds()
			last := h.Find(a11y.RoleTab, bar.Title(bar.Len()-1)).Bounds()
			p := h.Find(a11y.RoleButton, "New tab").Bounds()
			if p.X < 0 || p.X+p.W > 400 {
				t.Errorf("%v %s: + at %v", dir, when, p)
			}
			if bar.Len() < 5 {
				next := last.X + last.W
				if dir == widget.DirRTL {
					next = last.X - p.W
				}
				if p.X != next {
					t.Errorf("%v %s: + at %v, want it after %v", dir, when, p, last)
				}
			} else if want := map[widget.Direction]float64{widget.DirLTR: 400 - p.W, widget.DirRTL: 0}[dir]; p.X != want {
				t.Errorf("%v %s: + at %v in a full bar (first tab %v), want x %v", dir, when, p, one, want)
			}
		}
		check("one tab")
		for range 12 {
			p := h.Find(a11y.RoleButton, "New tab").Bounds()
			h.Click(p.X+p.W/2, p.Y+p.H/2)
			h.Frame()
		}
		if added != 12 || bar.Len() != 13 || bar.Selected() != 0 {
			t.Fatalf("%v: %d added, %d tabs, selected %d", dir, added, bar.Len(), bar.Selected())
		}
		check("full")
		h.Find(a11y.RoleButton, "New tab").Do(a11y.Click)
		if added != 13 {
			t.Errorf("%v: screen reader click: %d", dir, added)
		}
		// The button is drawn where it is, not a tab under it.
		bar.Select(bar.Len() - 1)
		h.Frame()
		p := h.Find(a11y.RoleButton, "New tab").Bounds()
		h.Click(p.X+p.W/2, p.Y+p.H/2)
		if added != 14 || bar.Selected() != 12 && bar.Selected() != 13 {
			t.Errorf("%v: click at the end: added %d, selected %d", dir, added, bar.Selected())
		}
	}
}

// DocTabs shows the page of the selected tab, adds one with "+", closes
// tabs unless OnClose refuses, keeps pages with their tabs when they
// move, and switches with Ctrl+Tab from inside a page.
func TestDocTabs(t *testing.T) {
	docs := widget.NewDocTabs()
	pages := map[string]*widget.TextField{}
	page := func(name string) *widget.TextField {
		f := widget.NewTextField(name)
		f.SetText(name)
		pages[name] = f
		return f
	}
	docs.Add("a", page("a"))
	docs.Add("b", page("b"))
	n := 0
	docs.OnNew = func() (string, widget.Widget) {
		n++
		name := fmt.Sprint("new", n)
		return name, page(name)
	}
	keep := true
	docs.OnClose = func(i int) bool { return !keep }
	var shown []string
	docs.OnSelect = func(i int) { shown = append(shown, docs.Bar().Title(i)) }
	h := widgettest.New(t, docs, &widgettest.Options{Width: 500, Height: 200})
	visible := func(when, want string) {
		t.Helper()
		h.Frame()
		for name, f := range pages {
			if f.Hidden() != (name != want) {
				t.Errorf("%s: page %s hidden %v, want %s shown", when, name, f.Hidden(), want)
			}
		}
		if got := docs.Bar().Title(docs.Selected()); got != want {
			t.Errorf("%s: selected %s, want %s", when, got, want)
		}
		if r := pages[want].Rect(); r.W != 500 || r.Y+r.H != 200 || r.Y == 0 {
			t.Errorf("%s: page at %v", when, r)
		}
	}
	visible("start", "a")
	b := h.Find(a11y.RoleTab, "b").Bounds()
	h.Click(b.X+10, b.Y+b.H/2)
	visible("click", "b")

	plus := h.Find(a11y.RoleButton, "New tab").Bounds()
	h.Click(plus.X+plus.W/2, plus.Y+plus.H/2)
	visible("+", "new1")
	if !pages["new1"].Focused() {
		t.Error("the new page has not the focus")
	}
	h.Press(window.KeyTab, window.ModCtrl)
	visible("Ctrl+Tab", "a")
	h.Press(window.KeyPageUp, window.ModCtrl)
	visible("Ctrl+PgUp", "new1")

	closeShown := func() {
		r := docs.Bar().TabRect(docs.Selected())
		h.Click(r.X+r.W-15, r.Y+r.H/2)
	}
	closeShown()
	if docs.Len() != 3 {
		t.Fatalf("closed against OnClose: %d tabs", docs.Len())
	}
	keep, shown = false, nil
	closeShown()
	delete(pages, "new1")
	visible("closed", "b")
	if docs.Len() != 2 || len(shown) != 1 || shown[0] != "b" {
		t.Errorf("after close: %d tabs, told %v", docs.Len(), shown)
	}

	// Moving a tab moves its page.
	docs.Bar().Reorderable = true
	docs.Bar().Focus()
	h.Press(window.KeyPageUp, window.ModCtrl|window.ModShift)
	if docs.Page(0) != widget.Widget(pages["b"]) || docs.Page(1) != widget.Widget(pages["a"]) {
		t.Error("the pages did not move with the tabs")
	}
	visible("moved", "b")

	pages["b"].Focus()
	gone := pages["b"]
	docs.Remove(0)
	delete(pages, "b")
	visible("removed", "a")
	if !pages["a"].Focused() || gone.Hidden() {
		t.Errorf("removed: focus moved on %v, removed page hidden %v", pages["a"].Focused(), gone.Hidden())
	}
	docs.Remove(0)
	if docs.Len() != 0 || docs.Selected() != -1 {
		t.Errorf("empty: %d, %d", docs.Len(), docs.Selected())
	}
}

// The keys go on working after a page with nothing to focus, and "+"
// tells the app of the first tab too.
func TestDocTabsPlainPages(t *testing.T) {
	docs := widget.NewDocTabs()
	n := 0
	docs.OnNew = func() (string, widget.Widget) {
		n++
		return fmt.Sprint("new", n), widget.NewTextField("")
	}
	var shown []int
	docs.OnSelect = func(i int) { shown = append(shown, i) }
	h := widgettest.New(t, docs, &widgettest.Options{Width: 500, Height: 200})
	h.Find(a11y.RoleButton, "New tab").Click()
	h.Frame()
	if len(shown) != 1 || shown[0] != 0 {
		t.Errorf("the first tab by +: told %v", shown)
	}
	docs.Add("plain", widget.NewLabel("nothing here"))
	for _, want := range []int{1, 0, 1} {
		h.Press(window.KeyTab, window.ModCtrl)
		h.Frame()
		if docs.Selected() != want {
			t.Fatalf("Ctrl+Tab: tab %d, want %d", docs.Selected(), want)
		}
	}
}
