// Command 06-menus is the sixth program of the RadUI tour (docs/tour in
// radgo): its commands are Actions, shown in a menu bar, in a context menu
// and as buttons, each with one shortcut.
//
//	go run ./radui/examples/tour/06-menus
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

	// changed brings the status line and the commands up to date.
	var changed func()
	rows.Row = func(i int, reuse widget.Widget) widget.Widget {
		row, _ := reuse.(*itemRow)
		if row == nil {
			row = newItemRow(list, changed)
		}
		row.show(i)
		return row
	}

	add := func() {
		if list.Add(name.Text()) {
			name.SetText("")
			rows.InsertRows(len(list.Items)-1, 1)
			rows.ScrollToRow(len(list.Items) - 1)
			changed()
		}
		root.SetFocus(name) // ready for the next one
	}
	name.OnSubmit = func(string) { add() }
	addButton := widget.NewPrimaryButton("Add", add)

	// remove asks, then removes the selected item.
	remove := func() {
		i := rows.SelectedIndex()
		if i < 0 {
			return
		}
		root.Confirm("Remove item?", "Remove "+list.Items[i].Name+" from the list?", "Remove", "", func(yes bool) {
			if yes {
				list.Remove(i)
				rows.RemoveRows(i, 1)
				changed()
			}
		})
	}

	rename := func(i int) {
		root.Prompt("Rename item", "", list.Items[i].Name, "Rename", func(text string, ok bool) {
			if ok && list.Rename(i, text) {
				rows.RefreshRow(i)
			}
		})
	}
	rows.OnActivate = rename // a double click or Enter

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
			changed()
			return true
		})
		root.ShowDialog(d)
	}
	// Each command is written once, as an Action.
	renameItem := widget.NewAction("item.rename", "Rename", func() {
		if i := rows.SelectedIndex(); i >= 0 {
			rename(i)
		}
	})
	renameItem.SetShortcuts("F2")
	removeItem := widget.NewAction("item.remove", "Remove", remove)
	removeItem.SetShortcuts("Delete", "Backspace") // a Mac's delete key is Backspace
	clearPacked := widget.NewAction("list.removepacked", "Remove packed", removePacked)
	clearPacked.SetShortcuts("Primary+Shift+Delete")
	quit := widget.NewAction("app.quit", "Quit", root.Close)
	quit.SetShortcuts("Primary+Q")
	root.AddActions(renameItem, removeItem, clearPacked, quit)

	changed = func() {
		status.SetText(list.Summary())
		selected := rows.SelectedIndex() >= 0
		renameItem.SetEnabled(selected)
		removeItem.SetEnabled(selected)
		clearPacked.SetEnabled(list.Packed() > 0)
	}
	rows.OnSelect = changed
	// A right click on a row, or the Menu key, opens this.
	rows.ContextMenu = func() []*widget.MenuItem {
		return []*widget.MenuItem{renameItem.MenuItem(), removeItem.MenuItem()}
	}

	menus := widget.NewMenuBar().
		AddMenu("List", clearPacked.MenuItem(), widget.Sep(), quit.MenuItem()).
		AddMenu("Item", renameItem.MenuItem(), removeItem.MenuItem())

	changed()
	root.Post(func() { root.SetFocus(name) })
	body := widget.Column(
		widget.NewHeading("Packing list"),
		widget.Row(widget.Grow(name, 1), addButton),
		widget.Grow(rows, 1),
		widget.Row(
			widget.Grow(status, 1),
			clearPacked.Button(),
			removeItem.Button(),
		).WithAlign(widget.AlignCenter),
	).WithPadding(widget.Pad(16))
	return widget.Column(menus, widget.Grow(body, 1)).WithGap(0)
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
