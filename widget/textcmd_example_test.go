package widget_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/v2/widget"
)

// A Markdown toolbar's Bold button: the same command bolds the
// selection and, pressed again, takes the markers off.
func ExampleTextArea_WrapSelection() {
	a := widget.NewTextArea()
	a.SetText("Hello world")
	a.Select(6, 11)
	a.WrapSelection("**", "**", "bold")
	fmt.Println(a.Text())
	a.WrapSelection("**", "**", "bold")
	fmt.Println(a.Text())
	// Output:
	// Hello **world**
	// Hello world
}

// A List button over two selected lines, pressed twice.
func ExampleTextArea_ToggleLinePrefix() {
	a := widget.NewTextArea()
	a.SetText("milk\neggs")
	a.SelectAll()
	a.ToggleLinePrefix("- ")
	fmt.Printf("%q\n", a.Text())
	a.SelectAll()
	a.ToggleLinePrefix("- ")
	fmt.Printf("%q\n", a.Text())
	// Output:
	// "- milk\n- eggs"
	// "milk\neggs"
}

// An editor beside its preview, kept scrolled to the same place.
func ExampleNewScrollSync() {
	editor := widget.NewTextArea()
	preview := widget.NewMarkdownView("")
	scroll := widget.NewScrollView(widget.Padded(widget.PadXY(24, 16), preview))
	editor.OnChange = preview.SetMarkdown // an app may wait for a pause
	sync := widget.NewScrollSync(editor, preview, scroll)
	showPreview := true
	sync.Enabled = func() bool { return showPreview }
	_ = widget.NewSplitView(widget.Horizontal, editor, scroll)
}
