package lspedit

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// Two servers, as for nested modules: an edit from one writes under no
// editor of the other, and both hear of a file their workspaces have
// (#299).
func TestApplyEditOtherWorkspace(t *testing.T) {
	dir := t.TempDir()
	inner, apart := filepath.Join(dir, "inner"), t.TempDir()
	if err := os.Mkdir(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	held, closed := filepath.Join(inner, "held.go"), filepath.Join(inner, "closed.go")
	for _, p := range []string{held, closed} {
		if err := os.WriteFile(p, []byte("package a\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	ed := widget.NewCodeEditor()
	ed.SetText("package a\n")
	h := widgettest.New(t, ed, nil)
	start := func(root string) (*Workspace, *lsp.Client, *fake) {
		var f *fake
		w := NewWorkspace(h.Root(), func(ctx context.Context, opt *lsp.Options) (*lsp.Client, error) {
			opt.RootURI = lsp.FileURI(root)
			c, ff := newFake(t, opt)
			f = ff
			return c, nil
		}, &WorkspaceOptions{EditFolders: []string{root}})
		until(t, h, "ready", func() bool { return w.Client() != nil })
		t.Cleanup(func() { w.Close(context.Background()) })
		return w, w.Client(), f
	}
	outerW, outerC, outer := start(dir)
	innerW, _, in := start(inner)
	_, _, other := start(apart)
	if _, err := innerW.Attach(ed, lsp.FileURI(held), "go", nil); err != nil {
		t.Fatal(err)
	}

	add := []lsp.TextEdit{{NewText: "// c\n"}}
	we := &lsp.WorkspaceEdit{Changes: map[lsp.URI][]lsp.TextEdit{lsp.FileURI(held): add, lsp.FileURI(closed): add}}
	err := applyEdit(we, outerC, nil, 0, nil, nil, []string{dir})
	if err == nil || !strings.Contains(err.Error(), "open in an editor of another language server") {
		t.Fatalf("applied under another server's editor: %v", err)
	}
	for _, p := range []string{held, closed} {
		if b, err := os.ReadFile(p); err != nil || string(b) != "package a\n" {
			t.Errorf("%s: %q %v", p, b, err)
		}
	}

	// The same file open in this server's editor too: the edit goes to
	// that editor, and no file is written.
	ed2 := widget.NewCodeEditor()
	ed2.SetText("package a\n")
	outerB, err := outerW.Attach(ed2, lsp.FileURI(held), "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	own := &lsp.WorkspaceEdit{Changes: map[lsp.URI][]lsp.TextEdit{lsp.FileURI(held): add}}
	if err := applyEdit(own, outerC, nil, 0, nil, outerW.bindings, []string{dir}); err != nil || ed2.Text() != "// c\npackage a\n" {
		t.Errorf("not applied to this server's editor: %v, %q", err, ed2.Text())
	}
	outerB.Detach()

	told := func(f *fake) chan string {
		c := make(chan string, 4)
		f.handle("workspace/didChangeWatchedFiles", func(p json.RawMessage) (any, error) {
			c <- string(p)
			return nil, nil
		})
		return c
	}
	gotOuter, gotInner, gotOther := told(outer), told(in), told(other)
	delete(we.Changes, lsp.FileURI(held))
	if err := applyEdit(we, outerC, nil, 0, nil, nil, []string{dir}); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]chan string{"outer": gotOuter, "inner": gotInner} {
		until(t, h, name+" told", func() bool { return len(c) == 1 })
		if p := <-c; !strings.Contains(p, "closed.go") {
			t.Errorf("%s told %s", name, p)
		}
	}
	time.Sleep(100 * time.Millisecond) // long enough for a wrong one to arrive
	if len(gotOther) != 0 {
		t.Errorf("a server of another folder was told %s", <-gotOther)
	}
}

// An editor counts once, with its latest file: a program that attaches it
// again, to another server or file, without a Detach holds no old file.
func TestSharedEditors(t *testing.T) {
	dir := t.TempDir()
	a, b := lsp.FileURI(filepath.Join(dir, "a.go")), lsp.FileURI(filepath.Join(dir, "b.go"))
	ed := widget.NewCodeEditor()
	h := widgettest.New(t, ed, nil)
	attach := func(u lsp.URI) *Binding {
		c, _ := newFake(t, nil)
		bd, err := Attach(h.Root(), ed, c, u, "go", nil)
		if err != nil {
			t.Fatal(err)
		}
		return bd
	}
	held := func(want ...lsp.URI) {
		t.Helper()
		got := heldFiles()
		for _, u := range []lsp.URI{a, b} {
			if got[fileKey(u)] != slices.Contains(want, u) {
				t.Errorf("%s held = %v", u, got[fileKey(u)])
			}
		}
	}
	first := attach(a)
	held(a)
	second := attach(b)
	held(b)
	first.Detach() // late: the newer binding stays
	held(b)
	second.Detach()
	held()
}

// The program's own client hears of changed files too, and is forgotten
// once it has ended.
func TestSharedServers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.go")
	if err := os.WriteFile(path, []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ed := widget.NewCodeEditor()
	h := widgettest.New(t, ed, nil)
	c, f := newFake(t, nil)
	got := make(chan string, 1)
	f.handle("workspace/didChangeWatchedFiles", func(p json.RawMessage) (any, error) {
		got <- string(p)
		return nil, nil
	})
	bd, err := Attach(h.Root(), ed, c, lsp.FileURI(filepath.Join(dir, "a.go")), "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer bd.Detach()
	other, _ := newFake(t, nil)
	tellServers(other, []lsp.URI{lsp.FileURI(path)})
	until(t, h, "the Attach client told", func() bool { return len(got) == 1 })

	known := func() bool {
		shared.Lock()
		defer shared.Unlock()
		_, ok := shared.servers[c]
		return ok
	}
	if !known() {
		t.Error("not known while it runs")
	}
	bd.Detach()
	c.Close()
	until(t, h, "forgotten", func() bool { return !known() })

	s := NewServers(h.Root(), []lsp.ServerConfig{{Command: "none"}}, nil)
	if w := s.newSpace(&s.table[0], dir); w.root != dir {
		t.Errorf("the workspace's root is %q", w.root)
	}
}
