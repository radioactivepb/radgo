// Command miniedit is a small text editor for one file, made of ready-made
// parts: a CodeEditor for the text, a FindBar for find and replace, a
// DocumentController for the File commands, the window title and the "Save
// changes?" question, and atomicfile for saving. Use it as a start for an
// editor of your own.
//
//	go run ./examples/miniedit notes.txt
//
// See lspedit for syntax highlighting and language servers, and apps/notes
// for a whole app.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "MiniEdit", Width: 800, Height: 600},
	}, func(root *widget.Root) widget.Widget { return newEditor(root, os.Args[1:]) })
	if err != nil {
		log.Fatal(err)
	}
}

// newEditor returns the window's content, with the first file of args open.
func newEditor(root *widget.Root, args []string) widget.Widget {
	ed := widget.NewCodeEditor()
	ed.Label = "Text"

	doc := widget.NewDocumentController(root, &widget.DocumentOptions{
		AppName: "MiniEdit",
		New:     func() { ed.SetText("") },
		Load:    func(path string) error { return load(ed, path) },
		Save:    func(path string) error { return save(ed, path) },
	})
	doc.SetEditor(ed) // the title and the question follow edits, undo and redo
	root.OnClose = doc.MayClose

	find := widget.NewFindBar(ed, nil)
	findText := widget.NewAction("edit.find", "Find", find.Open)
	findText.SetShortcuts("Primary+F")
	replaceText := widget.NewAction("edit.replace", "Replace", find.OpenReplace)
	replaceText.SetShortcuts("Primary+Alt+F")

	files := doc.Actions()
	root.AddActions(files...)
	root.AddActions(findText, replaceText)
	var fileItems []*widget.MenuItem
	for _, a := range files {
		fileItems = append(fileItems, a.MenuItem())
	}
	menus := widget.NewMenuBar().
		AddMenu("File", fileItems...).
		AddMenu("Edit", findText.MenuItem(), replaceText.MenuItem())

	status := widget.NewStatusBar()
	ed.OnSelect = func(start, _ int) {
		// The editor counts bytes; people count characters, from one.
		p := ed.Buffer().Snapshot().PosUnits(start, buffer.Graphemes)
		status.SetText(fmt.Sprintf("Line %d, column %d", p.Line+1, p.Col+1))
	}
	ed.OnSelect(ed.Selection())

	doc.HandleArgs(args, ".")
	root.Post(ed.Focus)
	return widget.Column(menus, widget.Grow(find, 1), status).WithGap(0)
}

// load puts the file at path into ed. An error leaves ed as it was.
func load(ed *widget.CodeEditor, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// Anything else would not come out of the editor as it went in.
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return errors.New("not a UTF-8 text file")
	}
	ed.SetText(string(data))
	return nil
}

// save writes ed's text to path, straight from the buffer. The file has
// its old contents until all of the new ones are on disk.
func save(ed *widget.CodeEditor, path string) error {
	f, err := atomicfile.Create(path, nil)
	if err != nil {
		return err
	}
	defer f.Abort() // does nothing after Commit
	if _, err := ed.Buffer().WriteTo(f); err != nil {
		return err
	}
	return f.Commit()
}
