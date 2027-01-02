// Command 01-window is the first program of the RadUI tour (docs/tour in
// radgo): a window with a title, a heading and a button.
//
//	go run ./radui/examples/tour/01-window
package main

import (
	"context"
	"log"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Packing", Width: 420, Height: 320},
	}, newView)
	if err != nil {
		log.Fatal(err)
	}
}

// newView returns what the window shows.
func newView(root *widget.Root) widget.Widget {
	return widget.Column(
		widget.NewHeading("Packing list"),
		widget.NewLabel("Nothing to pack yet"),
		widget.NewButton("Quit", root.Close),
	).WithPadding(widget.Pad(16)).WithAlign(widget.AlignStart)
}
