package widget_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radui/widget"
)

// Photos grouped by month, each month under a header that stays at the
// top while its photos scroll, and collapsible.
func ExampleGridView_SetSections() {
	photos := []string{"jan-1", "jan-2", "feb-1", "feb-2", "feb-3", "mar-1"}
	months := []string{"January", "February", "March"}
	grid := widget.NewGridView(len(photos), func(i int) string { return photos[i] })
	grid.SectionTitle = func(s int) string { return months[s] }
	grid.Collapsible = true
	grid.OnSectionToggle = func(s int, collapsed bool) {
		fmt.Println(months[s], "collapsed:", collapsed)
	}
	grid.SetSections([]int{0, 2, 5}) // the first photo of each month

	fmt.Println(months[grid.SectionOf(3)])
	grid.ScrollToSection(2) // "jump to March"
	// Output: February
}

// A contact list with a pinned letter over each group: the letters are
// rows of the list's own model, marked as headers.
func ExampleList_SetSectionHeaders() {
	rows := []string{"A", "Ada", "Alan", "B", "Barbara", "C", "Claude"}
	var headers []int
	for i, r := range rows {
		if len(r) == 1 {
			headers = append(headers, i)
		}
	}
	list := widget.NewList(len(rows), func(i int) string { return rows[i] })
	list.SetSectionHeaders(headers)
	fmt.Println(list.SectionHeaders(), list.IsSectionHeader(3))
	// Output: [0 3 5] true
}
