// Command composer is a chat composer built on widget.RichEditor: a
// toolbar of format actions, an editor that grows with its text and
// sends on Enter, and the sent messages shown in a DocView. Primary+B,
// Primary+I, Primary+K and the other format keys work in the editor;
// Shift+Enter starts a new paragraph.
package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"log"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Composer", Width: 560, Height: 480},
	}, func(*widget.Root) widget.Widget {
		return newView().root
	})
	if err != nil {
		log.Fatal(err)
	}
}

// view is the composer's widgets.
type view struct {
	root    widget.Widget
	editor  *widget.RichEditor
	history *widget.DocView
	sent    []widget.Block
	// pictures holds pasted pictures by the Src the editor gets.
	pictures map[string][]byte
}

func newView() *view {
	v := &view{history: widget.NewDocView(), editor: widget.NewRichEditor(nil)}
	ed := v.editor
	ed.Placeholder = "Write a message"
	ed.Lines, ed.MaxLines = 2, 8
	ed.OnSubmit = v.send
	ed.OnLink = func(target any) { log.Printf("open link %v", target) }
	// Pasted pictures are kept in memory; a real app would upload them.
	v.pictures = map[string][]byte{}
	ed.OnPasteImage = func(mime string, data []byte) (widget.InlineImage, bool) {
		src := fmt.Sprintf("pasted-%d", len(v.pictures)+1)
		v.pictures[src] = data
		return widget.InlineImage{Src: src, Width: 240}, true
	}
	ed.LoadImage = v.picture
	v.history.LoadImage = v.picture
	var tools []widget.Widget
	for _, a := range ed.FormatActions() {
		if a.Icon() == nil {
			continue
		}
		if a.ID() != "format.link" { // Link opens a popover that takes the keyboard
			// A click on a tool button takes the keyboard: give it back.
			run := a.OnRun
			a.OnRun = func() { run(); ed.Focus() }
		}
		tools = append(tools, a.ToolButton())
	}
	send := widget.NewButton("Send", v.send)
	v.root = widget.Column(
		widget.Grow(widget.NewScrollView(v.history), 1),
		widget.NewToolbar(tools...),
		widget.Row(widget.Grow(ed, 1), send),
	)
	return v
}

// picture decodes a pasted picture; other sources (from pasted HTML)
// are not fetched.
func (v *view) picture(src any) image.Image {
	s, _ := src.(string)
	data, ok := v.pictures[s]
	if !ok {
		return nil
	}
	// Check the size before decoding: a small file can claim a huge one.
	if c, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || c.Width*c.Height > 32<<20 {
		return nil
	}
	im, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return im
}

// send moves the editor's message to the history.
func (v *view) send() {
	if v.editor.IsEmpty() {
		return
	}
	v.sent = append(v.sent, v.editor.Blocks()...)
	v.history.SetBlocks(v.sent)
	v.editor.SetMarkdown("")
	v.editor.Focus()
}
