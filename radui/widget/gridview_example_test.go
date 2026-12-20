package widget_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
)

// A file manager's icon view: folders and files as icons over their
// names, several selectable, opened on a double click or Enter, with a
// context menu for the selection.
func ExampleNewGridView() {
	type entry struct {
		name string
		dir  bool
	}
	files := []entry{{"Documents", true}, {"Music", true}, {"notes.txt", false}, {"todo.md", false}}
	grid := widget.NewGridView(len(files), func(i int) string { return files[i].name })
	grid.Icon = func(i int) widget.Icon {
		if files[i].dir {
			return icon.Folder
		}
		return icon.File
	}
	grid.Multi = true
	grid.OnActivate = func(i int) { fmt.Println("open", files[i].name) }
	grid.ContextMenu = func() []*widget.MenuItem {
		sel := grid.Selected()
		return []*widget.MenuItem{{Label: fmt.Sprintf("Delete %d items", len(sel)), Disabled: len(sel) == 0}}
	}
	grid.Select(2)
	fmt.Println(grid.Selected(), grid.SelectedIndex())
	// Output: [2] 2
}

// A photo gallery: each tile is an AsyncImage that loads its thumbnail
// off the UI goroutine. Only the tiles on screen are built, and a tile
// that scrolls away is handed back as reuse for another photo.
func ExampleGridView_Tile() {
	photos := []string{"/photos/1.jpg", "/photos/2.jpg", "/photos/3.jpg"}
	grid := widget.NewGridView(len(photos), nil)
	grid.TileWidth, grid.TileHeight = 160, 120
	grid.Tile = func(i int, reuse widget.Widget) widget.Widget {
		if img, ok := reuse.(*widget.AsyncImage); ok {
			img.SetSource(photos[i])
			return img
		}
		return widget.NewAsyncImage(photos[i])
	}
	grid.SetPlaceholder(widget.NewLabel("No photos yet"))
	_ = grid
}

// A photo manager's albums, renamed in place with F2, a slow second
// click on the selected album, or a Rename menu item that calls
// BeginEdit. Typing an album's first letters selects it.
func ExampleGridView_BeginEdit() {
	albums := []string{"Beach 2026", "Birthday", "Garden"}
	grid := widget.NewGridView(len(albums), func(i int) string { return albums[i] })
	grid.Icon = func(int) widget.Icon { return icon.Folder }
	grid.OnRename = func(i int, name string) {
		if strings.TrimSpace(name) == "" {
			return // reject: the album keeps its old name
		}
		albums[i] = name
		grid.Refresh()
	}
	grid.ContextMenu = func() []*widget.MenuItem {
		return []*widget.MenuItem{{Label: "Rename", Action: func() { grid.BeginEdit(grid.SelectedIndex()) }}}
	}
	_ = grid
}
