package dock

import (
	"fmt"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/treehook"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// changes are changes of a Dock that move no panel of the test's: another
// opens, is selected, moves or closes around it.
var changes = map[string]func(*Dock){
	"show a closed panel":  func(d *Dock) { d.Show("o") },
	"open a group beside":  func(d *Dock) { d.Move("o", "", End) },
	"split above":          func(d *Dock) { d.Move("o", "", Top) },
	"close the other":      func(d *Dock) { d.Move("o", "", End); d.Close("o") },
	"float another":        func(d *Dock) { d.Show("o"); d.Float("o") },
	"auto-hide another":    func(d *Dock) { d.Move("o", "", Bottom); d.AutoHide("o") },
	"add and remove":       func(d *Dock) { d.AddPanel(&Panel{ID: "n", Title: "n"}); d.RemovePanel("n") },
	"close all but itself": func(d *Dock) { d.Move("o", "", Top); d.Move("o", "", Start); d.Close("o") },
}

func codeDock(t *testing.T) (*Dock, *widgettest.Harness, *widget.CodeEditor) {
	t.Helper()
	c := widget.NewCodeEditor()
	c.SetText("alpha\nbeta\n")
	ps := []*Panel{{ID: "code", Title: "Code", Content: c}, {ID: "o", Title: "Output", Content: widget.NewLabel("o")}}
	d := New(ps, Layout{Root: lay(t, "H([code] C)")},
		&Options{Center: widget.NewTextField(""), AutoHide: true, Floating: FloatWindowsOrInside})
	h := widgettest.New(t, d, &widgettest.Options{Width: 900, Height: 600})
	h.Root().SetFocus(c)
	c.Select(0, 0)
	h.Frame()
	return d, h, c
}

// A panel that does not move keeps its composition, its completion list
// and the focus while the Dock changes around it.
func TestChangeLeavesOtherPanels(t *testing.T) {
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			d, h, c := codeDock(t)
			c.OnComplete = func(int) []widget.CompletionItem {
				return []widget.CompletionItem{{Label: "alphabet"}, {Label: "alpine"}}
			}
			h.Type("al")
			c.Complete()
			h.Frame()
			change(d)
			h.Frame()
			if !c.CompletionsShown() {
				t.Error("the completion list closed")
			}
			// The list is under the caret, also where the editor moved.
			for _, l := range h.FindAll(a11y.RoleList, "") {
				top, caret := l.Node().Bounds.Y, c.CaretRect()
				if c.Root() != nil && math.Abs(top-(caret.Y+caret.H)) > 8 {
					t.Errorf("the list is at y %v, the caret ends at %v", top, caret.Y+caret.H)
				}
			}
			if h.Root().Focus() != widget.Widget(c) {
				t.Errorf("the focus went to %T", h.Root().Focus())
			}
			c.CloseCompletions()
			h.IME(window.IMEEvent{Preedit: "nihon", CursorBegin: 5, CursorEnd: 5})
			h.Frame()
			before := c.Text()
			change(d)
			h.Frame()
			if got := c.Text(); got != before {
				t.Errorf("the preedit was committed: %q", got)
			}
			// The accessibility tree still has the editor.
			if len(h.FindAll(a11y.RoleTextArea, "")) == 0 {
				t.Error("no text input in the accessibility tree")
			}
		})
	}
}

// The group's own header keeps the focus too, and follows a selection the
// app makes.
func TestKeptGroupView(t *testing.T) {
	d, h, _ := testDock(t, "H([a b] C [d])", false)
	g := d.groups[d.m.group("a")]
	h.Root().SetFocus(g.tabs)
	d.Show("b")
	d.Show("c")
	d.SetTitle("b", "renamed")
	h.Frame()
	if d.groups[d.m.group("a")] != g {
		t.Fatal("the group was made again")
	}
	if h.Root().Focus() != widget.Widget(g.tabs) || g.tabs.Selected() != 1 || g.tabs.Title(1) != "renamed" {
		t.Errorf("focus %T, tab %d %q", h.Root().Focus(), g.tabs.Selected(), g.tabs.Title(g.tabs.Selected()))
	}
	if d.panels["b"].Content.WidgetBase().Root() == nil || d.panels["a"].Content.WidgetBase().Root() != nil {
		t.Error("the shown content is not b's")
	}
}

// A view the user scrolled away from the focused field stays where it is,
// whether its panel moves or another one does.
func TestChangeKeepsScroll(t *testing.T) {
	for name, change := range map[string]func(*Dock){
		"another opens": func(d *Dock) { d.Show("o") },
		"it moves":      func(d *Dock) { d.Move("props", "", End) },
	} {
		t.Run(name, func(t *testing.T) {
			var fields []widget.Widget
			for i := range 60 {
				fields = append(fields, widget.NewTextField(fmt.Sprint("field ", i)))
			}
			sv := widget.NewScrollView(widget.Column(fields...))
			ps := []*Panel{{ID: "props", Title: "Props", Content: sv}, {ID: "o", Title: "Output", Content: widget.NewLabel("o")}}
			d := New(ps, Layout{Root: lay(t, "H([props] C)")}, &Options{Center: widget.NewTextField("")})
			h := widgettest.New(t, d, &widgettest.Options{Width: 900, Height: 600})
			h.Root().SetFocus(fields[0])
			h.Frame()
			sv.ScrollTo(gfx.Point{Y: 900})
			h.Frame()
			change(d)
			h.Frame()
			if got := sv.Offset(); got.Y != 900 {
				t.Errorf("scrolled from 900 to %v", got.Y)
			}
			if h.Root().Focus() != fields[0] {
				t.Errorf("the focus went to %T", h.Root().Focus())
			}
		})
	}
}

// What a change takes out of sight does leave the tree.
func TestChangeDetachesWhatGoes(t *testing.T) {
	center := widget.NewTextField("")
	d := New([]*Panel{{ID: "a", Title: "a", Content: widget.NewLabel("a")}, {ID: "b", Title: "b", Content: widget.NewLabel("b")}},
		Layout{Root: lay(t, "H([a b] C)")}, &Options{Documents: true, Center: center})
	h := widgettest.New(t, d, &widgettest.Options{Width: 900, Height: 600})
	h.Frame()
	a, b := d.panels["a"].Content.WidgetBase(), d.panels["b"].Content.WidgetBase()
	d.Show("b")
	h.Frame()
	if a.Root() != nil || a.Parent() != nil || b.Root() == nil {
		t.Error("a is still in the tree, or b is not")
	}
	d.MoveToCenter("b")
	h.Frame()
	if center.Root() != nil || a.Root() == nil || b.Root() == nil {
		t.Errorf("center %v a %v b %v", center.Root() != nil, a.Root() != nil, b.Root() != nil)
	}
}

// The open list of a Dropdown stays beside it when the Dock changes around
// its panel.
func TestChangeMovesOpenList(t *testing.T) {
	dd := widget.NewDropdown([]string{"one", "two", "three"}, 0, nil)
	ps := []*Panel{{ID: "a", Title: "a", Content: widget.Column(dd)}, {ID: "o", Title: "o", Content: widget.NewLabel("o")}}
	d := New(ps, Layout{Root: lay(t, "H([a] C)")}, &Options{Center: widget.NewTextField("")})
	h := widgettest.New(t, d, &widgettest.Options{Width: 900, Height: 600})
	dd.Focus()
	h.Frame()
	h.Press(window.KeySpace, 0)
	h.Frame()
	gap := func() float64 {
		it := h.FindAll(a11y.RoleNone, "two")
		if len(it) != 1 {
			t.Fatalf("%d list items: the list is not open", len(it))
		}
		return it[0].Node().Bounds.Y - dd.WindowRect().Y
	}
	was, y := gap(), dd.WindowRect().Y
	d.Move("o", "", Top)
	h.Frame()
	if dd.WindowRect().Y == y {
		t.Fatal("the panel did not move")
	}
	if now := gap(); now != was {
		t.Errorf("the item is %v below the dropdown, was %v", now, was)
	}
}

// A panel that comes back from a linked Dock into a background tab is held
// for its own Dock's window, though the other Dock let go of it last.
func TestParkedAfterLinkedReset(t *testing.T) {
	one, two := twoWindows(t)
	if !two.d.Move("b", "", End) {
		t.Fatal("b did not move")
	}
	one.d.ResetLayout()
	wantLayout(t, one, "H([a b] C)")
	if r := treehook.WorkRoot(one.field["b"]).(*widget.Root); r != one.r {
		t.Errorf("b is not held for its window: %p", r)
	}
}
