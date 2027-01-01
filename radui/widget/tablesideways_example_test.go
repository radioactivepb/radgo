package widget_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radui/widget"
)

// The columns of a CSV file, each wide enough to read, in a table that
// scrolls sideways where they do not fit.
func ExampleTable_ScrollToColumn() {
	var cols []widget.TableColumn
	for i := range 40 {
		cols = append(cols, widget.TableColumn{Title: fmt.Sprint("Field ", i+1), Width: 120})
	}
	table := widget.NewTable(cols, 1000, func(row, col int) string { return fmt.Sprint(row * col) })
	table.ScrollSideways = true

	table.ScrollToColumn(25) // such as the column of a search result
	table.List().Select(100)
}
