// Command 03-state is the third program of the RadUI tour (docs/tour in
// radgo): the packing list works. The list is plain Go in package packing;
// the window shows it and changes it.
//
//	go run ./radui/examples/tour/03-state
package main

import (
	"context"
	"log"

	"git.radon.win/radon/radgo/radui/examples/tour/packing"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Packing", Width: 420, Height: 320},
	}, func(root *widget.Root) widget.Widget { return newView(root, &packing.List{}) })
	if err != nil {
		log.Fatal(err)
	}
}

// newView returns what the window shows: list, which it changes.
func newView(root *widget.Root, list *packing.List) widget.Widget {
	name := widget.NewTextField("Something to pack")
	name.Label = "New item" // what a screen reader calls it
	items := widget.Column()
	status := widget.NewLabel("")

	// refresh shows the list as it is now.
	var refresh func()
	refresh = func() {
		var rows []widget.Widget
		for i, it := range list.Items {
			box := widget.NewCheckbox(it.Name, func(on bool) {
				list.Items[i].Packed = on
				status.SetText(list.Summary())
			})
			box.SetChecked(it.Packed)
			rows = append(rows, box)
		}
		items.SetChildren(rows...)
		status.SetText(list.Summary())
	}

	add := func() {
		if list.Add(name.Text()) {
			name.SetText("")
			refresh()
		}
		root.SetFocus(name) // ready for the next one
	}
	name.OnSubmit = func(string) { add() }
	addButton := widget.NewPrimaryButton("Add", add)

	refresh()
	root.Post(func() { root.SetFocus(name) })
	return widget.Column(
		widget.NewHeading("Packing list"),
		widget.Row(widget.Grow(name, 1), addButton),
		widget.Grow(widget.NewScrollView(items), 1),
		status,
	).WithPadding(widget.Pad(16))
}
