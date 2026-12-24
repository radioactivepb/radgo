package main

import (
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/dock"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

// The window shows each panel and the editor, Ctrl+S says "Saved", and
// a moved layout is saved and comes back.
func TestDockExample(t *testing.T) {
	h := widgettest.New(t, widget.NewSpacer(), &widgettest.Options{Width: 1100, Height: 760})
	a := build(h.Root(), nil, false, false)
	h.Root().SetContent(a.ui)
	h.Frame()
	for _, name := range []string{"Files", "Terminal"} {
		h.Find(a11y.RoleGroup, name)
	}
	h.Find(a11y.RoleTextArea, "Editor")

	h.Press(window.KeyS, window.ModPrimary)
	h.Frame()
	if !strings.HasPrefix(a.status.Text(), "Saved") {
		t.Fatalf("status after Ctrl+S: %q", a.status.Text())
	}

	if !a.dock.Move("terminal", "", dock.Start) {
		t.Fatal("Move")
	}
	path := filepath.Join(t.TempDir(), "x", "layout.toml")
	want := a.dock.Layout()
	if err := store(path, want); err != nil {
		t.Fatal(err)
	}
	got := load(path)
	if got == nil {
		t.Fatal("load: nothing")
	}
	b := build(h.Root(), got, false, false)
	if !layoutsEqual(b.dock.Layout(), want) {
		t.Fatalf("layout did not come back:\n got %+v\nwant %+v", b.dock.Layout(), want)
	}
	if load(filepath.Join(t.TempDir(), "none.toml")) != nil {
		t.Fatal("load of a missing file")
	}
}

// layoutsEqual compares where the panels are.
func layoutsEqual(a, b dock.Layout) bool {
	var walk func(n dock.Node) string
	walk = func(n dock.Node) string {
		s := strings.Join(n.Panels, ",")
		if n.Center {
			s += "C"
		}
		for _, k := range n.Children {
			s += "(" + walk(k) + ")"
		}
		return s
	}
	return walk(a.Root) == walk(b.Root) && len(a.Floating) == len(b.Floating)
}

// With -documents a file opens as a document, asks before it closes with
// changes, and is open again from a saved layout.
func TestDockExampleDocuments(t *testing.T) {
	h := widgettest.New(t, widget.NewSpacer(), &widgettest.Options{Width: 1100, Height: 760})
	a := build(h.Root(), nil, false, true)
	h.Root().SetContent(a.ui)
	a.openFile("main.go")
	a.openFile("dock.go")
	a.openFile("main.go")
	h.Frame()
	id := docPrefix + "main.go"
	if a.dock.ActiveDocument() != id {
		t.Fatalf("active %q", a.dock.ActiveDocument())
	}
	a.dock.Panel(id).Content.(*widget.CodeEditor).OnChange()
	if !a.dock.Panel(id).Modified || a.dock.Panel(id).OnClose() {
		t.Fatal("a modified document closes without asking")
	}
	h.Frame()
	h.Find(a11y.RoleButton, "Close").Click()
	h.Frame()
	if a.dock.Panel(id) != nil {
		t.Fatal("the document stayed after Close")
	}
	a.openFile("main.go")
	a.dock.Panel(id).Content.(*widget.CodeEditor).OnChange()
	if got := a.saveDocument(); got != "Saved main.go" || a.dock.Panel(id).Modified {
		t.Fatalf("save: %q", got)
	}

	b := build(h.Root(), ptr(a.dock.Layout()), false, true)
	if !layoutsEqual(b.dock.Layout(), a.dock.Layout()) || !b.dock.Shown(docPrefix+"dock.go") {
		t.Fatalf("layout did not come back: %+v", b.dock.Layout())
	}
}

func ptr[T any](v T) *T { return &v }
