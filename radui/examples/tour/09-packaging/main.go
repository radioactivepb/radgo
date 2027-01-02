// Command 09-packaging is the finished app of the RadUI tour (docs/tour in
// radgo): the packing list with an About box and a version, and beside it
// the build.go that packages it.
//
//	go run ./radui/examples/tour/09-packaging trip.txt
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"git.radon.win/radon/radgo/radlib/app/settings"
	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radui/examples/tour/packing"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// appID names the app to the desktop. build.go has the same.
const appID = "org.example.Packing"

// version is set by build.go.
var version = "dev"

// about is the text of the About box. Every program with a RadUI window
// has to credit the FreeType Project there or in its documentation.
const about = "A packing list made with RadUI.\n\n" +
	"Portions of this software are copyright © 2023 The FreeType Project (https://freetype.org). " +
	"All rights reserved."

// Prefs is what the app remembers between runs.
type Prefs struct {
	Appearance string `toml:"appearance"` // "system", "light" or "dark"
}

// defaultPrefs is what a first run starts with.
var defaultPrefs = Prefs{Appearance: "system"}

func main() {
	// In ~/.config/packing on Linux, and the like elsewhere.
	prefs, err := settings.Open(dirs.Default().AppID(appID, "packing"), defaultPrefs, nil)
	if prefs == nil {
		log.Fatal(err)
	}
	if err != nil {
		log.Print("settings: ", err) // prefs holds what could be read
	}
	defer prefs.Close()

	err = widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Packing", AppID: appID, Width: 480, Height: 360},
	}, func(root *widget.Root) widget.Widget { return newView(root, &packing.List{}, prefs, os.Args[1:]) })
	if err != nil {
		log.Print(err)
	}
}

// setBrand gives the theme the app's own accent colour. Light and dark
// both come from it.
func setBrand(root *widget.Root) {
	t := root.Theme()
	tk := t.Tokens()
	tk.Accent = gfx.RGB(0, 121, 107) // teal
	root.SetTheme(t.WithTokens(tk))
}

// setAppearance makes the window light, dark, or what the desktop is.
func setAppearance(root *widget.Root, appearance string) {
	switch appearance {
	case "light":
		root.SetFollowSystem(false)
		root.SetTheme(root.Theme().WithScheme(widget.Light))
	case "dark":
		root.SetFollowSystem(false)
		root.SetTheme(root.Theme().WithScheme(widget.Dark))
	default:
		root.SetFollowSystem(true)
	}
}

// newView returns what the window shows: list, which it changes. args may
// name the file to open; prefs holds the appearance.
func newView(root *widget.Root, list *packing.List, prefs *settings.Store[Prefs], args []string) widget.Widget {
	setBrand(root)
	setAppearance(root, prefs.Get().Appearance)

	name := widget.NewTextField("Something to pack")
	name.Label = "New item" // what a screen reader calls it
	status := widget.NewLabel("")

	rows := widget.NewList(len(list.Items), nil)
	rows.Label = "Items"

	// changed brings the status line and the commands up to date. edited
	// is changed after the user changed the list.
	var changed, edited func()
	rows.Row = func(i int, reuse widget.Widget) widget.Widget {
		row, _ := reuse.(*itemRow)
		if row == nil {
			row = newItemRow(list, func() { edited() })
		}
		row.show(i)
		return row
	}

	add := func() {
		if list.Add(name.Text()) {
			name.SetText("")
			rows.InsertRows(len(list.Items)-1, 1)
			rows.ScrollToRow(len(list.Items) - 1)
			edited()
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
				edited()
			}
		})
	}

	rename := func(i int) {
		root.Prompt("Rename item", "", list.Items[i].Name, "Rename", func(text string, ok bool) {
			if ok && list.Rename(i, text) {
				rows.RefreshRow(i)
				edited()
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
			edited()
			return true
		})
		root.ShowDialog(d)
	}
	// show puts another list in the window.
	show := func(l packing.List) {
		*list = l
		rows.SetSelected(nil)
		rows.SetCount(len(list.Items))
		rows.Refresh()
		changed()
	}
	doc := widget.NewDocumentController(root, &widget.DocumentOptions{
		AppName:  "Packing",
		SaveName: "trip.txt",
		New:      func() { show(packing.List{}) },
		Load: func(path string) error {
			l, err := load(path)
			if err == nil {
				show(l)
			}
			return err
		},
		Save: func(path string) error { return save(list, path) },
	})
	root.OnClose = doc.MayClose // asks about unsaved changes
	edited = func() {
		doc.SetModified(true)
		changed()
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
	files := doc.Actions() // New, Open, Save, Save As
	root.AddActions(files...)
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

	// One of the three is checked.
	var appearances []*widget.Action
	var viewItems []*widget.MenuItem
	for _, choice := range []struct{ value, label string }{
		{"system", "Follow the system"}, {"light", "Light"}, {"dark", "Dark"},
	} {
		a := widget.NewAction("view."+choice.value, choice.label, nil)
		a.SetCheckable(true)
		a.SetChecked(prefs.Get().Appearance == choice.value)
		a.OnRun = func() {
			for _, other := range appearances {
				other.SetChecked(other == a)
			}
			setAppearance(root, choice.value)
			if err := prefs.Update(func(p *Prefs) { p.Appearance = choice.value }); err != nil {
				root.Alert("Setting not saved", err.Error(), nil)
			}
		}
		appearances = append(appearances, a)
		viewItems = append(viewItems, a.MenuItem())
	}

	var fileItems []*widget.MenuItem
	for _, a := range files {
		fileItems = append(fileItems, a.MenuItem())
	}
	fileItems = append(fileItems, widget.Sep(), quit.MenuItem())
	aboutItem := &widget.MenuItem{Label: "About Packing", Role: window.MenuRoleAbout, Action: func() {
		root.Alert("Packing "+version, about, nil)
	}}

	menus := widget.NewMenuBar().
		AddMenu("File", fileItems...).
		AddMenu("List", clearPacked.MenuItem()).
		AddMenu("Item", renameItem.MenuItem(), removeItem.MenuItem()).
		AddMenu("View", viewItems...).
		AddMenu("Help", aboutItem)

	changed()
	doc.HandleArgs(args, ".")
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

// load reads the list in the file at path.
func load(path string) (packing.List, error) {
	f, err := os.Open(path)
	if err != nil {
		return packing.List{}, err
	}
	defer f.Close()
	return packing.Read(f)
}

// save writes list to path. The file keeps its old contents until all of
// the new ones are on disk.
func save(list *packing.List, path string) error {
	f, err := atomicfile.Create(path, nil)
	if err != nil {
		return err
	}
	defer f.Abort() // does nothing after Commit
	if err := list.Write(f); err != nil {
		return err
	}
	return f.Commit()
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
