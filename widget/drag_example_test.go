package widget_test

import (
	"fmt"
	"path/filepath"
	"slices"

	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/window"
)

// A music player: tracks from the library are dragged into a playlist,
// where they are copied in at the gap they are dropped in; the
// playlist reorders its own tracks by dragging. Dragged out of the
// window, the tracks go to other applications as files.
func ExampleDrag() {
	library := []string{"/music/a.flac", "/music/b.flac", "/music/c.flac"}
	var playlist []string

	lib := widget.NewList(len(library), func(i int) string { return filepath.Base(library[i]) })
	lib.Multi = true
	lib.OnDragStart = func(rows []int) *widget.Drag {
		var paths []string
		for _, i := range rows {
			paths = append(paths, library[i])
		}
		// Items for the playlist, Files for a file manager.
		return &widget.Drag{Items: paths, Files: paths}
	}

	pl := widget.NewList(0, func(i int) string { return filepath.Base(playlist[i]) })
	pl.Reorderable = true // its own rows move (OnMove)
	pl.OnMove = func(rows []int, to int) { widget.MoveRows(playlist, rows, to) }
	pl.OnDragOver = func(d *widget.Drag, at widget.DropAt) window.DragAction {
		if _, ok := d.Items.([]string); ok && !at.On {
			return window.DragCopy // between tracks; the library keeps its tracks
		}
		return window.DragNone
	}
	pl.OnDrop = func(d *widget.Drag, at widget.DropAt, _ window.DragAction) {
		playlist = slices.Insert(playlist, at.Index, d.Items.([]string)...)
		pl.SetCount(len(playlist))
	}

	// What a drop of two library tracks into the empty playlist does:
	pl.OnDrop(&widget.Drag{Items: []string{library[0], library[2]}}, widget.DropAt{Index: 0}, window.DragCopy)
	fmt.Println(playlist)
	// Output: [/music/a.flac /music/c.flac]
}

// A notes app: notes are dragged onto a notebook in a Tree, or between
// rows to file them at that place. DropPlace turns the drop position
// into the notebook and the index among its children.
func ExampleTree_DropPlace() {
	children := map[string][]string{"Work": {"Plan", "Ideas"}, "Home": {"Shopping"}}
	tree := widget.NewTree([]string{"Work", "Home"},
		func(n string) []string { return children[n] },
		func(n string) string { return n })
	tree.SetExpanded("Work", true) // rows: Work, Plan, Ideas, Home
	tree.OnDragOver = func(d *widget.Drag, at widget.DropAt) window.DragAction {
		if at.On && len(children[tree.Node(at.Index)]) == 0 {
			return window.DragNone // onto a note: no
		}
		return window.DragMove
	}
	for _, at := range []widget.DropAt{{Index: 2}, {Index: 3, On: true}, {Index: 4}} {
		parent, top, i := tree.DropPlace(at)
		fmt.Printf("%+v: parent %q top %v index %d\n", at, parent, top, i)
	}
	// Output:
	// {Index:2 On:false}: parent "Work" top false index 1
	// {Index:3 On:true}: parent "Home" top false index -1
	// {Index:4 On:false}: parent "" top true index 2
}
