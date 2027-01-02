package widget_test

import (
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radui/widget"
)

// A settings window with its sections at the side.
func ExampleTabs_side() {
	tabs := widget.NewTabs().
		AddTab("General", widget.NewLabel("…")).
		AddTab("Keyboard", widget.NewLabel("…"))
	tabs.Side = widget.TabsStart // at the left, or the right in Arabic
	fmt.Println(tabs.Len())
	// Output: 2
}

// An expiry date, typed or picked, no earlier than a day given.
func ExampleNewDateField() {
	expires := widget.NewDateField(time.Time{}, func(day time.Time) {
		fmt.Println("expires", day.Format("2006-01-02"))
	})
	expires.Calendar().Min = time.Date(2027, 1, 1, 0, 0, 0, 0, time.Local)
	expires.Validate = func(day time.Time) error {
		if day.IsZero() {
			return fmt.Errorf("a date is needed")
		}
		return nil
	}
	fmt.Println(widget.ValidateAll(expires))
	// Output: a date is needed
}

// A product in a card.
func ExampleNewCard() {
	card := widget.NewCard("Apples", "Sweet and crisp",
		widget.NewPrimaryButton("Add to basket", nil))
	fmt.Println(card.Title(), "/", card.Subtitle())
	// Output: Apples / Sweet and crisp
}

// An editor with a tab for each file, and "+" for a new one.
func ExampleNewDocTabs() {
	docs := widget.NewDocTabs()
	docs.OnNew = func() (string, widget.Widget) {
		return "Untitled", widget.NewTextArea()
	}
	docs.OnClose = func(i int) bool {
		return !docs.Bar().Modified(i) // or ask, then call docs.Remove
	}
	docs.Add("notes.md", widget.NewTextArea())
	docs.Add("todo.txt", widget.NewTextArea())
	docs.Select(1)
	fmt.Println(docs.Len(), docs.Selected())
	// Output: 2 1
}

// Two windows inside the app's window.
func ExampleNewDesk() {
	desk := widget.NewDesk()
	desk.Open("Levels", widget.NewProgressBar(0.6))
	notes := desk.Open("Notes", widget.NewTextArea())
	notes.OnClose = func() bool { return true }
	for _, w := range desk.Windows() { // from the back to the front
		fmt.Println(w.Title())
	}
	// Output:
	// Levels
	// Notes
}

// A form with a line of help under a field.
func ExampleHelp() {
	email := widget.NewTextField("you@example.com")
	form := widget.Form("Email", email, widget.Help("Only used to send your receipt."))
	fmt.Println(len(form.Children()))
	// Output: 4
}

// A download that says how far it is.
func ExampleProgressBar_percent() {
	bar := widget.NewProgressBar(0.4)
	bar.ShowPercent = true
	fmt.Println(bar.Value())
	// Output: 0.4
}
