package widget_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radui/widget"
)

// A preferences window: each row holds a plain control wired to the
// app's settings as usual (here a struct; a settings store or a binding
// works the same way).
func ExampleNewSettingsView() {
	var prefs struct {
		ReopenLast bool
		FontSize   float64
		Theme      int
	}
	prefs.FontSize = 12

	reopen := widget.NewSwitch("", func(on bool) { prefs.ReopenLast = on })
	size := widget.NewSpinBox(6, 72, prefs.FontSize, 1, func(v float64) { prefs.FontSize = v })
	theme := widget.NewDropdown([]string{"System", "Light", "Dark"}, prefs.Theme, func(i int) { prefs.Theme = i })

	dark := widget.NewSettingsRow("Theme", "Light or dark colours, or follow the system.", theme)
	dark.Keywords = []string{"dark mode", "night"}

	v := widget.NewSettingsView()
	v.AddPage("General", nil,
		widget.NewSettingsSection("Startup",
			widget.NewSettingsRow("Open last project", "Reopen the project you had open when you quit.", reopen),
		),
	)
	v.AddPage("Appearance", nil,
		widget.NewSettingsSection("Colours", dark),
		widget.NewSettingsSection("Text", widget.NewSettingsRow("Font size", "", size)),
	)
	// win.SetContent(v), or put it in a Dialog.

	for _, p := range v.Pages() {
		fmt.Println(p.Title(), len(p.Sections()))
	}
	// Output:
	// General 1
	// Appearance 2
}

// The search shows a row when every word of the query is in its label,
// description, keywords, or section or page title.
func ExampleSettingsRow_Matches() {
	r := widget.NewSettingsRow("Theme", "Light or dark colours.", nil)
	r.Keywords = []string{"night"}
	fmt.Println(r.Matches("DARK"), r.Matches("night theme"), r.Matches("font"))
	// Output:
	// true true false
}
