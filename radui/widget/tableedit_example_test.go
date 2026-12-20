package widget_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radui/widget"
)

// A table whose names can be edited in place: double-click a name, or
// press Enter or F2, type and press Enter or Tab. The Size column is
// read-only, and an empty name is rejected, which keeps the editor open.
func ExampleTable_OnEdit() {
	names := []string{"report.pdf", "notes.txt"}
	sizes := []string{"120 KB", "2 KB"}
	t := widget.NewTable([]widget.TableColumn{
		{Title: "Name"},
		{Title: "Size", ReadOnly: true},
	}, len(names), func(row, col int) string {
		if col == 0 {
			return names[row]
		}
		return sizes[row]
	})
	t.OnEdit = func(row, col int, text string) bool {
		if strings.TrimSpace(text) == "" {
			return false
		}
		names[row] = text
		return true
	}
	// The app's own Rename item opens the editor too.
	rename := &widget.MenuItem{Label: "Rename", Action: func() {
		t.EditCell(t.List().SelectedIndex(), 0)
	}}
	fmt.Println(rename.Label)
	// Output: Rename
}
