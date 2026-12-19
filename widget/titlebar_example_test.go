package widget_test

import (
	"context"
	"log"

	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/window"
)

// A notes app with its own title bar: the app's name, a search field in
// the middle and, on Windows and Linux, the window buttons at the right
// end. Dragging the name or the empty space moves the window.
func ExampleTitleBar() {
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Notes", Width: 800, Height: 500, CustomTitleBar: true},
	}, func(root *widget.Root) widget.Widget {
		search := widget.NewSearchField("Search notes", func(q string) {})
		search.MaxW = 320
		bar := widget.NewTitleBar(widget.NewLabel("Notes"), widget.NewSpacer(), search, widget.NewSpacer())
		body := widget.NewTextArea()
		body.Grow = 1
		return widget.Column(bar, body)
	})
	if err != nil {
		log.Print(err) // no display, or no UI font
	}
}
