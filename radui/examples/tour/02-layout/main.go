// Command 02-layout is the second program of the RadUI tour (docs/tour in
// radgo): the screen of a packing list, laid out, with nothing working yet.
//
//	go run ./radui/examples/tour/02-layout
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
func newView(*widget.Root) widget.Widget {
	name := widget.NewTextField("Something to pack")
	name.Label = "New item" // what a screen reader calls it
	add := widget.NewPrimaryButton("Add", nil)
	input := widget.Row(widget.Grow(name, 1), add)

	items := widget.Column(
		widget.NewCheckbox("Passport", nil),
		widget.NewCheckbox("Wool socks", nil),
		widget.NewCheckbox("Head torch", nil),
	)

	return widget.Column(
		widget.NewHeading("Packing list"),
		input,
		widget.Grow(items, 1),
		widget.NewLabel("Nothing to pack yet"),
	).WithPadding(widget.Pad(16))
}
