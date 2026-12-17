package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestOpenAfterFailedSaveLosesEdits: when the open note cannot be
// saved, switching to another note (sidebar, tab, link, search result)
// replaces the editor's text all the same, and the unsaved edits are
// gone. closeTab keeps the note in that case; open, quit and the
// window's close do not.
func TestOpenAfterFailedSaveLosesEdits(t *testing.T) {
	a, dir := newTestApp(t, map[string]string{"sub/a.md": "alpha\n", "b.md": "beta\n"})
	a.open("sub/a.md")
	a.editor.SetText("alpha\nan hour of typing\n")
	a.edited(a.editor.Text())
	// The folder goes away under the app (an unmounted share, a sync
	// tool): the save fails.
	if err := os.RemoveAll(filepath.Join(dir, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	a.open("b.md") // a click in the sidebar
	if a.saveErr == nil {
		t.Skip("the save did not fail here")
	}
	if a.cur == "b.md" && a.editor.Text() == "beta\n" {
		t.Errorf("the save of sub/a.md failed (%v) and the app opened b.md anyway: the unsaved text is in no file and no longer in the editor", a.saveErr)
	}
}

// TestSaveErrSticksAfterUndo: after a failed save, taking the edit
// back (the text equals the saved text again) leaves saveErr set, and
// Ctrl+W then never closes the tab.
func TestSaveErrSticksAfterUndo(t *testing.T) {
	a, dir := newTestApp(t, map[string]string{"sub/a.md": "alpha\n", "b.md": "beta\n"})
	a.open("b.md")
	a.open("sub/a.md")
	a.editor.SetText("alpha\nx\n")
	a.edited(a.editor.Text())
	os.RemoveAll(filepath.Join(dir, "sub"))
	os.WriteFile(filepath.Join(dir, "sub"), nil, 0o644)
	a.flush()
	if a.saveErr == nil {
		t.Skip("the save did not fail here")
	}
	a.editor.SetText("alpha\n") // undo: nothing is unsaved now
	a.edited(a.editor.Text())
	n := a.tabs.Len()
	a.closeTab(a.tabs.Selected())
	if a.tabs.Len() != n-1 {
		t.Errorf("nothing is unsaved (text == saved), but the tab does not close: saveErr is still %v", a.saveErr)
	}
}
