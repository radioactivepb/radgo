package lspedit

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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

	// The same file open in this server's editor too: still refused.
	ed2 := widget.NewCodeEditor()
	ed2.SetText("package a\n")
	outerB, err := outerW.Attach(ed2, lsp.FileURI(held), "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	err = applyEdit(we, outerC, nil, 0, nil, outerW.bindings, []string{dir})
	if err == nil || !strings.Contains(err.Error(), "open in two editors") || ed2.Text() != "package a\n" {
		t.Errorf("applied beside another server's editor: %v, %q", err, ed2.Text())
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
