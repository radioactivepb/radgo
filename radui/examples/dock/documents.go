package main

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/dock"
)

// With -documents, the files open as documents: panels in the center
// area, in tab groups the user can split. The editor of the plain
// example is replaced by a hint that shows while no document is open.

// docPrefix starts the panel ID of a document, before the file's name.
const docPrefix = "doc:"

// newDocument returns the panel of the file named name, with its text
// made up: the example opens no files. It is also the dock's NewPanel,
// which makes the documents of a saved layout again.
func (a *app) newDocument(name string) *dock.Panel {
	editor := widget.NewCodeEditor()
	editor.SetLabel(name)
	editor.SetText("// " + name + "\n")
	p := &dock.Panel{ID: docPrefix + name, Title: name, Content: editor, Document: true}
	editor.OnChange = func() { a.dock.SetModified(p.ID, true) }
	// A modified document asks before it closes. The question is
	// answered later, so OnClose keeps it open, and the answer removes
	// it.
	p.OnClose = func() bool {
		if !p.Modified {
			return true
		}
		a.root.Confirm("Close "+name+"?", "Its changes are not saved.", "Close", "", func(ok bool) {
			if ok {
				a.dock.RemovePanel(p.ID)
			}
		})
		return false
	}
	return p
}

// documentFor is the dock's NewPanel.
func (a *app) documentFor(id string) *dock.Panel {
	name, ok := strings.CutPrefix(id, docPrefix)
	if !ok {
		return nil
	}
	return a.newDocument(name)
}

// openFile shows the document of the file named name, opening it first
// when it is not open.
func (a *app) openFile(name string) {
	if a.dock.Show(docPrefix + name) {
		return
	}
	if err := a.dock.AddPanel(a.newDocument(name)); err != nil {
		a.status.SetText(err.Error())
	}
}

// saveDocument is Save: the active document's changes are saved.
func (a *app) saveDocument() string {
	id := a.dock.ActiveDocument()
	if id == "" {
		return "No document to save"
	}
	a.dock.SetModified(id, false)
	return fmt.Sprintf("Saved %s", a.dock.Panel(id).Title)
}
