package widget_test

import (
	"fmt"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radui/widget"
)

// A file manager's details view: folders open in place in the Name
// column, sorting sorts each folder's entries, and the user can drag
// headers to put the columns in another order.
func ExampleTreeTable() {
	type entry struct {
		name string
		size int
		kids []*entry
	}
	root := &entry{name: "src", kids: []*entry{
		{name: "main.go", size: 900},
		{name: "util", kids: []*entry{{name: "io.go", size: 300}}},
	}}
	tt := widget.NewTreeTable(
		[]widget.TableColumn{{Title: "Name", NoHide: true}, {Title: "Size", Width: 90}},
		[]*entry{root},
		func(e *entry) []*entry { return e.kids },
		func(e *entry, col int) string {
			if col == 1 && e.kids == nil {
				return fmt.Sprint(e.size, " B")
			}
			if col == 1 {
				return "--" // a folder
			}
			return e.name
		})
	tt.ReorderColumns = true
	tt.ColumnMenu = true
	tt.Tree().HasChildren = func(e *entry) bool { return e.kids != nil }
	tt.OnSort = func(col int, asc bool) {
		var sortAll func(es []*entry)
		sortAll = func(es []*entry) {
			slices.SortFunc(es, func(a, b *entry) int {
				d := a.size - b.size
				if col == 0 {
					d = strings.Compare(a.name, b.name)
				}
				if !asc {
					d = -d
				}
				return d
			})
			for _, e := range es {
				sortAll(e.kids)
			}
		}
		sortAll(root.kids)
		tt.Refresh()
	}
	tt.Tree().SetExpanded(root, true)
	for i := range tt.List().Count() {
		fmt.Println(tt.Tree().Node(i).name, tt.Cell(i, 1))
	}
	// Output:
	// src --
	// main.go 900 B
	// util --
}

// Column order is saved with the rest of a table's layout.
func ExampleTable_ColumnOrder() {
	t := widget.NewTable([]widget.TableColumn{{Title: "Name"}, {Title: "Size"}, {Title: "Kind"}}, 0,
		func(row, col int) string { return "" })
	t.ReorderColumns = true
	t.MoveColumn(0, 2) // as a drag of Name past Kind would
	fmt.Println(t.ColumnOrder())

	k := widget.NewStateKeeper(widget.SavedState{})
	k.Table("files", t)
	fmt.Println(k.State().Tables["files"].Order)
	// Output:
	// [1 2 0]
	// [1 2 0]
}
