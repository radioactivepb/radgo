package widget_test

import (
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radui/widget"
)

// A settings dropdown and a list read and set by value, with no
// parallel slices of labels and values.
func ExampleNewDropdownOf() {
	refresh := widget.NewDropdownOf([]widget.Choice[time.Duration]{
		{Label: "Every 15 minutes", Value: 15 * time.Minute},
		{Label: "Every hour", Value: time.Hour},
		{Label: "Every day", Value: 24 * time.Hour},
	}, time.Hour, func(d time.Duration) { fmt.Println("refresh every", d) })
	d, _ := refresh.SelectedItem()
	fmt.Println(refresh.Text(), d)

	refresh.SelectItem(24 * time.Hour) // does not call OnChange
	d, _ = refresh.SelectedItem()
	fmt.Println(refresh.Text(), d)

	type feed struct{ Title, URL string }
	feeds := widget.NewListOf([]feed{
		{"Go blog", "https://go.dev/blog/feed.atom"},
		{"Radon", "https://radon.win/feed.xml"},
	}, func(f feed) string { return f.Title })
	feeds.OnActivate = func(f feed) { fmt.Println("open", f.URL) }
	feeds.SelectItem(feed{"Radon", "https://radon.win/feed.xml"})
	f, _ := feeds.SelectedItem()
	fmt.Println(f.Title)
	// Output:
	// Every hour 1h0m0s
	// Every day 24h0m0s
	// Radon
}
