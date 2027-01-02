package main

import (
	"fmt"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
)

func demoRows(g *gallery) widget.Widget {
	// A Spacer takes the room that is left over.
	top := widget.Row(widget.NewLabel("Start"), widget.NewSpacer(), widget.NewLabel("End"))

	// Grow shares the free room: this field gets all of it.
	field := widget.NewTextField("Grows")
	field.Grow = 1
	bottom := widget.Row(widget.NewLabel("Address"), field, widget.NewButton("Go", nil))

	column := widget.Column(top, widget.NewSeparator(), bottom)
	return widget.Padded(widget.Pad(8), column)
}

func demoWrap(g *gallery) widget.Widget {
	var buttons []widget.Widget
	for i := range 12 {
		buttons = append(buttons, widget.NewButton(fmt.Sprintf("Button %d", i+1), nil))
	}
	row := widget.Row(buttons...)
	row.Wrap = true
	return row
}

func demoGrid(g *gallery) widget.Widget {
	var cells []widget.Widget
	for _, s := range []string{"Name", "Size", "Changed", "notes.txt", "2 kB", "today", "plan.md", "14 kB", "Monday"} {
		cells = append(cells, widget.NewLabel(s))
	}
	grid := widget.NewGrid(3, cells...)
	grid.ColGrow = []float64{1} // the first column takes the spare width
	return grid
}

func demoStack(g *gallery) widget.Widget {
	button := widget.NewButton("Inbox", nil)
	button.Margin = widget.Insets{Top: 8, Right: 8}
	count := widget.NewCountBadge(3)
	count.AlignSelf = widget.AlignStart
	stack := widget.NewStack(button, widget.Row(widget.NewSpacer(), count))
	stack.AlignSelf = widget.AlignStart
	return stack
}

func demoCard(g *gallery) widget.Widget {
	buy := widget.NewPrimaryButton("Choose", func() { g.say("Chosen") })
	buy.AlignSelf = widget.AlignStart
	body := widget.Column(widget.NewParagraph("Ten projects and room for the whole team."), buy)
	card := widget.NewCard("Team", "For small groups", body)
	card.MaxW = 320
	card.AlignSelf = widget.AlignStart
	return card
}

func demoExpander(g *gallery) widget.Widget {
	more := widget.Column(
		widget.NewCheckbox("Show hidden files", nil),
		widget.NewCheckbox("Follow links", nil),
	)
	x := widget.NewExpander("Advanced", more)
	x.SetTrailing(widget.NewBadge("2"))
	return x
}

func demoSettingsRows(g *gallery) widget.Widget {
	return widget.NewSettingsSection("Startup",
		widget.NewSettingsRow("Open at login", "Start when you sign in.", widget.NewSwitch("", nil)),
		widget.NewSettingsRow("Language", "", widget.NewDropdown([]string{"English", "Deutsch"}, 0, nil)),
		widget.NewSettingsRow("Cache", "220 MB of pictures.",
			widget.NewButton("Clear", func() { g.say("Cleared") })),
	)
}

func demoSettingsView(g *gallery) widget.Widget {
	settings := widget.NewSettingsView()
	settings.AddPage("General", icon.Settings, widget.NewSettingsSection("Files",
		widget.NewSettingsRow("Autosave", "Save while you type.", widget.NewSwitch("", nil)),
		widget.NewSettingsRow("Keep versions", "", widget.NewSpinBox(0, 50, 10, 1, nil)),
	))
	settings.AddPage("Privacy", icon.Lock, widget.NewSettingsSection("History",
		widget.NewSettingsRow("Remember recent files", "", widget.NewSwitch("", nil)),
	))
	settings.MinH, settings.MaxH = 240, 240
	return settings
}

func demoSplit(g *gallery) widget.Widget {
	left := widget.NewTextArea()
	left.SetText("Left")
	right := widget.NewTextArea()
	right.SetText("Right")
	split := widget.NewSplitView(widget.Horizontal, left, right)
	split.Ratio = 0.35
	split.MinFirst, split.MinSecond = 80, 80
	split.OnChange = func(r float64) { g.say(fmt.Sprintf("Left has %.0f%%", r*100)) }
	split.MinH, split.MaxH = 120, 120
	return split
}

func demoPanes(g *gallery) widget.Widget {
	area := func(text string) widget.Widget {
		a := widget.NewTextArea()
		a.SetText(text)
		return a
	}
	panes := widget.NewPanes(widget.Horizontal,
		widget.Pane{Widget: area("Folders"), Size: 110, Min: 60, Collapsible: true},
		widget.Pane{Widget: area("Messages"), Fill: true, Min: 80},
		widget.Pane{Widget: area("Details"), Size: 110, Min: 60, Collapsible: true},
	)
	panes.MinH, panes.MaxH = 120, 120
	return panes
}

func demoScroll(g *gallery) widget.Widget {
	list := widget.Column()
	for i := range 30 {
		list.Add(widget.NewLabel(fmt.Sprintf("Line %d", i+1)))
	}
	scroll := widget.NewScrollView(list)
	scroll.MinH, scroll.MaxH = 120, 120
	return scroll
}
