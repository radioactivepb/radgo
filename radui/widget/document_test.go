package widget

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/app/undo"
	"git.radon.win/radon/radgo/radlib/sys/recent"
	"git.radon.win/radon/radgo/radui/window"
)

// documentSystemRecent records what the controller would add to the
// desktop's recent list; no test touches the real one.
var documentSystemRecent struct {
	sync.Mutex
	paths []string
}

func init() {
	documentRecentAdd = func(_ context.Context, path string, _ *recent.Options) error {
		documentSystemRecent.Lock()
		documentSystemRecent.paths = append(documentSystemRecent.paths, path)
		documentSystemRecent.Unlock()
		return nil
	}
}

// documentHost is a test host with a title, a Close and file dialogs
// answered by the test.
type documentHost struct {
	*testHost
	title   string
	closed  bool
	dialogs []window.FileDialog
}

func (h *documentHost) SetTitle(s string) { h.title = s }
func (h *documentHost) Close()            { h.closed = true }
func (h *documentHost) ShowFileDialog(d window.FileDialog) int {
	h.dialogs = append(h.dialogs, d)
	return len(h.dialogs)
}

// documentAnswer answers the last file dialog with paths, or cancels
// it when paths is empty.
func documentAnswer(r *Root, h *documentHost, paths ...string) {
	e := window.FileDialogEvent{ID: len(h.dialogs), Paths: paths}
	if len(paths) == 0 {
		e.Err = window.ErrDialogCancelled
	}
	r.Handle(e)
	r.Layout()
}

// documentApp is a fake app document: text in memory, files on disk.
type documentApp struct {
	text   string
	loads  []string
	saves  []string
	news   int
	failOn string // Save fails for this path
}

func (a *documentApp) options() *DocumentOptions {
	return &DocumentOptions{
		Load: func(p string) error {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			a.text = string(b)
			a.loads = append(a.loads, p)
			return nil
		},
		Save: func(p string) error {
			if p == a.failOn {
				return errors.New("disk full")
			}
			a.saves = append(a.saves, p)
			return os.WriteFile(p, []byte(a.text), 0o600)
		},
		New:     func() { a.text = ""; a.news++ },
		AppName: "Notes",
	}
}

func documentSetup(t *testing.T, opt func(*DocumentOptions)) (*Root, *documentHost, *DocumentController, *documentApp) {
	t.Helper()
	h := &documentHost{testHost: newTestHost(600, 400)}
	r := NewRoot(h, testTheme(t, Light))
	r.SetContent(NewLabel("doc"))
	r.Layout()
	app := &documentApp{}
	o := app.options()
	if opt != nil {
		opt(o)
	}
	return r, h, NewDocumentController(r, o), app
}

// documentDialogButton clicks the button labelled label in the top
// dialog.
func documentDialogButton(t *testing.T, r *Root, label string) {
	t.Helper()
	ls := r.Layers()
	if len(ls) == 0 {
		t.Fatalf("no dialog for %q", label)
	}
	var hit *Button
	Walk(ls[len(ls)-1].Widget, func(w Widget) bool {
		if b, ok := w.(*Button); ok && b.Text() == label {
			hit = b
		}
		return true
	})
	if hit == nil {
		t.Fatalf("no %q button", label)
	}
	hit.Click()
	r.Layout()
}

func TestDocumentSaveAsTitleRecent(t *testing.T) {
	dir := t.TempDir()
	mru, err := recent.OpenMRU(filepath.Join(dir, "mru"), 5)
	if err != nil {
		t.Fatal(err)
	}
	r, h, doc, app := documentSetup(t, func(o *DocumentOptions) {
		o.Recent = mru
		o.Filters = []window.FileFilter{{Name: "Text", Patterns: []string{"*.txt"}}}
	})
	changes := 0
	doc.OnChange = func() { changes++ }
	if h.title != "Untitled — Notes" || doc.Path() != "" || doc.Modified() {
		t.Fatalf("start: title %q", h.title)
	}
	app.text = "hello"
	doc.SetModified(true)
	if h.title != "*Untitled — Notes" || changes != 1 {
		t.Errorf("modified title %q, changes %d", h.title, changes)
	}
	doc.Save(nil) // never saved: Save As
	if len(h.dialogs) != 1 || h.dialogs[0].Mode != window.SaveFile || h.dialogs[0].Name != "Untitled" || len(h.dialogs[0].Filters) != 1 {
		t.Fatalf("dialogs %+v", h.dialogs)
	}
	p := filepath.Join(dir, "a.txt")
	documentAnswer(r, h, p)
	if doc.Path() != p || doc.Modified() || h.title != "a.txt — Notes" || !reflect.DeepEqual(app.saves, []string{p}) {
		t.Fatalf("after save as: path %q title %q saves %v", doc.Path(), h.title, app.saves)
	}
	if got := mru.Items(); len(got) != 1 || got[0] != p {
		t.Errorf("MRU %v", got)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		documentSystemRecent.Lock()
		got := append([]string(nil), documentSystemRecent.paths...)
		documentSystemRecent.Unlock()
		if len(got) > 0 && got[len(got)-1] == p {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not added to the desktop's recent list: %v", got)
		}
		time.Sleep(time.Millisecond)
	}
	// Save again goes straight to the file.
	doc.SetModified(true)
	doc.Save(nil)
	if len(h.dialogs) != 1 || len(app.saves) != 2 || doc.Modified() {
		t.Error("second save asked for a file")
	}
	// A failed save is reported and leaves the state.
	app.failOn = p
	doc.SetModified(true)
	ok := true
	doc.Save(func(b bool) { ok = b })
	if ok || !doc.Modified() || len(r.Layers()) != 1 {
		t.Errorf("failed save: ok %v modified %v layers %d", ok, doc.Modified(), len(r.Layers()))
	}
	documentDialogButton(t, r, "OK")
	// Cancelling Save As reports false.
	doc.SaveAs(func(b bool) { ok = b })
	if h.dialogs[1].File != p || h.dialogs[1].Name != "a.txt" {
		t.Errorf("save as dialog %+v", h.dialogs[1])
	}
	ok = true
	documentAnswer(r, h)
	if ok || len(r.Layers()) != 0 {
		t.Error("cancelled save as")
	}
}

func TestDocumentConfirmClose(t *testing.T) {
	dir := t.TempDir()
	r, h, doc, app := documentSetup(t, func(o *DocumentOptions) { o.NoSystemRecent = true })
	r.OnClose = doc.MayClose
	// Not modified: closes at once.
	if !doc.MayClose() {
		t.Fatal("unmodified document refused to close")
	}
	app.text = "x"
	doc.SetModified(true)
	r.Close()
	if h.closed || len(r.Layers()) != 1 {
		t.Fatalf("modified: closed %v layers %d", h.closed, len(r.Layers()))
	}
	r.Close() // asking again while the question shows does not stack
	if len(r.Layers()) != 1 {
		t.Error("second question")
	}
	documentDialogButton(t, r, "Cancel")
	if h.closed || len(r.Layers()) != 0 {
		t.Fatal("Cancel closed")
	}
	r.Close()
	documentDialogButton(t, r, "Don't Save")
	if !h.closed || len(app.saves) != 0 {
		t.Fatal("Don't Save did not close, or saved")
	}
	// Save: asks for a file, saves, then closes.
	h.closed = false
	r.Close()
	documentDialogButton(t, r, "Save")
	if h.closed || len(h.dialogs) != 1 {
		t.Fatal("closed before the file was chosen")
	}
	p := filepath.Join(dir, "b.txt")
	documentAnswer(r, h, p)
	if !h.closed || !reflect.DeepEqual(app.saves, []string{p}) {
		t.Errorf("Save then close: closed %v saves %v", h.closed, app.saves)
	}
	// A second request while the question shows replaces the first:
	// Open, then closing the window, then Don't Save closes without
	// asking for a file to open.
	h.closed = false
	doc.SetModified(true)
	n := len(h.dialogs)
	doc.Open()
	r.Close()
	if len(r.Layers()) != 1 {
		t.Fatalf("layers %d", len(r.Layers()))
	}
	documentDialogButton(t, r, "Don't Save")
	if !h.closed || len(h.dialogs) != n {
		t.Errorf("latest request: closed %v dialogs %d (was %d)", h.closed, len(h.dialogs), n)
	}
	// Escape cancels the question.
	h.closed = false
	doc.SetModified(true)
	r.Close()
	press(r, window.KeyEscape, 0)
	if h.closed || len(r.Layers()) != 0 {
		t.Error("Escape")
	}
}

func TestDocumentOpenNewUndo(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "c.txt")
	if err := os.WriteFile(p, []byte("from disk"), 0o600); err != nil {
		t.Fatal(err)
	}
	mru, err := recent.OpenMRU(filepath.Join(dir, "mru"), 5)
	if err != nil {
		t.Fatal(err)
	}
	r, h, doc, app := documentSetup(t, func(o *DocumentOptions) { o.NoSystemRecent = true; o.Recent = mru })
	st := undo.New(nil)
	doc.SetUndoStack(st)
	var n int
	if err := st.Do(undo.Func("type", func() error { n++; return nil }, func() error { n--; return nil })); err != nil {
		t.Fatal(err)
	}
	if !doc.Modified() {
		t.Fatal("undo stack edit did not mark modified")
	}
	if err := st.Undo(); err != nil {
		t.Fatal(err)
	}
	if doc.Modified() {
		t.Fatal("undo back to the clean mark still modified")
	}
	st.Do(undo.Func("type", func() error { return nil }, func() error { return nil }))
	type state struct {
		path     string
		modified bool
	}
	var states []state
	doc.OnChange = func() { states = append(states, state{doc.Path(), doc.Modified()}) }
	doc.Open()
	documentDialogButton(t, r, "Don't Save")
	if len(h.dialogs) != 1 || h.dialogs[0].Mode != window.OpenFile {
		t.Fatalf("dialogs %+v", h.dialogs)
	}
	documentAnswer(r, h, p)
	if doc.Path() != p || doc.Modified() || app.text != "from disk" || st.CanUndo() || !st.IsClean() {
		t.Fatalf("open: path %q modified %v text %q", doc.Path(), doc.Modified(), app.text)
	}
	if h.title != "c.txt — Notes" {
		t.Errorf("title %q", h.title)
	}
	if want := []state{{p, false}}; !reflect.DeepEqual(states, want) {
		t.Errorf("OnChange during open saw %v, want %v", states, want)
	}
	doc.OnChange = nil
	// A file that is gone: reported, taken off the MRU, state kept.
	gone := filepath.Join(dir, "gone.txt")
	mru.Add(gone)
	doc.OpenPath(gone)
	if doc.Path() != p || len(r.Layers()) != 1 {
		t.Fatalf("missing file: path %q layers %d", doc.Path(), len(r.Layers()))
	}
	documentDialogButton(t, r, "OK")
	for _, it := range mru.Items() {
		if it == gone {
			t.Error("missing file left in the MRU")
		}
	}
	// HandleArgs: flags skipped, relative paths against dir.
	if doc.HandleArgs([]string{"--flag", "https://example.com/x"}, dir) {
		t.Error("no file, but HandleArgs opened one")
	}
	if !doc.HandleArgs([]string{"-v", "c.txt"}, dir) || len(app.loads) != 2 || app.loads[1] != p {
		t.Errorf("HandleArgs loads %v", app.loads)
	}
	// New.
	doc.New()
	if doc.Path() != "" || app.news != 1 || doc.Modified() || h.title != "Untitled — Notes" {
		t.Errorf("new: %q %d", doc.Path(), app.news)
	}
	doc.SetUndoStack(nil)
	st.Do(undo.Func("type", func() error { return nil }, func() error { return nil }))
	if doc.Modified() {
		t.Error("untied stack still marks modified")
	}
}

// A save while the undo stack runs a command cannot be marked there, so
// the document stays modified instead of looking saved.
func TestDocumentSaveInUndoCommand(t *testing.T) {
	_, _, doc, _ := documentSetup(t, func(o *DocumentOptions) { o.NoSystemRecent = true })
	st := undo.New(nil)
	doc.SetUndoStack(st)
	nop := func() error { return nil }
	st.Do(undo.Func("type", nop, nop))
	p := filepath.Join(t.TempDir(), "a.txt")
	fail := errors.New("fail") // so that the stack reports no change after it
	st.Do(undo.Func("save", func() error { doc.saved(p, false); return fail }, nil))
	if doc.Path() != p || !doc.Modified() || st.IsClean() {
		t.Fatalf("path %q modified %v clean %v", doc.Path(), doc.Modified(), st.IsClean())
	}
	// In a group it can be marked.
	st.BeginGroup("G")
	st.Do(undo.Func("type", nop, nop))
	doc.saved(p, false)
	st.EndGroup()
	if doc.Modified() {
		t.Fatal("modified after a save in a group")
	}
	st.Undo()
	if !doc.Modified() {
		t.Fatal("not modified after undoing past the save")
	}
}

// Saved from inside a command, then undone: the file holds what the
// command wrote, not the document, so closing has to ask.
func TestDocumentSaveInCommandThenUndo(t *testing.T) {
	r, _, doc, app := documentSetup(t, func(o *DocumentOptions) { o.NoSystemRecent = true })
	st := undo.New(nil)
	p := filepath.Join(t.TempDir(), "a.txt")
	app.text = "old"
	doc.saved(p, false)
	doc.SetUndoStack(st)
	if doc.Modified() {
		t.Fatal("modified at the start")
	}
	if err := st.Do(undo.Func("type", func() error {
		app.text = "new"
		doc.Save(nil)
		return nil
	}, func() error { app.text = "old"; return nil })); err != nil {
		t.Fatal(err)
	}
	if err := st.Undo(); err != nil {
		t.Fatal(err)
	}
	if len(app.saves) != 1 || app.text != "old" {
		t.Fatalf("saves %v, text %q", app.saves, app.text)
	}
	if !doc.Modified() || doc.MayClose() {
		t.Fatal("the document counts as saved, but the file holds other content")
	}
	documentDialogButton(t, r, "Save")
	if doc.Modified() || !doc.MayClose() || !st.IsClean() {
		t.Fatal("still modified after a save")
	}
}

// New and opening a file from a running command panic before they touch
// the document.
func TestDocumentReplaceInUndoCommand(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(p, []byte("from disk"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, replace := range map[string]func(*DocumentController){
		"New":      (*DocumentController).New,
		"OpenPath": func(c *DocumentController) { c.OpenPath(p) },
	} {
		t.Run(name, func(t *testing.T) {
			_, _, doc, app := documentSetup(t, func(o *DocumentOptions) { o.NoSystemRecent = true })
			st := undo.New(nil)
			doc.SetUndoStack(st)
			app.text = "mine"
			func() {
				defer func() {
					if recover() == nil {
						t.Error("no panic")
					}
				}()
				st.Do(undo.Func("x", func() error { replace(doc); return nil }, nil))
			}()
			if app.text != "mine" || app.news != 0 || len(app.loads) != 0 || doc.Path() != "" {
				t.Errorf("document touched: %q, %d News, loads %v, path %q", app.text, app.news, app.loads, doc.Path())
			}
			doc.SetModified(false)
			replace(doc) // and works afterwards
			if app.news+len(app.loads) != 1 || doc.Modified() {
				t.Errorf("after the panic: %d News, loads %v, modified %v", app.news, app.loads, doc.Modified())
			}
		})
	}
}

func TestDocumentActionsStringsTitle(t *testing.T) {
	r, h, doc, _ := documentSetup(t, func(o *DocumentOptions) {
		o.NoSystemRecent = true
		o.Title = func(name string, mod bool) string {
			if mod {
				return name + " (edited)"
			}
			return name
		}
	})
	acts := doc.Actions()
	var ids []string
	for _, a := range acts {
		ids = append(ids, a.ID())
	}
	if want := []string{"file.new", "file.open", "file.save", "file.saveas"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("actions %v", ids)
	}
	if doc.Actions()[0] != acts[0] {
		t.Error("Actions made new actions")
	}
	r.AddActions(acts...)
	press(r, window.KeyS, window.ModPrimary)
	if len(h.dialogs) != 1 || h.dialogs[0].Mode != window.SaveFile {
		t.Errorf("Primary+S: dialogs %+v", h.dialogs)
	}
	documentAnswer(r, h)
	r.SetStrings(Strings{Untitled: "Sans titre"})
	if h.title != "Sans titre" { // refreshed by SetStrings alone
		t.Errorf("title after SetStrings %q", h.title)
	}
	doc.SetModified(true)
	if h.title != "Sans titre (edited)" {
		t.Errorf("title %q", h.title)
	}
	if doc.Name() != "Sans titre" {
		t.Error("Name")
	}
	// NoTitle leaves the title alone.
	r2, h2, doc2, _ := documentSetup(t, func(o *DocumentOptions) { o.NoTitle = true; o.NoSystemRecent = true; o.New = nil })
	doc2.SetModified(true)
	if h2.title != "" || len(doc2.Actions()) != 3 {
		t.Errorf("NoTitle title %q, actions %d", h2.title, len(doc2.Actions()))
	}
	_ = r2
	defer func() {
		if recover() == nil {
			t.Error("no panic without Load")
		}
	}()
	NewDocumentController(r, &DocumentOptions{Save: func(string) error { return nil }})
}

// documentLayerHas reports whether the top layer shows a label reading
// text.
func documentLayerHas(r *Root, text string) bool {
	ls := r.Layers()
	if len(ls) == 0 {
		return false
	}
	found := false
	Walk(ls[len(ls)-1].Widget, func(w Widget) bool {
		if l, ok := w.(*Label); ok && l.Text() == text {
			found = true
		}
		return true
	})
	return found
}

func TestDocumentDialogErrorTitles(t *testing.T) {
	r, h, doc, _ := documentSetup(t, func(o *DocumentOptions) { o.NoSystemRecent = true })
	saved := 0
	doc.SaveAs(func(ok bool) {
		if !ok {
			saved--
		}
	})
	r.Handle(window.FileDialogEvent{ID: len(h.dialogs), Err: errors.New("no portal")})
	r.Layout()
	if saved != -1 || !documentLayerHas(r, "Could not save the file") {
		t.Errorf("Save As dialog failure: done %d, alert titled for saving %v", saved, documentLayerHas(r, "Could not save the file"))
	}
	documentDialogButton(t, r, "OK")
	doc.Open()
	r.Handle(window.FileDialogEvent{ID: len(h.dialogs), Err: errors.New("no portal")})
	r.Layout()
	if !documentLayerHas(r, "Could not open the file") {
		t.Error("Open dialog failure: alert not titled for opening")
	}
}

func TestDocumentSystemRecentQueue(t *testing.T) {
	dir := t.TempDir()
	_, _, doc, _ := documentSetup(t, nil)
	// Files of earlier tests may still be on their way to the list.
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		documentRecent.mu.Lock()
		running := documentRecent.running
		documentRecent.mu.Unlock()
		if !running {
			break
		} else if time.Now().After(end) {
			t.Fatal("the queue does not end")
		}
	}
	documentSystemRecent.Lock()
	documentSystemRecent.paths = nil
	documentSystemRecent.Unlock()
	var want []string
	for i := 0; i < 20; i++ {
		p := filepath.Join(dir, fmt.Sprintf("f%d.txt", i))
		want = append(want, p)
		doc.save(p, nil)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		documentSystemRecent.Lock()
		got := append([]string(nil), documentSystemRecent.paths...)
		documentSystemRecent.Unlock()
		documentRecent.mu.Lock()
		running := documentRecent.running
		documentRecent.mu.Unlock()
		if len(got) == len(want) && !running {
			if !reflect.DeepEqual(got, want) {
				t.Errorf("recent order %v", got)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("recent got %d of %d, running %v", len(got), len(want), running)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestDocumentCloseRemovesStringsHook(t *testing.T) {
	r, h, doc, _ := documentSetup(t, func(o *DocumentOptions) { o.NoSystemRecent = true })
	base := len(r.stringsHooks)
	if base == 0 {
		t.Fatal("the controller registered no strings hook")
	}
	other := NewDocumentController(r, &DocumentOptions{Load: func(string) error { return nil }, Save: func(string) error { return nil }})
	if len(r.stringsHooks) != base+1 {
		t.Fatalf("hooks %d, want %d", len(r.stringsHooks), base+1)
	}
	other.Close()
	other.Close() // again is fine
	if len(r.stringsHooks) != base {
		t.Fatalf("hooks after Close %d, want %d", len(r.stringsHooks), base)
	}
	// Many short-lived controllers do not pile up.
	for range 50 {
		NewDocumentController(r, &DocumentOptions{Load: func(string) error { return nil }, Save: func(string) error { return nil }}).Close()
	}
	if len(r.stringsHooks) != base {
		t.Fatalf("hooks after many Close %d, want %d", len(r.stringsHooks), base)
	}
	// The remaining controller still follows SetStrings.
	r.SetStrings(Strings{Untitled: "Sans titre"})
	if h.title != "Sans titre — Notes" {
		t.Errorf("title %q", h.title)
	}
	_ = doc
}

// A close request while the Save As of the "Save changes?" question is
// open asks nothing more: the close sequence is single-flight and the
// latest request runs once the save ends (#314).
func TestDocumentSecondCloseDuringSaveAs(t *testing.T) {
	dir := t.TempDir()
	r, h, doc, app := documentSetup(t, func(o *DocumentOptions) { o.NoSystemRecent = true })
	r.OnClose = doc.MayClose
	app.text = "x"
	doc.SetModified(true)
	r.Close()
	documentDialogButton(t, r, "Save")
	if len(h.dialogs) != 1 || len(r.Layers()) != 0 {
		t.Fatalf("setup: file dialogs %d layers %d", len(h.dialogs), len(r.Layers()))
	}
	r.Close() // again, while the file dialog is open
	if len(r.Layers()) != 0 {
		t.Fatal("a second Save changes? while the Save As is open")
	}
	if h.closed {
		t.Fatal("closed before the save")
	}
	p := filepath.Join(dir, "a.txt")
	documentAnswer(r, h, p)
	if !h.closed || len(app.saves) != 1 || app.saves[0] != p || doc.Modified() || len(r.Layers()) != 0 {
		t.Errorf("closed %v saves %v modified %v layers %d", h.closed, app.saves, doc.Modified(), len(r.Layers()))
	}
}

// The latest request replaces an OpenPath waiting on the question's
// Save As, and no question is left over for a saved document (#314).
func TestDocumentCloseReplacesOpenDuringSaveAs(t *testing.T) {
	dir := t.TempDir()
	r, h, doc, app := documentSetup(t, func(o *DocumentOptions) { o.NoSystemRecent = true })
	r.OnClose = doc.MayClose
	app.text = "x"
	doc.SetModified(true)
	doc.OpenPath(filepath.Join(dir, "other.txt"))
	documentDialogButton(t, r, "Save") // file dialog open; then = load(other)
	r.Close()                          // replaces then
	if len(r.Layers()) != 0 {
		t.Fatal("a second Save changes? while the Save As is open")
	}
	documentAnswer(r, h, filepath.Join(dir, "a.txt"))
	if doc.Modified() || !h.closed || len(app.loads) != 0 || len(r.Layers()) != 0 {
		t.Errorf("modified %v closed %v loads %v layers %d", doc.Modified(), h.closed, app.loads, len(r.Layers()))
	}
}

// A cancelled Save As ends the close sequence without running it; the
// next close asks again. A close while the user's own Save As is open
// waits for it instead of asking (#314).
func TestDocumentCloseDuringSaveAsCancelled(t *testing.T) {
	dir := t.TempDir()
	r, h, doc, app := documentSetup(t, func(o *DocumentOptions) { o.NoSystemRecent = true })
	r.OnClose = doc.MayClose
	app.text = "x"
	doc.SetModified(true)
	r.Close()
	documentDialogButton(t, r, "Save")
	r.Close()
	documentAnswer(r, h) // cancelled
	if h.closed || len(r.Layers()) != 0 || !doc.Modified() {
		t.Fatalf("after cancel: closed %v layers %d modified %v", h.closed, len(r.Layers()), doc.Modified())
	}
	r.Close()
	if !documentLayerHas(r, "Save changes?") {
		t.Fatal("the next close did not ask")
	}
	documentDialogButton(t, r, "Cancel")
	// The user's own Save As, then a close: no question, closes once saved.
	saved := 0
	doc.SaveAs(func(ok bool) {
		if ok {
			saved++
		}
	})
	r.Close()
	if len(r.Layers()) != 0 {
		t.Fatal("Save changes? while the user's Save As is open")
	}
	documentAnswer(r, h, filepath.Join(dir, "b.txt"))
	if saved != 1 || !h.closed || doc.Modified() || len(app.saves) != 1 {
		t.Errorf("saved %d closed %v modified %v saves %v", saved, h.closed, doc.Modified(), app.saves)
	}
}

// A "Save changes?" removed without an answer (Root.Pop, as an app that
// clears its layers does) does not leave the close sequence stuck: the
// next close asks again (#314).
func TestDocumentCloseAfterQuestionPopped(t *testing.T) {
	r, h, doc, app := documentSetup(t, func(o *DocumentOptions) { o.NoSystemRecent = true })
	r.OnClose = doc.MayClose
	app.text = "x"
	doc.SetModified(true)
	r.Close()
	ls := r.Layers()
	if len(ls) != 1 {
		t.Fatalf("setup: layers %d", len(ls))
	}
	r.Pop(ls[0])
	r.Close()
	if len(r.Layers()) != 1 {
		t.Fatalf("the second close asked nothing (layers %d)", len(r.Layers()))
	}
	documentDialogButton(t, r, "Don't Save")
	if !h.closed {
		t.Error("not closed after Don't Save")
	}
}
