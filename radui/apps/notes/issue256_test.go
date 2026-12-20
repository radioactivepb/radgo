package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/widget"
)

// toastButtons returns the buttons labelled label on the window's
// layers (toasts sit on one).
func toastButtons(a *App, label string) []*widget.Button {
	var out []*widget.Button
	var walk func(w widget.Widget)
	walk = func(w widget.Widget) {
		if b, ok := w.(*widget.Button); ok && b.Text() == label {
			out = append(out, b)
		}
		for _, k := range w.WidgetBase().Children() {
			walk(k)
		}
	}
	for _, l := range a.root.Layers() {
		walk(l.Widget)
	}
	return out
}

func clickToast(t *testing.T, a *App, label string) {
	t.Helper()
	bs := toastButtons(a, label)
	if len(bs) != 1 {
		t.Fatalf("%d %q buttons, want 1", len(bs), label)
	}
	bs[0].Click()
}

func fileIs(t *testing.T, dir, name, want string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != want {
		t.Fatalf("%s holds %q, want %q", name, b, want)
	}
}

// autosave lets the autosave timer (100 ms in tests) run.
func autosave(a *App) {
	time.Sleep(150 * time.Millisecond)
	a.root.Frame()
}

// conflictApp returns an app with A.md open, edited here ("ours # A\n")
// and changed outside ("theirs\n"), with the conflict toast up.
func conflictApp(t *testing.T, more map[string]string) (*App, string) {
	t.Helper()
	files := map[string]string{"A.md": "# A\n", "B.md": "# B precious\n"}
	for k, v := range more {
		files[k] = v
	}
	a, dir := newTestApp(t, files)
	a.open("A.md")
	a.editor.Replace(0, 0, "ours ")
	writeFiles(t, dir, map[string]string{"A.md": "theirs\n"})
	a.externalChange()
	if a.conflict == nil || a.conflict.path != "A.md" || len(toastButtons(a, "Load theirs")) != 1 {
		t.Fatalf("no conflict asked for A.md: %+v", a.conflict)
	}
	return a, dir
}

// The conflict toast of note A must not act on note B: leaving A takes
// the toast down, and its answers do nothing afterwards (#256).
func TestIssue256LoadTheirsAfterSwitch(t *testing.T) {
	a, dir := conflictApp(t, nil)
	stale := a.conflict
	a.open("B.md")
	if a.cur != "B.md" || a.conflict != nil {
		t.Fatalf("cur %q, conflict %+v", a.cur, a.conflict)
	}
	if n := len(toastButtons(a, "Load theirs")) + len(toastButtons(a, "Keep mine")); n != 0 {
		t.Fatalf("%d conflict buttons still up after leaving the note", n)
	}
	// The answers of the old toast, however they are reached.
	a.loadTheirs(stale)
	a.keepMine(stale)
	if got := a.editor.Text(); got != "# B precious\n" {
		t.Fatalf("B's editor shows %q", got)
	}
	a.editor.Replace(len(a.editor.Text()), len(a.editor.Text()), "x")
	autosave(a)
	fileIs(t, dir, "B.md", "# B precious\nx")
	// Leaving A without an answer kept both of its texts.
	fileIs(t, dir, "A.md", "theirs\n")
	fileIs(t, dir, "A (my edits).md", "ours # A\n")
	if !a.index.Has("A (my edits).md") {
		t.Fatal("the note with the text kept is not in the tree")
	}
}

// While the conflict is up nothing is written over the outside text,
// and "Load theirs" shows what the file holds (#257).
func TestIssue257AutosaveHeld(t *testing.T) {
	a, dir := conflictApp(t, nil)
	autosave(a) // the timer of the keystroke was already running
	fileIs(t, dir, "A.md", "theirs\n")
	a.editor.Replace(0, 0, "more ")
	autosave(a)
	a.flush() // Ctrl+S
	fileIs(t, dir, "A.md", "theirs\n")
	if got := a.editor.Text(); got != "more ours # A\n" {
		t.Fatalf("editor %q", got)
	}
	if len(toastButtons(a, "Load theirs")) != 1 {
		t.Fatal("the conflict is asked more than once, or not at all")
	}
	clickToast(t, a, "Load theirs")
	if a.editor.Text() != "theirs\n" || a.conflict != nil {
		t.Fatalf("editor %q, conflict %+v", a.editor.Text(), a.conflict)
	}
	a.open("B.md")
	a.open("A.md")
	fileIs(t, dir, "A.md", "theirs\n")
	if a.editor.Text() != "theirs\n" {
		t.Fatalf("editor after reopening: %q", a.editor.Text())
	}
	if _, err := os.Stat(filepath.Join(dir, "A (my edits).md")); err == nil {
		t.Fatal("a copy was made though the conflict was answered")
	}
	// Saving works again.
	a.editor.Replace(0, 0, "new ")
	autosave(a)
	fileIs(t, dir, "A.md", "new theirs\n")
}

// "Load theirs" loads the file as it is when clicked, and a second
// outside change does not ask twice.
func TestIssue257LoadTheirsReadsAgain(t *testing.T) {
	a, dir := conflictApp(t, nil)
	writeFiles(t, dir, map[string]string{"A.md": "theirs, later\n"})
	a.externalChange()
	clickToast(t, a, "Load theirs")
	if a.editor.Text() != "theirs, later\n" || a.saved != "theirs, later\n" {
		t.Fatalf("editor %q, saved %q", a.editor.Text(), a.saved)
	}
	fileIs(t, dir, "A.md", "theirs, later\n")
}

func TestIssue257KeepMine(t *testing.T) {
	a, dir := conflictApp(t, nil)
	clickToast(t, a, "Keep mine")
	fileIs(t, dir, "A.md", "ours # A\n")
	if a.conflict != nil || len(toastButtons(a, "Load theirs")) != 0 || a.saveErr != nil {
		t.Fatalf("conflict %+v, saveErr %v", a.conflict, a.saveErr)
	}
	a.externalChange() // the watcher reporting the save
	if a.conflict != nil {
		t.Fatal("the app's own save raised a conflict")
	}
	a.editor.Replace(0, 0, "and ")
	autosave(a)
	fileIs(t, dir, "A.md", "and ours # A\n")
}

// The autosave can come before the folder watcher reports the outside
// change (it waits for a quiet moment): the save must notice by itself.
func TestIssue257SaveBeforeTheWatcher(t *testing.T) {
	a, dir := newTestApp(t, map[string]string{"A.md": "# A\n", "B.md": "# B\n"})
	a.open("A.md")
	a.editor.Replace(0, 0, "ours ")
	writeFiles(t, dir, map[string]string{"A.md": "theirs\n"})
	autosave(a)
	fileIs(t, dir, "A.md", "theirs\n")
	if a.conflict == nil || len(toastButtons(a, "Load theirs")) != 1 {
		t.Fatal("the save did not ask about the outside change")
	}
	a.externalChange() // the watcher, late
	if len(toastButtons(a, "Load theirs")) != 1 {
		t.Fatal("asked twice")
	}
	// The same on the way to another note, with no timer in between.
	clickToast(t, a, "Keep mine")
	a.editor.Replace(0, 0, "again ")
	writeFiles(t, dir, map[string]string{"A.md": "theirs 2\n"})
	a.open("B.md")
	if a.cur != "B.md" {
		t.Fatalf("cur %q", a.cur)
	}
	fileIs(t, dir, "A.md", "theirs 2\n")
	fileIs(t, dir, "A (my edits).md", "again ours # A\n")
	// An outside text equal to the text here is no conflict.
	a.open("A.md")
	a.editor.Replace(0, 0, "same ")
	writeFiles(t, dir, map[string]string{"A.md": "same theirs 2\n"})
	autosave(a)
	if a.conflict != nil || a.saved != "same theirs 2\n" {
		t.Fatalf("conflict %+v, saved %q", a.conflict, a.saved)
	}
}

// Every way of leaving the note with the conflict unanswered keeps both
// texts.
func TestIssue257LeavingKeepsBoth(t *testing.T) {
	for name, leave := range map[string]func(a *App){
		"another note":  func(a *App) { a.open("B.md") },
		"close its tab": func(a *App) { a.closeTab(a.tabIndex("A.md")) },
		"new note":      func(a *App) { a.newNote() },
		"quit": func(a *App) {
			if !a.mayClose() {
				t.Error("mayClose refused")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, dir := conflictApp(t, nil)
			leave(a)
			fileIs(t, dir, "A.md", "theirs\n")
			fileIs(t, dir, "A (my edits).md", "ours # A\n")
			if a.conflict != nil || a.saveErr != nil || len(toastButtons(a, "Load theirs")) != 0 {
				t.Fatalf("conflict %+v, saveErr %v", a.conflict, a.saveErr)
			}
			if a.cur == "A.md" && a.editor.Text() != "theirs\n" {
				t.Fatalf("A is open and shows %q", a.editor.Text())
			}
			// The toast that says so opens the note with the text kept.
			clickToast(t, a, "Open")
			if a.cur != "A (my edits).md" || a.editor.Text() != "ours # A\n" {
				t.Fatalf("Open showed %q: %q", a.cur, a.editor.Text())
			}
		})
	}
}

// A second conflict on the same note gets its own copy, not the first
// one's file.
func TestIssue257SecondCopy(t *testing.T) {
	a, dir := conflictApp(t, map[string]string{"A (my edits).md": "an older copy\n"})
	a.open("B.md")
	fileIs(t, dir, "A (my edits).md", "an older copy\n")
	fileIs(t, dir, "A (my edits) 2.md", "ours # A\n")
}

// Without edits left here there is nothing to keep beside the note.
func TestIssue257LeavingAfterUndo(t *testing.T) {
	a, dir := conflictApp(t, nil)
	a.editor.Replace(0, 5, "") // back to the text last read
	a.open("B.md")
	fileIs(t, dir, "A.md", "theirs\n")
	if _, err := os.Stat(filepath.Join(dir, "A (my edits).md")); err == nil {
		t.Fatal("a copy of unedited text was made")
	}
	if a.conflict != nil {
		t.Fatal("conflict left")
	}
}

// A rename keeps the question with the note.
func TestIssue256RenameKeepsConflict(t *testing.T) {
	a, dir := conflictApp(t, nil)
	to, err := a.store.Rename("A.md", "Z")
	if err != nil {
		t.Fatal(err)
	}
	a.moved("A.md", to)
	if a.cur != "Z.md" || a.conflict == nil || a.conflict.path != "Z.md" {
		t.Fatalf("cur %q, conflict %+v", a.cur, a.conflict)
	}
	autosave(a)
	fileIs(t, dir, "Z.md", "theirs\n")
	clickToast(t, a, "Load theirs")
	if a.editor.Text() != "theirs\n" {
		t.Fatalf("editor %q", a.editor.Text())
	}
}

// Deleting the note ends its conflict and keeps both texts: the bin
// gets the note as it is on disk, the text here is saved beside it.
func TestIssue256DeleteEndsConflict(t *testing.T) {
	a, dir := conflictApp(t, nil)
	a.deleteCurrent()
	if a.conflict != nil || len(toastButtons(a, "Load theirs")) != 0 {
		t.Fatalf("conflict %+v", a.conflict)
	}
	if a.cur == "A.md" {
		t.Fatal("A still open")
	}
	ents, err := os.ReadDir(filepath.Join(dir, trashDir))
	if err != nil || len(ents) != 1 {
		t.Fatalf("bin: %v, %v", ents, err)
	}
	fileIs(t, dir, trashDir+"/"+ents[0].Name(), "theirs\n")
	fileIs(t, dir, "A (my edits).md", "ours # A\n")
	fileIs(t, dir, "B.md", "# B precious\n")
}

// The conflict ends by itself when there is no longer a choice.
func TestIssue257ConflictEndsByItself(t *testing.T) {
	t.Run("outside change undone", func(t *testing.T) {
		a, dir := conflictApp(t, nil)
		writeFiles(t, dir, map[string]string{"A.md": "# A\n"})
		a.externalChange()
		if a.conflict != nil || len(toastButtons(a, "Load theirs")) != 0 {
			t.Fatal("conflict left")
		}
		fileIs(t, dir, "A.md", "ours # A\n")
	})
	t.Run("outside text is the text here", func(t *testing.T) {
		a, dir := conflictApp(t, nil)
		writeFiles(t, dir, map[string]string{"A.md": "ours # A\n"})
		a.externalChange()
		if a.conflict != nil || a.saved != "ours # A\n" || len(toastButtons(a, "Load theirs")) != 0 {
			t.Fatalf("conflict %+v, saved %q", a.conflict, a.saved)
		}
	})
	t.Run("edits here undone", func(t *testing.T) {
		a, _ := conflictApp(t, nil)
		a.editor.Replace(0, 5, "")
		a.externalChange()
		if a.conflict != nil || a.editor.Text() != "theirs\n" {
			t.Fatalf("conflict %+v, editor %q", a.conflict, a.editor.Text())
		}
	})
	t.Run("note deleted outside", func(t *testing.T) {
		a, dir := conflictApp(t, nil)
		os.Remove(filepath.Join(dir, "A.md"))
		a.externalChange()
		if a.conflict != nil || len(toastButtons(a, "Load theirs")) != 0 {
			t.Fatal("conflict left")
		}
		a.editor.Replace(0, 0, "still ")
		autosave(a)
		fileIs(t, dir, "A.md", "still ours # A\n")
	})
	t.Run("gone when answered", func(t *testing.T) {
		a, dir := conflictApp(t, nil)
		os.Remove(filepath.Join(dir, "A.md"))
		clickToast(t, a, "Load theirs")
		if a.conflict != nil || a.editor.Text() != "ours # A\n" {
			t.Fatalf("conflict %+v, editor %q", a.conflict, a.editor.Text())
		}
		a.open("B.md") // leaving saves the only text left
		fileIs(t, dir, "A.md", "ours # A\n")
	})
}

// Opening the note that is already open (search Enter, a link to
// itself, its tab) leaves the conflict to the user.
func TestIssue256OpenSameNoteKeepsConflict(t *testing.T) {
	a, dir := conflictApp(t, nil)
	c := a.conflict
	a.open("A.md")
	if a.conflict != c || len(toastButtons(a, "Load theirs")) != 1 {
		t.Fatalf("conflict %+v after opening the open note", a.conflict)
	}
	if got := a.editor.Text(); got != "ours # A\n" {
		t.Fatalf("editor %q", got)
	}
	fileIs(t, dir, "A.md", "theirs\n")
	if _, err := os.Stat(filepath.Join(dir, "A (my edits).md")); err == nil {
		t.Fatal("a copy was made without the user")
	}
}
