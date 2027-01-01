package widget_test

import (
	"cmp"
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radui/widget"
)

// A table of files that sorts by name or size and filters as the user types
// in a search field. The selection stays on its files.
func ExampleTableOf() {
	type file struct {
		path string
		size int64
	}
	files := widget.NewTableOf([]widget.TableColumn{{Title: "Name"}, {Title: "Size", Width: 90}},
		func(f file) string { return f.path },
		func(f file, col int) string {
			if col == 0 {
				return f.path
			}
			return fmt.Sprintf("%.1f MB", float64(f.size)/1e6)
		})
	files.Compare = func(col int, a, b file) int {
		if col == 0 {
			return strings.Compare(a.path, b.path)
		}
		return cmp.Compare(a.size, b.size) // not by the text, where 9.1 MB comes after 12.0 MB
	}
	files.SetItems([]file{{"notes.txt", 100_000}, {"film.mp4", 12_000_000}, {"song.opus", 9_100_000}})

	search := widget.NewSearchField("Search", func(query string) {
		files.Filter = files.TextFilter(query)
		files.Refresh()
	})
	_ = widget.Column(search, widget.Grow(files, 1)) // the window's content

	files.List().Select(files.RowOf("song.opus"))
	files.SetSortColumn(1, false) // as two clicks on the Size header do
	for _, f := range files.Items() {
		fmt.Println(f.path)
	}
	selected, _ := files.SelectedItem()
	fmt.Println("selected:", selected.path, "on row", files.List().SelectedIndex())
	// Output:
	// film.mp4
	// song.opus
	// notes.txt
	// selected: song.opus on row 1
}
