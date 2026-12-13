package widget

import (
	"sync"
	"testing"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
)

func TestRootPost(t *testing.T) {
	r, _ := newTestRoot(t, 100, 100, NewLabel("x"))
	var mu sync.Mutex
	got := 0
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); r.Post(func() { mu.Lock(); got++; mu.Unlock() }) }()
	}
	wg.Wait()
	if got != 0 {
		t.Fatal("posted work ran before Frame")
	}
	r.Frame()
	if got != 10 {
		t.Fatalf("ran %d of 10", got)
	}
}

func TestTreeSelectNodeAndIcon(t *testing.T) {
	kids := map[string][]string{"a": {"a/1", "a/2"}}
	tr := NewTree([]string{"a", "b"}, func(n string) []string { return kids[n] }, func(n string) string { return n })
	tr.HasChildren = func(n string) bool { return len(kids[n]) > 0 }
	drawn := map[string]bool{}
	tr.Icon = func(n string) Icon {
		return func(p *Painter, r gfx.Rect, c gfx.Color) { drawn[n] = true }
	}
	r, _ := newTestRoot(t, 200, 200, tr)
	if tr.SelectNode("a/1") {
		t.Fatal("selected a hidden node")
	}
	tr.SetExpanded("a", true)
	if !tr.SelectNode("a/2") || tr.SelectedNodes()[0] != "a/2" {
		t.Fatalf("SelectNode: %v", tr.SelectedNodes())
	}
	r.Frame()
	r.Paint(r.host.(*testHost).Framebuffer())
	if !drawn["a"] || !drawn["a/2"] {
		t.Errorf("icons drawn: %v", drawn)
	}
}

func TestPrompt(t *testing.T) {
	btn := NewButton("Rename", nil)
	r, _ := newTestRoot(t, 500, 300, Column(btn))
	btn.Focus()
	var got string
	var ok bool
	r.Prompt("Rename note", "", "Old name", "Rename", func(s string, v bool) { got, ok = s, v })
	typeText(r, "New") // replaces the selected initial text
	press(r, window.KeyEnter, 0)
	if got != "New" || !ok {
		t.Fatalf("Prompt gave %q %v", got, ok)
	}
	if r.Focus() != Widget(btn) {
		t.Errorf("focus not restored after the dialog: %T", r.Focus())
	}
	r.Prompt("x", "msg", "keep", "", func(s string, v bool) { got, ok = s, v })
	press(r, window.KeyEscape, 0)
	if ok || got != "keep" {
		t.Fatalf("cancel gave %q %v", got, ok)
	}
}

func TestTreeRowLabelAndAccessName(t *testing.T) {
	tr := NewTree([]string{"a"}, func(string) []string { return nil }, func(n string) string { return "row " + n })
	tr.SetLabel("Files")
	r, _ := newTestRoot(t, 200, 200, tr)
	tree := r.AccessTree("t")
	if find(tree, a11y.RoleTree, "Files") == nil || find(tree, a11y.RoleTreeItem, "row a") == nil {
		t.Fatalf("names:\n%s", dump(tree))
	}
	tr.Label = func(n string) string { return "old " + n } // deprecated field still wins
	if tr.rowLabel("a") != "old a" {
		t.Error("deprecated Label ignored")
	}
}
