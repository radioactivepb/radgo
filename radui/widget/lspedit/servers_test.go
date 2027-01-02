package lspedit

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

func goFile(t *testing.T, text string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/a\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestServersSameCommand checks that the callbacks tell apart two servers
// that the same program runs.
func TestServersSameCommand(t *testing.T) {
	ed := widget.NewCodeEditor()
	h := widgettest.New(t, ed, nil)
	var asked []string
	s := NewServers(h.Root(), []lsp.ServerConfig{
		{Command: "node", Args: []string{"a.js"}, Languages: map[string]string{".a": "a"}},
		{Command: "node", Args: []string{"b.js"}, Languages: map[string]string{".b": "b"}},
	}, &ServersOptions{Allow: func(cfg *lsp.ServerConfig, _ string) bool {
		asked = append(asked, cfg.Args[0])
		return false
	}})
	defer s.Close(context.Background())
	for _, name := range []string{"x.b", "x.a"} {
		if _, err := s.Open(ed, filepath.Join(t.TempDir(), name), nil); !errors.Is(err, ErrNotAllowed) {
			t.Error(name, err)
		}
	}
	if want := []string{"b.js", "a.js"}; !slices.Equal(asked, want) {
		t.Errorf("asked about %v", asked)
	}
}

func TestServersNotInstalled(t *testing.T) {
	ed := widget.NewCodeEditor()
	h := widgettest.New(t, ed, nil)
	var statuses []Status
	allow := false
	s := NewServers(h.Root(), []lsp.ServerConfig{{
		Command:   "radgo-no-such-server",
		Languages: map[string]string{".go": "go"}, RootMarkers: []string{"go.mod"},
	}}, &ServersOptions{
		OnStatus: func(_ *lsp.ServerConfig, _ string, st Status, _ string) { statuses = append(statuses, st) },
		Allow:    func(*lsp.ServerConfig, string) bool { return allow },
	})
	defer s.Close(context.Background())
	path := goFile(t, "package main\n")
	if _, err := s.Open(ed, filepath.Join(filepath.Dir(path), "a.txt"), nil); !errors.Is(err, ErrNoServer) {
		t.Errorf("a.txt: %v", err)
	}
	if _, err := s.Open(ed, path, nil); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("not allowed: %v", err)
	}
	allow = true
	b, err := s.Open(ed, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := b.Workspace()
	until(t, h, "not installed", func() bool { st, _ := w.Status(); return st == StatusNotInstalled })
	h.Advance(10 * time.Second) // no restarts
	if want := []Status{StatusStarting, StatusNotInstalled}; !slices.Equal(statuses, want) {
		t.Errorf("statuses %v", statuses)
	}
	if _, detail := w.Status(); !strings.Contains(detail, "radgo-no-such-server") {
		t.Errorf("detail %q", detail)
	}
	// Opening again looks again, and replaces the editor's binding.
	b2, err := s.Open(ed, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b2 == b || !b.closed || b2.Workspace() != w || len(w.bindings) != 1 {
		t.Error("the earlier binding was not replaced")
	}
	until(t, h, "not installed again", func() bool { return len(statuses) == 4 })
}

func TestServersKeepOwnCompletion(t *testing.T) {
	ed := widget.NewCodeEditor()
	h := widgettest.New(t, ed, nil)
	ed.OnComplete = func(int) []widget.CompletionItem { return []widget.CompletionItem{{Label: "mine"}} }
	s := NewServers(h.Root(), []lsp.ServerConfig{{Command: "radgo-no-such-server", Languages: map[string]string{".go": "go"}}}, nil)
	defer s.Close(context.Background())
	if _, err := s.Open(ed, goFile(t, ""), nil); err != nil {
		t.Fatal(err)
	}
	if got := ed.OnComplete(0); len(got) != 1 {
		t.Errorf("completion with no server: %v", got)
	}
}

func TestServersCloseWhileStarting(t *testing.T) {
	ed := widget.NewCodeEditor()
	h := widgettest.New(t, ed, nil)
	returned := make(chan struct{})
	w := NewWorkspace(h.Root(), func(ctx context.Context, _ *lsp.Options) (*lsp.Client, error) {
		defer close(returned)
		<-ctx.Done()
		return nil, ctx.Err()
	}, nil)
	if err := w.Close(context.Background()); err != nil {
		t.Error(err)
	}
	select {
	case <-returned:
	default:
		t.Error("Close returned before the start did")
	}
}

func TestEditFolders(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", filepath.Join(home, "me"))
	t.Setenv("USERPROFILE", filepath.Join(home, "me"))
	project := filepath.Join(home, "me", "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	for root, ok := range map[string]bool{
		"": false, home: false, filepath.Join(home, "me"): false,
		filepath.VolumeName(home) + string(filepath.Separator): false, project: true,
	} {
		if got := editFolders(root) != nil; got != ok {
			t.Errorf("editFolders(%q) allowed = %v, want %v", root, got, ok)
		}
	}
}

// A rename that edits a file no editor holds tells the server about it
// (#294).
func TestApplyEditTellsOfClosedFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "b.go")
	if err := os.WriteFile(path, []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	u := lsp.FileURI(path)
	c, f := newFake(t, nil)
	got := make(chan string, 1)
	f.handle("workspace/didChangeWatchedFiles", func(p json.RawMessage) (any, error) {
		got <- string(p)
		return nil, nil
	})
	we := &lsp.WorkspaceEdit{Changes: map[lsp.URI][]lsp.TextEdit{u: {{NewText: "// c\n"}}}}
	if err := applyEdit(we, c, nil, 0, nil, nil, []string{dir}); err != nil {
		t.Fatal(err)
	}
	want := `{"changes":[{"type":2,"uri":"` + string(u) + `"}]}`
	select {
	case p := <-got:
		if p != want {
			t.Errorf("told %s, want %s", p, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server was not told")
	}
}

// The server hears of the closed files before the open documents change.
func TestApplyEditTellsBeforeDidChange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "b.go")
	if err := os.WriteFile(path, []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, f := newFake(t, nil)
	open := lsp.FileURI(filepath.Join(dir, "a.go"))
	d, err := c.Open(open, "go", buffer.New([]byte("package a\n")), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	add := []lsp.TextEdit{{NewText: "// c\n"}}
	we := &lsp.WorkspaceEdit{Changes: map[lsp.URI][]lsp.TextEdit{open: add, lsp.FileURI(path): add}}
	if err := applyEdit(we, c, nil, 0, nil, nil, []string{dir}); err != nil {
		t.Fatal(err)
	}
	var got string
	for end := time.Now().Add(5 * time.Second); !strings.Contains(got, "didChange "); time.Sleep(2 * time.Millisecond) {
		got = strings.Join(f.methods(), " ") + " "
		if time.Now().After(end) {
			t.Fatal("no didChange: ", got)
		}
	}
	if !strings.Contains(got, "workspace/didChangeWatchedFiles textDocument/didChange ") {
		t.Errorf("sent %s", got)
	}
}

// Against gopls, where it is installed: in a module and with no project.
func TestServersGopls(t *testing.T) {
	if testing.Short() {
		t.Skip("starts gopls")
	}
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls is not installed")
	}
	const src = "package main\n\nfunc main() {\n\tvar unused int\n}\n"
	for _, markers := range [][]string{{"go.mod"}, {"no-such-marker"}} {
		ed := widget.NewCodeEditor()
		ed.SetText(src)
		h := widgettest.New(t, ed, nil)
		s := NewServers(h.Root(), []lsp.ServerConfig{{Command: "gopls", Languages: map[string]string{".go": "go"}, RootMarkers: markers}}, nil)
		b, err := s.Open(ed, goFile(t, src), nil)
		if err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(60 * time.Second); len(b.diags) == 0; time.Sleep(20 * time.Millisecond) {
			h.Frame()
			if time.Now().After(end) {
				st, detail := b.Workspace().Status()
				t.Fatalf("markers %v: no diagnostics: %v %s", markers, st, detail)
			}
		}
		b.Workspace().Restart()
		until(t, h, "ready after Restart", func() bool { return b.Document() != nil })
		if err := s.Close(context.Background()); err != nil {
			t.Error(err)
		}
	}
}

// OnStatus may restart or close a workspace; one server at most is left
// running, and Close waits for every start.
func TestWorkspaceCallsFromOnStatus(t *testing.T) {
	for _, at := range []Status{StatusStarting, StatusCrashed, StatusRestarting} {
		for _, closing := range []bool{false, true} {
			h := widgettest.New(t, widget.NewLabel(""), nil)
			var running, starts atomic.Int32
			var last Status
			var w *Workspace
			done := false
			fail := at != StatusStarting
			ready := make(chan struct{})
			w = NewWorkspace(h.Root(), func(ctx context.Context, _ *lsp.Options) (*lsp.Client, error) {
				<-ready
				running.Add(1)
				defer running.Add(-1)
				if starts.Add(1) == 1 && fail {
					return nil, errors.New("boom")
				}
				<-ctx.Done()
				return nil, ctx.Err()
			}, &WorkspaceOptions{OnStatus: func(s Status, _ string) {
				last = s
				if s != at || done || w == nil {
					return
				}
				done = true
				if closing {
					w.Close(context.Background())
				} else {
					w.Restart()
				}
			}})
			close(ready)
			if at == StatusStarting {
				w.Restart() // the first OnStatus came before w was set
			}
			until(t, h, "the call from OnStatus", func() bool { return done })
			h.Advance(10 * time.Second)
			if closing {
				if last != StatusStopped {
					t.Errorf("%v, Close: last status %v", at, last)
				}
			} else {
				until(t, h, "one start under way", func() bool { return running.Load() == 1 })
			}
			if err := w.Close(context.Background()); err != nil {
				t.Error(err)
			}
			if n := running.Load(); n != 0 {
				t.Errorf("%v, closing %v: %d starts still run after Close", at, closing, n)
			}
		}
	}
}

func TestServersReopen(t *testing.T) {
	ed := widget.NewCodeEditor()
	h := widgettest.New(t, ed, nil)
	var picked []string
	ed.OnCompleted = func(c widget.CompletionItem) { picked = append(picked, c.Label) }
	cfg := []lsp.ServerConfig{{Command: "radgo-no-such-server", Languages: map[string]string{".go": "go"}, RootMarkers: []string{"go.mod"}}}
	s := NewServers(h.Root(), cfg, nil)
	defer s.Close(context.Background())
	a, other := goFile(t, ""), goFile(t, "")
	b, err := s.Open(ed, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ed.AutoComplete {
		t.Error("completion pops up with no server")
	}
	ed.OnCompleted(widget.CompletionItem{Label: "mine"})
	if len(picked) != 1 {
		t.Error("the program's OnCompleted was not called")
	}
	// A binding made with Workspace.Attach is replaced too.
	b.Detach()
	att, err := b.Workspace().Attach(ed, lsp.FileURI(a), "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := s.Open(ed, other, nil)
	if err != nil || !att.closed {
		t.Fatalf("attached binding kept: %v", err)
	}
	// A workspace the program closed is made anew.
	w := b2.Workspace()
	w.Close(context.Background())
	b3, err := s.Open(ed, other, nil)
	if err != nil || b3.Workspace() == w {
		t.Fatalf("after Workspace.Close: %v", err)
	}
}

func TestServersCloseFromOnStatus(t *testing.T) {
	ed := widget.NewCodeEditor()
	h := widgettest.New(t, ed, nil)
	var s *Servers
	s = NewServers(h.Root(), []lsp.ServerConfig{{Command: "radgo-no-such-server", Languages: map[string]string{".go": "go"}}},
		&ServersOptions{OnStatus: func(*lsp.ServerConfig, string, Status, string) { s.Close(context.Background()) }})
	if b, err := s.Open(ed, goFile(t, ""), nil); b != nil || !errors.Is(err, lsp.ErrClosed) {
		t.Errorf("Open = %v, %v", b, err)
	}
}

// An OnStatus that calls Open for the same project gets the same workspace.
func TestServersOpenFromOnStatus(t *testing.T) {
	ed, second := widget.NewCodeEditor(), widget.NewCodeEditor()
	h := widgettest.New(t, ed, nil)
	path := goFile(t, "")
	other := filepath.Join(filepath.Dir(path), "other.go")
	var s *Servers
	var inner *Binding
	called := false
	s = NewServers(h.Root(), []lsp.ServerConfig{{Command: "radgo-no-such-server", Languages: map[string]string{".go": "go"}, RootMarkers: []string{"go.mod"}}},
		&ServersOptions{OnStatus: func(*lsp.ServerConfig, string, Status, string) {
			if called {
				return
			}
			called = true
			b, err := s.Open(second, other, nil)
			if err != nil {
				t.Error(err)
			}
			inner = b
		}})
	defer s.Close(context.Background())
	b, err := s.Open(ed, path, nil)
	if err != nil || inner == nil {
		t.Fatal(err)
	}
	if b.Workspace() != inner.Workspace() || len(s.spaces) != 1 || len(b.Workspace().bindings) != 2 {
		t.Errorf("%d workspaces, same = %v", len(s.spaces), b.Workspace() == inner.Workspace())
	}
}
