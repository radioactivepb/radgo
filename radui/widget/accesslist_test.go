package widget

import (
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// Where a screen reader is when a list takes the arrow keys of a widget
// that keeps the keyboard.

// accFocused returns the node a screen reader is on.
func accFocused(r *Root) *a11y.Node {
	t := r.AccessTree("x")
	return t.Nodes[t.Focus]
}

// checkOneFocus: the node with the Focused state is the tree's focus.
func checkOneFocus(t *testing.T, r *Root) {
	t.Helper()
	tr := r.AccessTree("x")
	for id, n := range tr.Nodes {
		if (n.States&a11y.Focused != 0) != (id == tr.Focus) {
			t.Errorf("%v %q: Focused %v, tree focus %x", n.Role, n.Name, n.States&a11y.Focused != 0, tr.Focus)
		}
	}
}

func TestAccessCompletions(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	c.OnComplete = func(int) []CompletionItem {
		return []CompletionItem{{Label: "Println", Detail: "func(a ...any)"}, {Label: "Printf"}}
	}
	on := func(what string, role a11y.Role, name string) {
		t.Helper()
		r.Frame()
		if f := accFocused(r); f == nil || f.Role != role || f.Name != name {
			t.Fatalf("%s: screen reader on %+v, want %v %q", what, f, role, name)
		}
		checkOneFocus(t, r)
	}
	typeText(r, "Pri")
	c.Complete() // by the program: the list opens on its own
	on("list open", a11y.RoleTextArea, "")
	var names []string
	for _, n := range r.AccessTree("x").Nodes {
		if n.Role == a11y.RoleListItem {
			names = append(names, n.Name+"|"+n.Description)
		}
	}
	slices.Sort(names)
	if want := []string{"Printf|", "Println|func(a ...any)"}; !slices.Equal(names, want) {
		t.Fatalf("items %q, want %q", names, want)
	}
	press(r, window.KeyDown, 0)
	second := accFocused(r).Name
	on("Down", a11y.RoleListItem, second)
	press(r, window.KeyDown, 0)
	first := accFocused(r).Name
	if first == second {
		t.Fatalf("Down again stayed on %q", first)
	}
	typeText(r, "n")
	on("typing", a11y.RoleTextArea, "")
	press(r, window.KeyUp, 0)
	r.Frame()
	if f := accFocused(r); f.Role != a11y.RoleListItem {
		t.Fatalf("Up: on %v", f.Role)
	}
	press(r, window.KeyEscape, 0)
	on("closed", a11y.RoleTextArea, "")

	press(r, window.KeySpace, window.ModCtrl) // asked for by key
	r.Frame()
	if f := accFocused(r); f.Role != a11y.RoleListItem {
		t.Fatalf("Ctrl+Space: on %v, want the first item", f.Role)
	}
	checkOneFocus(t, r)
}

func TestAccessCommandPaletteHighlight(t *testing.T) {
	r, _ := newTestRoot(t, 600, 400, NewLabel("x"))
	p := NewCommandPalette([]Command{{Title: "Open"}, {Title: "Save"}, {Title: "Quit"}})
	r.ShowCommandPalette(p)
	r.Frame()
	if f := accFocused(r); f.Role != a11y.RoleTextField {
		t.Fatalf("opened: on %v, want the search field", f.Role)
	}
	press(r, window.KeyDown, 0)
	r.Frame()
	if f := accFocused(r); f.Role != a11y.RoleListItem || f.Name != "Save" {
		t.Fatalf("Down: on %v %q, want the row Save", f.Role, f.Name)
	}
	checkOneFocus(t, r)
	typeText(r, "qu")
	r.Frame()
	if f := accFocused(r); f.Role != a11y.RoleTextField {
		t.Fatalf("typing: on %v, want the search field", f.Role)
	}
	checkOneFocus(t, r)
}

// A list that opens while typing says what Enter would take.
func TestAccessCompletionAnnounced(t *testing.T) {
	ad := &announceFake{fakeAdapter: &fakeAdapter{active: true}}
	r := announceRoot(t, ad)
	c := NewCodeEditor()
	r.SetContent(c)
	r.Layout()
	c.Focus()
	c.OnComplete = func(int) []CompletionItem {
		return []CompletionItem{{Label: "Println", Detail: "func(a ...any)"}}
	}
	typeText(r, "Pri")
	c.Complete()
	r.Step(nil)
	if got := ad.take(); len(got) != 1 || !strings.Contains(got[0], "Println, func(a ...any)") {
		t.Errorf("announced %q", got)
	}
}

// An answer that comes while typing goes on, as a language server's
// incomplete list does, leaves the screen reader in the text.
func TestAccessCompletionUpdateKeepsFocusInText(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	items := []CompletionItem{{Label: "Println"}, {Label: "Printf"}}
	c.OnComplete = func(int) []CompletionItem { return items }
	typeText(r, "Pri")
	press(r, window.KeySpace, window.ModCtrl)
	r.Frame()
	typeText(r, "n")
	c.Complete()
	r.Frame()
	if f := accFocused(r); f.Role != a11y.RoleTextArea {
		t.Errorf("screen reader on %v %q", f.Role, f.Name)
	}
}
