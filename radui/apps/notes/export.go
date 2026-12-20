package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"

	"git.radon.win/radon/radlib-go/v2/doc/pdf"
	"git.radon.win/radon/radlib-go/v2/text/highlight/themes"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/widget/icon"
	"git.radon.win/radon/radui-go/v2/widget/pdfexport"
	"git.radon.win/radon/radui-go/v2/widget/syntax"
	"git.radon.win/radon/radui-go/v2/window"
)

// chooseExport asks where to save the open note as PDF, then exports.
func (a *App) chooseExport() {
	if a.cur == "" {
		return
	}
	a.flush()
	a.root.ShowFileDialog(window.FileDialog{
		Mode: window.SaveFile, Title: "Export as PDF", AcceptLabel: "Export",
		Name:    Title(a.cur) + ".pdf",
		Filters: []window.FileFilter{{Name: "PDF documents", Patterns: []string{"*.pdf"}, MIMEs: []string{"application/pdf"}}},
	}, func(e window.FileDialogEvent) {
		if e.Err != nil || len(e.Paths) == 0 {
			return
		}
		p := e.Paths[0]
		if !strings.EqualFold(filepath.Ext(p), ".pdf") {
			p += ".pdf"
		}
		if err := a.exportPDF(p); err != nil {
			a.root.ShowToast(widget.Toast{Text: "Could not export: " + err.Error(), Icon: icon.Error, Duration: -1})
			return
		}
		a.root.ShowToast(widget.Toast{
			Text: "Exported “" + Title(a.cur) + "” as PDF", Icon: icon.Check, Action: "Open",
			OnAction: func() {
				if a.openURL != nil {
					a.openURL(localFileURL(p))
				}
			},
		})
	})
}

// exportPDF writes the open note to path as a PDF: the preview's look
// in the light theme, with page numbers, bookmarks for headings and
// clickable links.
func (a *App) exportPDF(path string) error {
	src := a.editor.Text()
	view := widget.NewMarkdownView(src)
	view.LoadImage = a.loadImage
	if a.set.Highlight {
		view.Highlight = syntax.CodeBlocks(nil, themes.LightPlus())
	}
	view.Rebuild()
	th := a.root.Theme()
	if th != nil && th.Scheme != widget.Light {
		th = th.WithScheme(widget.Light)
	}
	var buf bytes.Buffer
	err := pdfexport.Write(&buf, view, &pdfexport.Options{
		Theme: th, PageNumbers: true,
		Info: pdf.Info{Title: Title(a.cur), Creator: "Notes (radui-go)"},
	})
	if err != nil {
		return err
	}
	tmp := path + ".part"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
