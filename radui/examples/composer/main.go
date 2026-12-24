// Command composer is a chat composer built on widget.RichEditor: a
// toolbar of format actions, an editor that grows with its text and
// sends on Enter, and the sent messages shown in a DocView. Primary+B,
// Primary+I, Primary+K and the other format keys work in the editor;
// Shift+Enter starts a new paragraph, and Markdown such as **bold** or
// "- " is formatted as it is typed. Primary+F finds and replaces in the
// message. Misspelled words are underlined when a Hunspell dictionary is
// found: the installed en_US, or the .aff and .dic files -dict names.
// -gpu draws with the graphics card, where that works.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/spell"
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/spellcheck"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	dict := flag.String("dict", "", "Hunspell dictionary, such as folder/en_US.dic (default: the installed en_US)")
	useCard := flag.Bool("gpu", false, "draw with the graphics card, where that works")
	flag.Parse()
	var card *gpu.Renderer // nil: the CPU draws
	if *useCard {
		card = gpu.New(gpu.Options{})
	}
	d, err := openDict(*dict)
	if err != nil {
		log.Printf("no spell checking: %v", err)
	}
	err = widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Composer", Width: 560, Height: 480, Renderer: card},
	}, func(r *widget.Root) widget.Widget { return build(r, d) })
	if err != nil {
		log.Fatal(err)
	}
}

// build makes the window's content, with d, if not nil, to check the
// spelling.
func build(r *widget.Root, d *spell.Dictionary) widget.Widget {
	v := newView()
	if d != nil {
		v.checkSpelling(d)
	}
	r.Post(v.editor.Focus) // once it is in the window
	return v.root
}

// openDict opens a dictionary by the name of its .dic file, or the
// installed one for US English.
func openDict(dic string) (*spell.Dictionary, error) {
	if dic == "" {
		return spell.OpenLang("en_US")
	}
	return spell.Open(strings.TrimSuffix(dic, ".dic")+".aff", dic)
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
		widget.Row(widget.Grow(widget.NewFindBar(ed, nil), 1), send),
	)
	return v
}

// checkSpelling underlines misspelled words and puts suggestions in the
// editor's menu.
func (v *view) checkSpelling(d *spell.Dictionary) {
	c := spellcheck.New(d)
	v.editor.SetStyler(c)
	v.editor.ContextMenu = func() []*widget.MenuItem {
		return append(c.MenuFor(v.editor, nil), v.editor.EditMenu()...)
	}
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
