package widget_test

import (
	"errors"
	"fmt"
	"strings"

	"git.radon.win/radon/radui-go/v2/widget"
)

// A form checked as a whole: ValidateAll shows every field's message
// and returns the first error, so a confirm button can refuse to go on.
// A FieldWarning shows but lets the form pass.
func ExampleValidateAll() {
	name := widget.NewTextField("Report")
	name.Validate = func(s string) error {
		if strings.TrimSpace(s) == "" {
			return errors.New("Enter a name")
		}
		return nil
	}
	copies := widget.NewSpinBox(1, 99, 1, 1, nil)
	copies.Validate = func(v float64) error {
		if v > 10 {
			return widget.FieldWarning("That is a lot of paper")
		}
		return nil
	}
	form := widget.Form("Name", name, "Copies", copies)

	fmt.Println(widget.ValidateAll(form))
	name.SetText("Q3 summary")
	copies.SetValue(20)
	fmt.Println(widget.ValidateAll(form), "/", copies.Err())
	// Output:
	// Enter a name
	// <nil> / That is a lot of paper
}

// An error only the app can know, such as a name the server says is
// taken, shown with SetError. It stays until the text changes, when
// Validate runs again and replaces it.
func ExampleTextField_SetError() {
	user := widget.NewTextField("User name")
	user.Validate = func(s string) error {
		if s == "" {
			return errors.New("Enter a user name")
		}
		return nil
	}
	user.SetText("josh")
	user.SetError(errors.New("That name is taken")) // from the server
	fmt.Println(user.Valid(), user.Err())
	user.SetText("josh2") // the user edits the name
	fmt.Println(user.Valid(), user.Err())
	// Output:
	// false That name is taken
	// true <nil>
}

// A dialog whose confirm button stays open, with the focus on the first
// bad field, until every value is valid.
func ExampleDropdown_Check() {
	var root *widget.Root // the window's root
	size := widget.NewDropdown([]string{"Choose…", "A4", "Letter"}, 0, nil)
	size.Validate = func(i int) error {
		if i <= 0 {
			return errors.New("Choose a paper size")
		}
		return nil
	}
	title := widget.NewTextField("")
	d := widget.NewDialog("Print", widget.Form("Title", title, "Paper", size))
	d.AddCancelButton("", nil)
	d.AddButton("Print", widget.ButtonPrimary, func() bool {
		return widget.ValidateAll(d) == nil // Check on every field, size included
	})
	_ = func() { root.ShowDialog(d) }
}
