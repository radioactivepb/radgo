package lspedit

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// Edits from a server that names no versions are for the texts it had
// when it was asked, not for what was typed while it worked (#470).

const (
	otherURI = lsp.URI("file:///w/b.go")
	srcA     = "package a\n\nvar count = 1\n"
	srcB     = "package a\n\nvar y = count\n"
)

// attachOther binds a second editor with text to b's server.
func attachOther(t *testing.T, h *widgettest.Harness, c *lsp.Client, uri lsp.URI, text string) (*widget.CodeEditor, *Binding) {
	t.Helper()
	ed := widget.NewCodeEditor()
	ed.SetText(text)
	b, err := Attach(h.Root(), ed, c, uri, "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Detach)
	return ed, b
}

// countEdit renames "count" at line, column 8 of uri, and at line 2 of
// a.go when both is set.
func countEdit(uri lsp.URI, line int, both bool) map[string]any {
	ch := map[lsp.URI]any{uri: []any{map[string]any{"range": rng(line, 8, line, 13), "newText": "total"}}}
	if both {
		ch[testURI] = []any{map[string]any{"range": rng(2, 4, 2, 9), "newText": "total"}}
	}
	return map[string]any{"changes": ch}
}

// held makes a handler for method that says when it has a request and
// answers once released.
func held(t *testing.T, f *fake, method string, answer any) (started, release chan struct{}) {
	t.Helper()
	started, release = make(chan struct{}, 1), make(chan struct{})
	f.handle(method, func(json.RawMessage) (any, error) {
		started <- struct{}{}
		<-release
		return answer, nil
	})
	return started, release
}

func wait470(t *testing.T, what string, c chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for " + what)
	}
}

// askRename runs Rename on "count" in a.go and answers its prompt.
func askRename(t *testing.T, h *widgettest.Harness, ed *widget.CodeEditor, b *Binding) {
	t.Helper()
	ed.Focus()
	ed.Select(15, 15)
	b.Actions()[2].Run()
	until(t, h, "rename prompt", func() bool { return treeHas(h, "New name") })
	h.Type("total")
	h.Press(window.KeyEnter, 0)
}

// choose takes the first item of the Quick Fix menu once it shows title.
func choose(t *testing.T, h *widgettest.Harness, title string) {
	t.Helper()
	until(t, h, "menu", func() bool { return treeHas(h, title) })
	h.Press(window.KeyDown, 0)
	h.Press(window.KeyEnter, 0)
}

func typeAbove(ed *widget.CodeEditor) {
	ed.Buffer().Insert(0, []byte("// one\n"))
	ed.Buffer().Insert(0, []byte("// two, a longer line\n"))
}

const typedB = "// two, a longer line\n// one\npackage a\n\nvar y = total\n"

// Typing in another document while the server works: there is no telling
// whether the server read it, so nothing is changed.
func TestRenameOtherDocumentTypedIn(t *testing.T) {
	h, ed, b, f := setup(t, srcA)
	other, _ := attachOther(t, h, b.c, otherURI, srcB)
	f.handle("textDocument/prepareRename", func(json.RawMessage) (any, error) { return rng(2, 4, 2, 9), nil })
	started, release := held(t, f, "textDocument/rename", countEdit(otherURI, 2, true))
	askRename(t, h, ed, b)
	wait470(t, "rename", started)
	typeAbove(other)
	close(release)
	until(t, h, "toast", func() bool { return treeHas(h, "changed while the server worked") })
	if ed.Text() != srcA || other.Text() != "// two, a longer line\n// one\n"+srcB {
		t.Errorf("changed: %q %q", ed.Text(), other.Text())
	}
}

// What was typed before the request is the server's too, though it may
// not have been written yet.
func TestRenameOtherDocumentTypedBefore(t *testing.T) {
	h, ed, b, f := setup(t, srcA)
	other, _ := attachOther(t, h, b.c, otherURI, srcB)
	f.handle("textDocument/prepareRename", func(json.RawMessage) (any, error) { return rng(2, 4, 2, 9), nil })
	f.handle("textDocument/rename", func(json.RawMessage) (any, error) { return countEdit(otherURI, 4, true), nil })
	ed.Select(15, 15)
	b.Actions()[2].Run()
	until(t, h, "rename prompt", func() bool { return treeHas(h, "New name") })
	typeAbove(other)
	h.Type("total")
	h.Press(window.KeyEnter, 0)
	until(t, h, "rename", func() bool { return strings.Contains(ed.Text(), "total") })
	if other.Text() != typedB {
		t.Errorf("b.go %q, want %q", other.Text(), typedB)
	}
}

// The edits of a code action are for the texts at the request: typing
// while its menu is open moves them along.
func TestQuickFixOtherDocumentTypedIn(t *testing.T) {
	for _, while := range []bool{true, false} {
		h, _, b, f := setup(t, srcA)
		other, _ := attachOther(t, h, b.c, otherURI, srcB)
		started, release := held(t, f, "textDocument/codeAction", []any{map[string]any{"title": "Fix it", "edit": countEdit(otherURI, 2, false)}})
		b.Actions()[4].Run()
		wait470(t, "code actions", started)
		if while {
			typeAbove(other) // while the server works
		}
		close(release)
		until(t, h, "menu", func() bool { return treeHas(h, "Fix it") })
		if !while {
			typeAbove(other) // while the menu is open
		}
		choose(t, h, "Fix it")
		want := typedB
		if while {
			want = "// two, a longer line\n// one\n" + srcB
			until(t, h, "toast", func() bool { return treeHas(h, "changed while the server worked") })
		} else {
			until(t, h, "edit", func() bool { return strings.Contains(other.Text(), "total") })
		}
		if other.Text() != want {
			t.Errorf("typed while the server worked %v: b.go %q, want %q", while, other.Text(), want)
		}
	}
}

// A resolved edit is for the texts at the resolve request.
func TestResolveOtherDocumentTypedIn(t *testing.T) {
	for _, while := range []bool{true, false} {
		h, _, b, f := setup(t, srcA)
		other, _ := attachOther(t, h, b.c, otherURI, srcB)
		f.handle("textDocument/codeAction", func(json.RawMessage) (any, error) {
			return []any{map[string]any{"title": "Fix it", "data": 1}}, nil
		})
		// Line 3: the server has read "// one".
		started, release := held(t, f, "codeAction/resolve", map[string]any{"title": "Fix it", "edit": countEdit(otherURI, 3, false)})
		b.Actions()[4].Run()
		until(t, h, "menu", func() bool { return treeHas(h, "Fix it") })
		other.Buffer().Insert(0, []byte("// one\n")) // before the resolve request
		choose(t, h, "Fix it")
		wait470(t, "resolve", started)
		want := "// one\npackage a\n\nvar y = total\n"
		if while {
			other.Buffer().Insert(0, []byte("// two\n"))
			want = "// two\n// one\n" + srcB
		}
		close(release)
		if while {
			until(t, h, "toast", func() bool { return treeHas(h, "changed while the server worked") })
		} else {
			until(t, h, "edit", func() bool { return strings.Contains(other.Text(), "total") })
		}
		if other.Text() != want {
			t.Errorf("typed while the server worked %v: b.go %q, want %q", while, other.Text(), want)
		}
	}
}

// A server that takes whole texts may be sent a newer text of another
// document than the one there was at the request: queued changes fold
// into one. The edit is refused, not put where the older text had it.
func TestOtherDocumentFoldedBeforeRequest(t *testing.T) {
	ed := widget.NewCodeEditor()
	ed.SetText(srcA)
	h := widgettest.New(t, ed, nil)
	ed.Focus()
	h.Frame()
	g := &gatedConn{blocked: make(chan struct{}, 1)}
	caps := strings.Replace(testCaps, `"change": 2`, `"change": 1`, 1)
	c, f := newFakeConn(t, nil, caps, func(c net.Conn) net.Conn { g.Conn = c; return g })
	b, err := Attach(h.Root(), ed, c, testURI, "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Detach)
	other, _ := attachOther(t, h, c, otherURI, srcB)
	// The server has all three lines when it gets the request.
	f.handle("textDocument/codeAction", func(json.RawMessage) (any, error) {
		return []any{map[string]any{"title": "Fix it", "edit": countEdit(otherURI, 5, false)}}, nil
	})
	until(t, h, "didOpen", func() bool { return f.count("textDocument/didOpen") == 2 })
	g.shut()
	other.Buffer().Insert(0, []byte("// 1\n"))
	wait470(t, "a blocked write", g.blocked)
	other.Buffer().Insert(0, []byte("// 2\n"))
	b.Actions()[4].Run() // asked while b.go has two new lines
	other.Buffer().Insert(0, []byte("// 3\n"))
	g.open()
	choose(t, h, "Fix it")
	until(t, h, "toast", func() bool { return treeHas(h, "changed while the server worked") })
	if want := "// 3\n// 2\n// 1\n" + srcB; other.Text() != want {
		t.Errorf("b.go %q, want %q", other.Text(), want)
	}
}

// The server read nothing of a document opened after the request, so an
// edit that names it is refused as a whole.
func TestRenameDocumentOpenedMeanwhile(t *testing.T) {
	h, ed, b, f := setup(t, srcA)
	f.handle("textDocument/prepareRename", func(json.RawMessage) (any, error) { return rng(2, 4, 2, 9), nil })
	started, release := held(t, f, "textDocument/rename", countEdit(otherURI, 2, true))
	askRename(t, h, ed, b)
	wait470(t, "rename", started)
	other, _ := attachOther(t, h, b.c, otherURI, "// not saved\n"+srcB)
	close(release)
	until(t, h, "toast", func() bool { return treeHas(h, "opened after the server was asked") })
	if ed.Text() != srcA || other.Text() != "// not saved\n"+srcB {
		t.Errorf("changed: %q %q", ed.Text(), other.Text())
	}
}

// The edit for a document closed after the request is for its text in
// the editor, so it must not go into the file.
func TestRenameDocumentClosedMeanwhile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "b.go")
	if err := os.WriteFile(path, []byte(srcB), 0o600); err != nil {
		t.Fatal(err)
	}
	ed := widget.NewCodeEditor()
	ed.SetText(srcA)
	h := widgettest.New(t, ed, nil)
	ed.Focus()
	h.Frame()
	c, f := newFake(t, nil)
	b, err := Attach(h.Root(), ed, c, testURI, "go", &Options{EditFolders: []string{dir}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Detach)
	_, b2 := attachOther(t, h, c, lsp.FileURI(path), "// not saved\n"+srcB)
	f.handle("textDocument/prepareRename", func(json.RawMessage) (any, error) { return rng(2, 4, 2, 9), nil })
	started, release := held(t, f, "textDocument/rename", countEdit(lsp.FileURI(path), 3, true))
	askRename(t, h, ed, b)
	wait470(t, "rename", started)
	b2.Detach()
	close(release)
	until(t, h, "toast", func() bool { return treeHas(h, "closed after the server was asked") })
	if got, _ := os.ReadFile(path); string(got) != srcB || ed.Text() != srcA {
		t.Errorf("changed: %q %q", got, ed.Text())
	}
}

// commandSetup is a workspace with a.go and b.go, whose Quick Fix offers
// a command. While the command runs the server holds it until released.
func commandSetup(t *testing.T) (h *widgettest.Harness, ws *Workspace, ed, other *widget.CodeEditor, b *Binding, f *fake, started, release chan struct{}) {
	t.Helper()
	ed, other = widget.NewCodeEditor(), widget.NewCodeEditor()
	ed.SetText(srcA)
	other.SetText(srcB)
	h = widgettest.New(t, ed, nil)
	ed.Focus()
	h.Frame()
	ws = NewWorkspace(h.Root(), func(ctx context.Context, opt *lsp.Options) (*lsp.Client, error) {
		var c *lsp.Client
		c, f = newFake(t, opt)
		return c, nil
	}, nil)
	t.Cleanup(func() { ws.Close(context.Background()) })
	b, err := ws.Attach(ed, testURI, "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Attach(other, otherURI, "go", nil); err != nil {
		t.Fatal(err)
	}
	until(t, h, "ready", func() bool { return b.Document() != nil })
	f.handle("textDocument/codeAction", func(json.RawMessage) (any, error) {
		return []any{map[string]any{"title": "Run it", "command": map[string]any{"title": "Run it", "command": "fix"}}}, nil
	})
	started, release = held(t, f, "workspace/executeCommand", nil)
	return h, ws, ed, other, b, f, started, release
}

// serverEdit has the server send edit and returns its answer.
func serverEdit(t *testing.T, h *widgettest.Harness, f *fake, edit any) (applied bool, reason string) {
	t.Helper()
	var res struct {
		Applied       bool
		FailureReason string
	}
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		done <- f.conn.Call(ctx, "workspace/applyEdit", map[string]any{"edit": edit}, &res)
	}()
	until(t, h, "applyEdit", func() bool { return len(done) == 1 })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	return res.Applied, res.FailureReason
}

// count is the number of commands that run.
func (cs *commands) count() int {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return len(cs.running)
}

// An edit a command makes is for the texts there were when it was run.
func TestCommandEditTypedIn(t *testing.T) {
	for _, typed := range []bool{false, true} {
		h, ws, ed, other, b, f, started, release := commandSetup(t)
		other.Buffer().Insert(0, []byte("// one\n")) // before the command
		b.Actions()[4].Run()
		choose(t, h, "Run it")
		wait470(t, "the command", started)
		if typed {
			other.Buffer().Insert(0, []byte("// two\n"))
		}
		ok, why := serverEdit(t, h, f, countEdit(otherURI, 3, true))
		wantA, wantB := "package a\n\nvar total = 1\n", "// one\npackage a\n\nvar y = total\n"
		if typed {
			wantA, wantB = srcA, "// two\n// one\n"+srcB
		}
		if ok == typed || typed && !strings.Contains(why, "changed while") || ed.Text() != wantA || other.Text() != wantB {
			t.Errorf("typed %v: applied %v %q, texts %q %q", typed, ok, why, ed.Text(), other.Text())
		}
		close(release)
		until(t, h, "the command's end", func() bool { return ws.commands.count() == 0 })
		// With no command running an edit is for what the server has.
		if ok, why := serverEdit(t, h, f, map[string]any{"changes": map[lsp.URI]any{otherURI: []any{
			map[string]any{"range": rng(0, 0, 0, 0), "newText": "// last\n"}}}}); !ok {
			t.Error(why)
		}
	}
}

// A command may send one edit after another.
func TestCommandTwoEdits(t *testing.T) {
	h, _, _, other, b, f, started, release := commandSetup(t)
	defer close(release)
	b.Actions()[4].Run()
	choose(t, h, "Run it")
	wait470(t, "the command", started)
	for _, line := range []string{"// 1\n", "// 2\n"} {
		if ok, why := serverEdit(t, h, f, map[string]any{"changes": map[lsp.URI]any{otherURI: []any{
			map[string]any{"range": rng(0, 0, 0, 0), "newText": line}}}}); !ok {
			t.Fatal(why)
		}
	}
	if want := "// 2\n// 1\n" + srcB; other.Text() != want {
		t.Errorf("b.go %q, want %q", other.Text(), want)
	}
}

// With two commands running that were run with different texts of a
// document, there is no telling which an edit for it is for.
func TestTwoCommandsEdit(t *testing.T) {
	h, ws, ed, other, b, f, started, release := commandSetup(t)
	defer close(release)
	b.Actions()[4].Run()
	choose(t, h, "Run it")
	wait470(t, "the command", started)
	other.Buffer().Insert(0, []byte("// one\n"))
	b.runCommand(lsp.Command{Title: "Run it", Command: "fix"}) // the server is busy with the first
	if n := ws.commands.count(); n != 2 {
		t.Fatalf("%d commands run", n)
	}
	if ok, why := serverEdit(t, h, f, countEdit(otherURI, 2, true)); ok || !strings.Contains(why, "changed while") {
		t.Errorf("applied %v %q", ok, why)
	}
	if ed.Text() != srcA || other.Text() != "// one\n"+srcB {
		t.Errorf("changed: %q %q", ed.Text(), other.Text())
	}
	// a.go is the same for both.
	if ok, why := serverEdit(t, h, f, map[string]any{"changes": map[lsp.URI]any{testURI: []any{
		map[string]any{"range": rng(2, 4, 2, 9), "newText": "total"}}}}); !ok {
		t.Error(why)
	}
}

// A server may answer a command right after it sent the command's edit,
// without waiting for the edit's answer.
func TestCommandAnsweredBeforeEdit(t *testing.T) {
	for range 30 {
		h, ws, ed, other, b, f, _, _ := commandSetup(t)
		started, release := make(chan struct{}, 1), make(chan struct{})
		sent := make(chan *jsonrpc.Pending, 1)
		f.handle("workspace/executeCommand", func(json.RawMessage) (any, error) {
			started <- struct{}{}
			<-release
			var res any
			p, err := f.conn.Start(context.Background(), "workspace/applyEdit", map[string]any{"edit": countEdit(otherURI, 2, true)}, &res)
			sent <- p
			return nil, err
		})
		b.Actions()[4].Run()
		choose(t, h, "Run it")
		wait470(t, "the command", started)
		typeAbove(other)
		until(t, h, "didChange", func() bool {
			return ws.Client().Documents()[0].ServerVersion()+ws.Client().Documents()[1].ServerVersion() == 4
		})
		close(release)
		p := <-sent
		done := make(chan struct{})
		go func() { p.Wait(); close(done) }()
		until(t, h, "the edit", func() bool {
			select {
			case <-done:
				return true
			default:
				return false
			}
		})
		if ed.Text() != srcA || other.Text() != "// two, a longer line\n// one\n"+srcB {
			t.Fatalf("changed: %q %q", ed.Text(), other.Text())
		}
	}
}

// An edit that names the version of a document opened while the command
// runs is for that text: the document was not open before.
func TestCommandEditVersionedDocumentOpenedMeanwhile(t *testing.T) {
	h, ws, _, _, b, f, started, release := commandSetup(t)
	defer close(release)
	b.Actions()[4].Run()
	choose(t, h, "Run it")
	wait470(t, "the command", started)
	const uri = lsp.URI("file:///w/c.go")
	third := widget.NewCodeEditor()
	third.SetText(srcB)
	if _, err := ws.Attach(third, uri, "go", nil); err != nil {
		t.Fatal(err)
	}
	edit := func(v int) map[string]any {
		return map[string]any{"documentChanges": []any{map[string]any{
			"textDocument": map[string]any{"uri": uri, "version": v},
			"edits":        []any{map[string]any{"range": rng(2, 8, 2, 13), "newText": "total"}}}}}
	}
	// Version 0 is what gopls says of the file on the disk.
	if ok, _ := serverEdit(t, h, f, edit(0)); ok || third.Text() != srcB {
		t.Errorf("an edit for the file was applied: %q", third.Text())
	}
	if ok, why := serverEdit(t, h, f, edit(1)); !ok || !strings.Contains(third.Text(), "total") {
		t.Errorf("not applied: %q, text %q", why, third.Text())
	}
}

// pipes is a server process as a stream whose answers can be held.
type pipes struct {
	io.ReadCloser  // the server's output
	in             io.WriteCloser
	mu             sync.Mutex
	gate           chan struct{} // nil: open
	held, watching bool
	sent           chan struct{} // closed once a request for method is written
	method         string
}

func (p *pipes) Read(b []byte) (int, error) {
	n, err := p.ReadCloser.Read(b)
	p.mu.Lock()
	gate := p.gate
	p.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return n, err
}

func (p *pipes) Write(b []byte) (int, error) {
	n, err := p.in.Write(b)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gate != nil && !p.held && bytes.Contains(b, []byte(p.method)) {
		p.held = true
		close(p.sent)
	}
	return n, err
}

func (p *pipes) Close() error { p.in.Close(); return p.ReadCloser.Close() }

// hold holds back the server's output until the returned release.
func (p *pipes) hold(method string) (sent chan struct{}, release func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	gate := make(chan struct{})
	p.gate, p.held, p.method, p.sent = gate, false, method, make(chan struct{})
	return p.sent, sync.OnceFunc(func() {
		p.mu.Lock()
		p.gate = nil
		p.mu.Unlock()
		close(gate)
	})
}

// Against clangd, where it is installed: it gives no versions. Rename
// from a.c while h.h, which it also changes, is typed in.
func TestRenameClangdOtherDocumentTypedIn(t *testing.T) {
	if testing.Short() {
		t.Skip("starts clangd")
	}
	if _, err := exec.LookPath("clangd"); err != nil {
		t.Skip("clangd is not installed")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hdr := "#pragma once\n\nstatic int count = 1;\n"
	src := "#include \"h.h\"\n\nint get(void) { return count; }\n"
	for name, text := range map[string]string{"h.h": hdr, "a.c": src} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("clangd", "--log=error")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	p := &pipes{ReadCloser: out, in: in}

	ed := widget.NewCodeEditor()
	ed.SetText(src)
	h := widgettest.New(t, ed, nil)
	ed.Focus()
	h.Frame()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := lsp.NewClient(ctx, p, &lsp.Options{RootURI: lsp.FileURI(dir)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	b, err := Attach(h.Root(), ed, c, lsp.FileURI(filepath.Join(dir, "a.c")), "c", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Detach()
	other, b2 := attachOther(t, h, c, lsp.FileURI(filepath.Join(dir, "h.h")), hdr)
	// Until clangd has read both files and renames in both.
	at := strings.Index(src, "count")
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		h.Frame()
		we, err := b.Document().Rename(at, "zzz").Wait(ctx)
		if err == nil && we != nil && len(we.Changes) == 2 && b.diagVer > 0 && b2.diagVer > 0 {
			break
		}
		if time.Now().After(end) {
			t.Skipf("this clangd does not rename in both files: %+v %v", we, err)
		}
	}
	rename := func(typing func()) {
		ed.Select(at, at)
		b.Actions()[2].Run()
		until(t, h, "rename prompt", func() bool { return treeHas(h, "New name") })
		h.Type("total")
		sent, release := p.hold("textDocument/rename")
		defer release()
		h.Press(window.KeyEnter, 0)
		until(t, h, "the request", func() bool {
			select {
			case <-sent:
				return true
			default:
				return false
			}
		})
		time.Sleep(200 * time.Millisecond) // clangd answers
		typing()
	}
	rename(func() { other.Buffer().Insert(0, []byte("// a new first line\n")) })
	until(t, h, "toast", func() bool { return treeHas(h, "changed while the server worked") })
	if want := "// a new first line\n" + hdr; ed.Text() != src || other.Text() != want {
		t.Errorf("changed: a.c %q, h.h %q", ed.Text(), other.Text())
	}
}

// A code lens's command is a command like any other: an edit it makes is
// for the texts there were when the lens was clicked.
func TestLensCommandEditTypedIn(t *testing.T) {
	for _, typed := range []bool{false, true} {
		ed, other := widget.NewCodeEditor(), widget.NewCodeEditor()
		ed.SetText(srcA)
		other.SetText(srcB)
		h := widgettest.New(t, ed, nil)
		ed.Focus()
		h.Frame()
		fakes := make(chan *fake, 1)
		started, release := make(chan struct{}, 1), make(chan struct{})
		ws := NewWorkspace(h.Root(), func(ctx context.Context, opt *lsp.Options) (*lsp.Client, error) {
			c, f := newFakeConn(t, opt, viewCaps, nil)
			m := lensAt(0, 0)
			m["command"] = command("run", "run.it")
			f.answer(mLens, []any{m})
			f.handle(mExec, func(json.RawMessage) (any, error) {
				started <- struct{}{}
				<-release
				return nil, nil
			})
			fakes <- f
			return c, nil
		}, nil)
		t.Cleanup(func() { ws.Close(context.Background()) })
		if _, err := ws.Attach(ed, testURI, "go", &Options{CodeLenses: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := ws.Attach(other, otherURI, "go", nil); err != nil {
			t.Fatal(err)
		}
		until(t, h, "the lens", func() bool { return len(ed.CodeLenses()) == 1 })
		f := <-fakes
		other.Buffer().Insert(0, []byte("// one\n")) // before the click
		ed.CodeLenses()[0].OnClick()
		wait470(t, "the command", started)
		if typed {
			other.Buffer().Insert(0, []byte("// two\n"))
		}
		ok, why := serverEdit(t, h, f, countEdit(otherURI, 3, true))
		wantA, wantB := "package a\n\nvar total = 1\n", "// one\npackage a\n\nvar y = total\n"
		if typed {
			wantA, wantB = srcA, "// two\n// one\n"+srcB
		}
		if ok == typed || typed && !strings.Contains(why, "changed while") || ed.Text() != wantA || other.Text() != wantB {
			t.Errorf("typed %v: applied %v %q, texts %q %q", typed, ok, why, ed.Text(), other.Text())
		}
		close(release)
	}
}
