package widget

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// savedEditor is what CodeEditor and TextArea share for these tests.
type savedEditor interface {
	Widget
	DocumentEditor
	Text() string
	SetText(string)
	Replace(start, end int, s string)
	Undo()
	Redo()
}

func savedEditors() map[string]func() savedEditor {
	return map[string]func() savedEditor{
		"CodeEditor": func() savedEditor { return NewCodeEditor() },
		"TextArea":   func() savedEditor { return NewTextArea() },
	}
}

func TestEditorSavedMark(t *testing.T) {
	for name, newEditor := range savedEditors() {
		t.Run(name, func(t *testing.T) {
			ed := newEditor()
			r, _ := newTestRoot(t, 300, 200, ed)
			told, tells := false, 0
			cancel := ed.WatchModified(func(m bool) {
				if m == told {
					t.Errorf("WatchModified told %v twice", m)
				}
				told = m
				tells++
			})
			check := func(want bool) {
				t.Helper()
				if ed.Modified() != want || told != want {
					t.Fatalf("with %q: modified %v, told %v, want %v", ed.Text(), ed.Modified(), told, want)
				}
			}
			check(false)
			ed.SetText("")
			check(false)
			ed.SetText("ab")
			check(true)
			ed.MarkSaved()
			check(false)
			ed.Replace(0, 1, "c") // the same length
			check(true)
			ed.Undo()
			check(false)
			ed.Redo()
			check(true)
			ed.MarkSaved()
			ed.Undo()
			check(true)
			ed.Redo()
			check(false)
			ed.Undo()
			ed.Replace(0, 1, "x") // the saved state is out of reach
			check(true)
			ed.Undo()
			check(true)

			// Typing goes on in a step of its own after the mark, and a run of
			// typing is modified from its first character.
			ed.SetText("")
			ed.MarkSaved()
			r.SetFocus(ed)
			typeText(r, "a")
			check(true)
			typeText(r, "b")
			ed.MarkSaved()
			check(false)
			typeText(r, "c")
			check(true)
			typeText(r, "d")
			ed.Undo()
			check(false)
			if ed.Text() != "ab" {
				t.Fatalf("undo went past the mark, to %q", ed.Text())
			}

			n := tells
			cancel()
			cancel()
			ed.SetText("other")
			if tells != n {
				t.Fatal("told after cancel")
			}
		})
	}
}

// A mark set inside a run of typing that goes on is not the run's end.
func TestTextAreaSavedInRun(t *testing.T) {
	a := NewTextArea()
	a.ed.insert("a", kindType)
	a.ed.savedID = a.ed.stateID // as markSaved, but the run goes on
	a.ed.insert("b", kindType)
	if len(a.ed.undo) != 1 || !a.Modified() {
		t.Fatalf("%d steps, modified %v", len(a.ed.undo), a.Modified())
	}
	a.ed.savedID = a.ed.stateID
	a.ed.insert("c", kindType)
	a.ed.replace(2, 3, "", kindDelete)
	a.ed.savedID = a.ed.stateID
	a.ed.replace(1, 2, "", kindDelete)
	if len(a.ed.undo) != 2 || !a.Modified() {
		t.Fatalf("%d steps, modified %v", len(a.ed.undo), a.Modified())
	}
}

// Edits made on the buffer itself count, though OnChange does not hear of
// them.
func TestCodeEditorSavedBuffer(t *testing.T) {
	c := NewCodeEditor()
	var told []bool
	c.WatchModified(func(m bool) { told = append(told, m) })
	c.Buffer().InsertString(0, "x")
	c.Buffer().Undo()
	c.Buffer().Group(func() {
		c.Buffer().InsertString(0, "x")
		c.Buffer().InsertString(0, "y")
	})
	if want := []bool{true, false, true}; !reflect.DeepEqual(told, want) {
		t.Fatalf("told %v, want %v", told, want)
	}
}

// A watcher that marks the text itself does not leave those after it with
// old news.
func TestWatchModifiedNested(t *testing.T) {
	a := NewTextArea()
	a.WatchModified(func(m bool) {
		if m {
			a.MarkSaved()
		}
	})
	last := false
	a.WatchModified(func(m bool) { last = m })
	a.SetText("x")
	if a.Modified() || last {
		t.Fatalf("modified %v, last told %v", a.Modified(), last)
	}
}

// savedState is what a DocumentController's OnChange saw.
type savedState struct {
	name     string
	modified bool
}

func TestDocumentSetEditor(t *testing.T) {
	for name, newEditor := range savedEditors() {
		t.Run(name, func(t *testing.T) {
			ed := newEditor()
			dir := t.TempDir()
			r, h, doc, _ := documentSetup(t, func(o *DocumentOptions) {
				o.Load = func(p string) error {
					b, err := os.ReadFile(p)
					if err != nil {
						return err
					}
					ed.SetText(string(b))
					if string(b) == "broken" {
						return errors.New("broken half way")
					}
					return nil
				}
				o.Save = func(p string) error { return os.WriteFile(p, []byte(ed.Text()), 0o600) }
				o.New = func() { ed.SetText("template") }
			})
			a, broken := filepath.Join(dir, "a.txt"), filepath.Join(dir, "broken.txt")
			for p, s := range map[string]string{a: "text", broken: "broken"} {
				if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			ed.SetText("early")
			doc.SetEditor(ed)
			if !doc.Modified() {
				t.Fatal("text from before SetEditor does not count")
			}
			ed.MarkSaved()
			var seen []savedState
			doc.OnChange = func() { seen = append(seen, savedState{doc.Name(), doc.Modified()}) }
			check := func(want ...savedState) {
				t.Helper()
				if !reflect.DeepEqual(seen, want) {
					t.Fatalf("OnChange saw %v, want %v", seen, want)
				}
				if doc.Modified() != ed.Modified() {
					t.Fatalf("document modified %v, editor %v", doc.Modified(), ed.Modified())
				}
				seen = nil
			}

			doc.OpenPath(a) // not "modified" under the old name on the way
			check(savedState{"a.txt", false})
			ed.Replace(0, 1, "T")
			check(savedState{"a.txt", true})
			if h.title != "*a.txt — Notes" {
				t.Fatalf("title %q", h.title)
			}
			ed.Undo()
			check(savedState{"a.txt", false})
			ed.Redo()
			doc.Save(nil)
			check(savedState{"a.txt", true}, savedState{"a.txt", false})
			ed.Undo()
			check(savedState{"a.txt", true})
			ed.Redo()
			check(savedState{"a.txt", false})

			// A failed load: what it changed shows, a mark of the app's stays.
			doc.OpenPath(filepath.Join(dir, "none.txt"))
			documentDialogButton(t, r, "OK")
			check()
			doc.SetModified(true)
			_ = doc.replace(func() error { return errors.New("nothing changed") })
			if !doc.Modified() {
				t.Fatal("a failed load took the app's mark away")
			}
			doc.SetModified(false)
			seen = nil
			doc.OpenPath(broken)
			documentDialogButton(t, r, "OK")
			check(savedState{"a.txt", true})
			ed.MarkSaved()
			check(savedState{"a.txt", false})

			doc.New()
			check(savedState{doc.root.Strings().Untitled, false})
			if ed.Text() != "template" {
				t.Fatalf("New left %q", ed.Text())
			}

			doc.SetEditor(nil)
			ed.SetText("x")
			if doc.Modified() {
				t.Fatal("still tied after SetEditor(nil)")
			}
			doc.SetEditor(ed)
			doc.Close()
			ed.MarkSaved()
			if !doc.Modified() {
				t.Fatal("still tied after Close")
			}
		})
	}
}

// RichEditor's mark follows formats as well as text, and a
// DocumentController can follow it.
func TestRichEditorSaved(t *testing.T) {
	e := NewRichEditor(nil)
	r, _ := newTestRoot(t, 300, 200, e)
	var told []bool
	e.WatchModified(func(m bool) { told = append(told, m) })
	check := func(want bool) {
		t.Helper()
		if e.Modified() != want {
			t.Fatalf("with %q: modified %v", e.Markdown(), !want)
		}
	}
	check(false)
	e.SetMarkdown("one two")
	check(true)
	e.MarkSaved()
	check(false)
	e.Select(0, 3)
	e.ToggleFormat(FormatBold)
	check(true)
	e.Undo()
	check(false)
	e.Redo()
	check(true)
	e.Undo()
	e.SetParagraphFormat(ParagraphFormat{Kind: BlockHeading, Level: 1})
	check(true)
	e.MarkSaved()
	r.SetFocus(e.area)
	e.Select(7, 7)
	typeText(r, "x")
	check(true)
	e.Undo()
	check(false)
	e.SetMarkdown("**one** two") // the same text in other formats
	check(true)
	if want := []bool{true, false, true, false, true, false, true, false, true, false, true}; !reflect.DeepEqual(told, want) {
		t.Errorf("told %v, want %v", told, want)
	}

	// Typed Markdown that becomes a format and goes back to text again.
	e.SetMarkdown("")
	e.MarkSaved()
	typeText(r, "_a_")
	typeText(r, "b")
	check(true)
	for e.CanUndo() {
		e.Undo()
	}
	check(false)

	c := NewDocumentController(r, &DocumentOptions{
		Load: func(string) error { return e.SetMarkdown("# new") }, Save: func(string) error { return nil }, NoSystemRecent: true,
	})
	c.SetEditor(e)
	c.OpenPath("x.md")
	if c.Modified() {
		t.Error("modified after loading")
	}
	e.Replace(0, 0, "a")
	if !c.Modified() {
		t.Error("an edit does not count")
	}
}
