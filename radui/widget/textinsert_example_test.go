package widget_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radui/widget"
)

// A symbol button inserts a character at the caret of a text area, as
// one undo step. InsertText reports whether the text went in: here the
// second insert would pass the max length, so nothing of it goes in.
func ExampleInsertText() {
	area := widget.NewTextArea()
	area.SetText("Price: 10")
	area.SetMaxLength(11)
	area.Select(7, 7) // before the 10

	fmt.Println(widget.InsertText(area, "€"), area.Text())
	fmt.Println(widget.InsertText(area, "≈ "), area.Text())
	// Output:
	// true Price: €10
	// false Price: €10
}

// A launcher grid opens an item on a single click, without selecting
// it, and shows the name of the item under the pointer in a status bar.
func ExampleGridView_clickActivates() {
	apps := []string{"Files", "Mail", "Music", "Terminal"}
	status := widget.NewLabel("")
	grid := widget.NewGridView(len(apps), func(i int) string { return apps[i] })
	grid.ClickActivates = true
	grid.OnActivate = func(i int) { fmt.Println("launch", apps[i]) }
	grid.OnHover = func(i int) {
		if i < 0 {
			status.SetText("")
			return
		}
		status.SetText(apps[i])
	}
	grid.OnActivate(grid.CursorTile()) // as a click on the first tile would
	// Output: launch Files
}
