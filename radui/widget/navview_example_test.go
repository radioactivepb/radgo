package widget_test

import (
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radui/widget"
)

// A podcast player's shell: destinations grouped under a section, an
// unread count on one, and the saved destination shown at start.
func ExampleNewNavView() {
	nav := widget.NewNavView().
		AddItem(nil, "Listen Now", widget.NewLabel("listen")).
		AddSection("Library").
		AddItem(nil, "Shows", widget.NewLabel("shows")).
		AddItem(nil, "Downloads", widget.NewLabel("downloads"))
	nav.SetBadge(2, "3")
	nav.Select(1) // the saved choice; OnChange is not called
	nav.OnChange = func(i int) {
		// save i as the destination to open next time
	}
	fmt.Println(nav.Len(), nav.ItemLabel(nav.Selected()), nav.Badge(2))
	// Output: 3 Shows 3
}

// A settings window drills down from a category to its details; the
// back button and the back key (Command+[ on macOS, Alt+Left
// elsewhere) return.
func ExampleNewPageStack() {
	stack := widget.NewPageStack("Settings", widget.NewLabel("categories"))
	stack.Push("Network", widget.NewLabel("network settings"))
	fmt.Println(stack.Len(), stack.Title(stack.Len()-1))
	stack.Pop()
	fmt.Println(stack.Len(), stack.Title(0))
	// Output:
	// 2 Network
	// 1 Settings
}

// A first-run setup: a name page that must be filled in, an optional
// page that only some answers reach, and a summary filled on entry.
func ExampleNewWizard() {
	name := widget.NewTextField("Your name")
	name.Validate = func(s string) error {
		if s == "" {
			return errors.New("Enter a name")
		}
		return nil
	}
	sync := widget.NewCheckbox("Sync settings", nil)
	summary := widget.NewParagraph("")
	w := widget.NewWizard(
		widget.WizardPage{Title: "You", Content: name, Next: func() int {
			if sync.Checked() {
				return 1
			}
			return 2
		}},
		widget.WizardPage{Title: "Sync", Content: sync},
		widget.WizardPage{Title: "Summary", Content: summary, OnEnter: func() {
			summary.SetText("Hello, " + name.Text())
		}},
	)
	w.OnFinish = func() { /* save the settings */ }
	// root.ShowWizard("Welcome", w), or use w as a window's content.
	fmt.Println(w.Steps())
	// Output: [0 2]
}
