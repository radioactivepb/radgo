// Command 05-dialogs is the fifth program of the RadUI tour (docs/tour in
// radgo): it asks before it removes, renames in a prompt, and clears the
// packed items from a dialog of its own.
//
//	go run ./radui/examples/tour/05-dialogs
package main

import (
	"context"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radui/examples/tour/packing"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Packing", Width: 480, Height: 360},
	}, func(root *widget.Root) widget.Widget { return newView(root, &packing.List{}) })
	if err != nil {
		log.Fatal(err)
	}
}

// newView returns what the window shows: list, which it changes.
func newView(root *widget.Root, list *packing.List) widget.Widget {
	name := widget.NewTextField("Something to pack")
	name.Label = "New item" // what a screen reader calls it
	status := widget.NewLabel("")

	rows := widget.NewList(len(list.Items), nil)
	rows.Label = "Items"
	rows.Row = func(i int, reuse widget.Widget) widget.Widget {
		row, _ := reuse.(*itemRow)
		if row == nil {
			row = newItemRow(list, func() { status.SetText(list.Summary()) })
		}
		row.show(i)
		return row
	}

	add := func() {
		if list.Add(name.Text()) {
			name.SetText("")
			rows.InsertRows(len(list.Items)-1, 1)
			rows.ScrollToRow(len(list.Items) - 1)
			status.SetText(list.Summary())
		}
		root.SetFocus(name) // ready for the next one
	}
	name.OnSubmit = func(string) { add() }
	addButton := widget.NewPrimaryButton("Add", add)

	// remove asks, then removes the selected item.
	remove := func() {
		i := rows.SelectedIndex()
		if i < 0 {
			root.Alert("Nothing selected", "Click an item's name, then Remove.", nil)
			return
		}
		root.Confirm("Remove item?", "Remove "+list.Items[i].Name+" from the list?", "Remove", "", func(yes bool) {
			if yes {
				list.Remove(i)
				rows.RemoveRows(i, 1)
				status.SetText(list.Summary())
			}
		})
	}

	// A double click or Enter on a row renames it.
	rows.OnActivate = func(i int) {
		root.Prompt("Rename item", "", list.Items[i].Name, "Rename", func(text string, ok bool) {
			if ok && list.Rename(i, text) {
				rows.RefreshRow(i)
			}
		})
	}

	removePacked := func() {
		n := list.Packed()
		if n == 0 {
			return
		}
		d := widget.NewDialog("Remove packed items?",
			widget.NewParagraph(fmt.Sprintf("%d packed items leave the list.", n)))
		d.AddCancelButton("", nil)
		d.AddButton("Remove", widget.ButtonDanger, func() bool {
			list.RemovePacked()
			rows.SetSelected(nil)
			rows.SetCount(len(list.Items))
			rows.Refresh()
			status.SetText(list.Summary())
			return true
		})
		root.ShowDialog(d)
	}
	// Delete removes the selected item, unless the field used the key.
	root.OnKey = func(e *widget.KeyEvent) bool {
		// A Mac's delete key is Backspace.
		del := e.Key == window.KeyDelete || e.Key == window.KeyBackspace
		if !e.Pressed || !del || root.Focus() != widget.Widget(rows) {
			return false
		}
		remove()
		return true
	}

	status.SetText(list.Summary())
	root.Post(func() { root.SetFocus(name) })
	return widget.Column(
		widget.NewHeading("Packing list"),
		widget.Row(widget.Grow(name, 1), addButton),
		widget.Grow(rows, 1),
		widget.Row(
			widget.Grow(status, 1),
			widget.NewButton("Remove packed", removePacked),
			widget.NewButton("Remove", remove),
		).WithAlign(widget.AlignCenter),
	).WithPadding(widget.Pad(16))
}

// itemRow is one row of the list: a box to tick and the item's name. The
// list keeps as many as it shows and points them at other items as it
// scrolls.
type itemRow struct {
	*widget.Flex
	list *packing.List
	i    int
	box  *widget.Checkbox
	name *widget.Label
}

func newItemRow(list *packing.List, changed func()) *itemRow {
	r := &itemRow{list: list, name: widget.NewLabel("")}
	r.box = widget.NewCheckbox("", func(on bool) {
		r.list.Items[r.i].Packed = on
		changed()
	})
	r.Flex = widget.Row(r.box, widget.Grow(r.name, 1)).WithAlign(widget.AlignCenter).
		WithPadding(widget.Insets{Left: 8, Right: 8})
	return r
}

// show points the row at item i.
func (r *itemRow) show(i int) {
	it := r.list.Items[i]
	r.i = i
	r.name.SetText(it.Name)
	r.box.SetLabel("Packed: " + it.Name)
	r.box.SetChecked(it.Packed)
}
