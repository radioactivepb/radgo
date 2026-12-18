package widget_test

import (
	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/widget"
)

// Form validation and a background task, told to screen readers: a
// refused field is marked invalid and the reason announced; a list is
// marked busy while it loads, and the result announced when it is done.
func ExampleRoot_Announce() {
	email := widget.NewTextField("Email")
	results := widget.NewList(0, nil)
	var root *widget.Root // the window's Root, showing email and results

	// On Save:
	if email.Text() == "" {
		email.SetAccessInvalid(true)
		root.Announce("Email is required", a11y.Assertive)
	}
	// When a search starts, and when its result is back on the UI
	// goroutine:
	results.SetAccessBusy(true)
	results.SetAccessBusy(false)
	root.Announce("3 results", a11y.Polite)
}
