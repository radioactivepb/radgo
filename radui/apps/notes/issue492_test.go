package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// noteFiles lists the notes of the folder, sorted.
func noteFiles(t *testing.T, a *App) string {
	t.Helper()
	tr, err := a.store.Scan()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(tr.Notes, ",")
}

// typeKeys types s a key at a time into the focused widget.
func typeKeys(a *App, s string) {
	for _, r := range s {
		typeText(a.root, string(r))
	}
}

// emptyApp returns an app with files and no note open, the editor
// focused.
func emptyApp(t *testing.T, files map[string]string) (*App, string) {
	t.Helper()
	a, dir := newTestApp(t, files)
	for a.tabs.Len() > 0 {
		a.closeTab(0)
	}
	a.editor.Focus()
	return a, dir
}

// A note made by typing into the empty window was named after its first
// letter (#492). Its name now follows the first line at each save.
func TestIssue492NameFollowsFirstLine(t *testing.T) {
	a, dir := emptyApp(t, nil)
	typeKeys(a, "S")
	if a.cur != "S.md" {
		t.Fatalf("first keystroke: %q", a.cur)
	}
	typeKeys(a, "hopping")
	autosave(a) // the app's own timer, not a call to flush
	check := func(name, text string) {
		t.Helper()
		if a.cur != name+".md" || noteFiles(t, a) != name+".md" {
			t.Fatalf("open %q, files %q, want %s.md", a.cur, noteFiles(t, a), name)
		}
		fileIs(t, dir, name+".md", text)
		if a.noteTitle.Text() != name || a.tabs.Len() != 1 || a.tabs.Title(0) != name || a.tabs.Modified(0) {
			t.Errorf("title %q, tab %q, modified %v", a.noteTitle.Text(), a.tabs.Title(0), a.tabs.Modified(0))
		}
		if a.set.LastNote != a.cur || !slices.Equal(a.set.Tabs, []string{a.cur}) {
			t.Errorf("settings: last %q, tabs %q", a.set.LastNote, a.set.Tabs)
		}
		if sel := a.sidebarTree.SelectedNodes(); !slices.Equal(sel, []string{a.cur}) {
			t.Errorf("tree selection %q", sel)
		}
		if hits := a.index.Search(name, 0); len(hits) != 1 || hits[0].Path != a.cur {
			t.Errorf("index: %+v", hits)
		}
	}
	check("Shopping", "Shopping")
	// The editor keeps the focus and the caret through a rename.
	typeKeys(a, " list")
	autosave(a)
	check("Shopping list", "Shopping list")
	// The rest of the note does not name it.
	press(a.root, window.KeyEnter)
	typeKeys(a, "milk")
	autosave(a)
	check("Shopping list", "Shopping list\nmilk")
	// Undo takes the text back, and the name follows.
	for range 100 {
		if a.editor.Text() == "Shopping" || !a.editor.CanUndo() {
			break
		}
		a.editor.Undo()
	}
	if a.editor.Text() != "Shopping" {
		t.Fatalf("undo history lost: %q", a.editor.Text())
	}
	autosave(a)
	check("Shopping", "Shopping")
	// An empty first line keeps the name.
	a.editor.Replace(0, len(a.editor.Text()), "")
	autosave(a)
	check("Shopping", "")
}

// The name stays once the note is left, and no other note is renamed
// by editing its first line.
func TestIssue492OnlyWhileNew(t *testing.T) {
	a, dir := emptyApp(t, map[string]string{"Old.md": "# Old\n"})
	typeKeys(a, "Plan")
	a.open("Old.md") // leaves before any autosave: the leave names it
	if got := noteFiles(t, a); got != "Old.md,Plan.md" {
		t.Fatalf("files %q", got)
	}
	a.editor.Replace(0, len(a.editor.Text()), "# Renamed heading\n")
	a.flush()
	a.open("Plan.md")
	a.editor.Replace(0, len(a.editor.Text()), "Something else\n")
	a.flush()
	if got := noteFiles(t, a); got != "Old.md,Plan.md" {
		t.Fatalf("an existing note was renamed: %q", got)
	}
	fileIs(t, dir, "Plan.md", "Something else\n")
}

// Closing the tab before the autosave names the note and closes it.
func TestIssue492CloseTab(t *testing.T) {
	a, dir := emptyApp(t, nil)
	typeKeys(a, "Draft")
	a.carets["D.md"] = [2]int{1, 1}
	a.closeTab(0)
	if a.cur != "" || a.tabs.Len() != 0 || len(a.tabPaths) != 0 {
		t.Fatalf("cur %q, tabs %q", a.cur, a.tabPaths)
	}
	fileIs(t, dir, "Draft.md", "Draft")
	if _, ok := a.carets["Draft.md"]; ok {
		t.Error("the closed note's caret is kept")
	}
}

// Opening the note that is open (its tab, a search result) saves it,
// which may rename it: it stays the open one.
func TestIssue492ReopenSame(t *testing.T) {
	a, _ := emptyApp(t, map[string]string{"work/x.txt": ""})
	typeKeys(a, "Note")
	a.sidebarTree.SelectNode("work")
	a.open("N.md")
	if a.cur != "Note.md" || a.tabs.Len() != 1 || a.tabs.Selected() != 0 {
		t.Fatalf("cur %q, tabs %q", a.cur, a.tabPaths)
	}
	if sel := a.sidebarTree.SelectedNodes(); !slices.Equal(sel, []string{"Note.md"}) {
		t.Errorf("tree selection %q", sel)
	}
}

// A taken name gets a number, without writing over the note that has it,
// and the number is not counted up by later saves.
func TestIssue492Collision(t *testing.T) {
	a, dir := emptyApp(t, map[string]string{"Shopping.md": "old\n"})
	typeKeys(a, "Shopping")
	a.flush()
	if a.cur != "Shopping 2.md" {
		t.Fatalf("open %q", a.cur)
	}
	press(a.root, window.KeyEnter)
	typeKeys(a, "eggs")
	a.flush()
	a.editor.Replace(0, 0, "# ") // the same title from other text
	a.flush()
	if a.cur != "Shopping 2.md" {
		t.Fatalf("open %q", a.cur)
	}
	a.editor.Replace(len("# Shopping"), len("# Shopping"), " list")
	a.flush()
	if got := noteFiles(t, a); got != "Shopping list.md,Shopping.md" {
		t.Fatalf("files %q", got)
	}
	fileIs(t, dir, "Shopping.md", "old\n")
	fileIs(t, dir, "Shopping list.md", "# Shopping list\neggs")
}

// A note that a link names keeps its name: renaming it would break the
// link.
func TestIssue492Linked(t *testing.T) {
	for _, link := range []string{"Trip.md", "Trip", "work/../Trip.md#day-1", "%54rip.md"} {
		a, _ := emptyApp(t, map[string]string{"Index.md": "[next](" + link + ")\n"})
		typeKeys(a, "Trip")
		a.flush()
		typeKeys(a, " to Lisbon")
		a.flush()
		if a.cur != "Trip.md" {
			t.Errorf("link %q: renamed to %q", link, a.cur)
		}
		// With the link gone the name follows again.
		if err := os.Remove(filepath.Join(a.store.Root, "Index.md")); err != nil {
			t.Fatal(err)
		}
		a.rescan()
		typeKeys(a, "!")
		a.flush()
		if a.cur != "Trip to Lisbon!.md" {
			t.Errorf("link %q removed: %q", link, a.cur)
		}
	}
}

// A name the user gave stays; a cancelled Rename changes nothing.
func TestIssue492Rename(t *testing.T) {
	a, _ := emptyApp(t, nil)
	typeKeys(a, "Ab")
	a.renameSelected() // saves first: the prompt shows the whole name
	if a.cur != "Ab.md" {
		t.Fatalf("open %q", a.cur)
	}
	press(a.root, window.KeyEscape)
	a.editor.Focus()
	a.editor.Select(2, 2)
	typeKeys(a, "c")
	a.flush()
	if a.cur != "Abc.md" {
		t.Fatalf("after a cancelled rename: %q", a.cur)
	}
	a.renameSelected()
	// A save that comes while the prompt is up leaves the name alone.
	a.editor.Replace(3, 3, "d")
	a.flush()
	if a.cur != "Abc.md" {
		t.Fatalf("renamed under the prompt: %q", a.cur)
	}
	typeText(a.root, "Mine")
	press(a.root, window.KeyEnter)
	if a.cur != "Mine.md" {
		t.Fatalf("rename: %q", a.cur)
	}
	a.editor.Focus()
	typeKeys(a, "more ")
	a.flush()
	if got := noteFiles(t, a); got != "Mine.md" {
		t.Fatalf("the user's name did not stay: %q", got)
	}
}

// Renaming the folder of the new note leaves it new.
func TestIssue492FolderRename(t *testing.T) {
	a, _ := emptyApp(t, map[string]string{"work/x.txt": ""})
	a.sidebarTree.SelectNode("work")
	typeKeys(a, "Ab")
	a.flush()
	a.sidebarTree.SelectNode("work")
	a.renameSelected()
	typeText(a.root, "jobs")
	press(a.root, window.KeyEnter)
	a.editor.Focus()
	a.editor.Select(2, 2)
	typeKeys(a, "c")
	a.flush()
	if a.cur != "jobs/Abc.md" {
		t.Fatalf("open %q", a.cur)
	}
}

// Move to Bin right after typing: the note goes, under its whole name,
// and a selected folder is not lost to the rename.
func TestIssue492Delete(t *testing.T) {
	a, _ := emptyApp(t, nil)
	typeKeys(a, "Gone")
	a.deleteCurrent()
	if got := noteFiles(t, a); got != "" || a.cur != "" || a.tabs.Len() != 0 {
		t.Fatalf("files %q, open %q", got, a.cur)
	}
	clickToast(t, a, "Undo")
	if a.cur != "Gone.md" {
		t.Fatalf("restored %q", a.cur)
	}

	a, dir := emptyApp(t, map[string]string{"work/x.txt": ""})
	typeKeys(a, "Stays")
	a.sidebarTree.SelectNode("work")
	a.deleteCurrent()
	if _, err := os.Stat(filepath.Join(dir, "work")); !os.IsNotExist(err) {
		t.Fatalf("the selected folder is still there: %v", err)
	}
	if got := noteFiles(t, a); got != "Stays.md" || a.cur != "Stays.md" {
		t.Fatalf("files %q, open %q", got, a.cur)
	}
}

// A note that changed outside Notes is not only ours to name.
func TestIssue492OutsideChange(t *testing.T) {
	for name, change := range map[string]func(dir string){
		"written": func(dir string) { writeFiles(t, dir, map[string]string{"Ab.md": "theirs\n"}) },
		"deleted": func(dir string) { os.Remove(filepath.Join(dir, "Ab.md")) },
	} {
		for _, watched := range []bool{true, false} {
			a, dir := emptyApp(t, nil)
			typeKeys(a, "Ab")
			a.flush()
			change(dir)
			if watched {
				a.externalChange()
			}
			a.editor.Replace(len(a.editor.Text()), len(a.editor.Text()), "c")
			a.flush()
			if a.conflict != nil {
				// Answering the question does not make the note new again.
				clickToast(t, a, "Keep mine")
				a.editor.Replace(len(a.editor.Text()), len(a.editor.Text()), "d")
				a.flush()
			}
			if a.cur != "Ab.md" {
				t.Errorf("%s (watched %v): renamed to %q", name, watched, a.cur)
			}
		}
	}
}

// On Windows a first line may hold characters no file name can.
func TestIssue492WindowsNames(t *testing.T) {
	defer func(v bool) { windowsNames = v }(windowsNames)
	windowsNames = true
	a, _ := emptyApp(t, nil)
	typeKeys(a, `"Why?" <a|b*c>`)
	a.flush()
	if a.cur != "Why    a b c.md" {
		t.Fatalf("open %q", a.cur)
	}
}
