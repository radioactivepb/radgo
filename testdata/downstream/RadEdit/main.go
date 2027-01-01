package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
	"git.radon.win/radon/radgo/radlib/text/highlight/grammars"
	"git.radon.win/radon/radgo/radlib/text/highlight/themes"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/syntax"
	"git.radon.win/radon/radgo/radui/window"
)

type document struct {
	code  *widget.CodeEditor
	saved string
	crlf  bool
}

func (d *document) load(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	s := string(data)
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return errors.New("RadEdit can only open UTF-8 text files")
	}
	d.crlf = strings.Contains(s, "\r\n") && strings.Count(s, "\n") == strings.Count(s, "\r\n")
	if d.crlf {
		s = strings.ReplaceAll(s, "\r\n", "\n")
	}
	d.saved = s
	d.code.SetText(s)
	d.code.Select(0, 0)
	return nil
}

func (d *document) save(path string) error {
	s := d.code.Text()
	out := s
	if d.crlf {
		out = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
	}
	if err := atomicfile.WriteFile(path, []byte(out), nil); err != nil {
		return err
	}
	d.saved = s
	return nil
}

func build(r *widget.Root) widget.Widget {
	ed := widget.NewCodeEditor()
	ed.TabWidth = 4
	d := document{code: ed}
	find := widget.NewFindBar(ed, nil)
	status := widget.NewStatusBar()
	doc := widget.NewDocumentController(r, &widget.DocumentOptions{
		AppName: "RadEdit", SaveName: "Untitled.txt", NoSystemRecent: true,
		Load: d.load, Save: d.save, New: func() { d.saved = ""; d.crlf = false; ed.SetText("") },
	})
	r.OnClose = doc.MayClose
	r.AfterClose(doc.Close)
	style := func(t *widget.Theme) {
		path := doc.Path()
		ed.UseTabs = filepath.Ext(path) == ".go"
		if g := grammars.ForFile(path, ""); g != nil {
			ed.SetStyler(syntax.New(g, themes.ForMode(t.Scheme == widget.Dark)))
		} else {
			ed.SetStyler(nil)
		}
	}
	r.OnThemeChange = style
	refresh := func() {
		start, end := ed.Selection()
		b := ed.Buffer()
		pos := b.Pos(end)
		lineEnding := "LF"
		if d.crlf {
			lineEnding = "CRLF"
		}
		selection := ""
		if end > start {
			selection = fmt.Sprintf("    %d bytes selected", end-start)
		}
		name := doc.Path()
		if name == "" {
			name = doc.Name()
		}
		if doc.Modified() {
			name = "* " + name
		}
		status.SetText(fmt.Sprintf("Ln %d, Col %d%s     |     %d lines     |     UTF-8   %s     |     %s", pos.Line+1, b.Snapshot().Column(end, ed.TabWidth)+1, selection, b.LineCount(), lineEnding, name))
	}
	var styledPath string
	doc.OnChange = func() {
		if styledPath != doc.Path() {
			styledPath = doc.Path()
			style(r.Theme())
		}
		refresh()
	}
	ed.OnChange = func() {
		doc.SetModified(ed.Buffer().Len() != len(d.saved) || ed.Text() != d.saved)
		refresh()
	}
	ed.OnSelect = func(_, _ int) { refresh() }
	actions := doc.Actions()
	r.AddActions(actions...)
	var items []widget.Widget
	for _, a := range actions {
		items = append(items, a.ToolButton())
	}
	items = append(items, widget.NewSeparator(),
		widget.NewAction("edit.undo", "Undo", ed.Undo).ToolButton(),
		widget.NewAction("edit.redo", "Redo", ed.Redo).ToolButton(),
		widget.NewSpacer(),
		widget.NewAction("edit.find", "Find", find.Open).ToolButton(),
		widget.NewAction("edit.replace", "Replace", find.OpenReplace).ToolButton())
	r.Post(func() {
		ed.Focus()
		if len(os.Args) > 1 {
			doc.OpenPath(os.Args[1])
		}
		refresh()
	})
	return widget.Column(widget.NewToolbar(items...), widget.Grow(find, 1), status)
}

func main() {
	if err := widget.RunApp(context.Background(), &widget.AppOptions{Window: window.Options{Title: "RadEdit", Width: 1040, Height: 720}}, build); err != nil {
		log.Fatal(err)
	}
}
