// Command qa2ui is the radui-go helper of the v2.0.0 smoke kit
// (testing/v2.0.0-smoke-tests.md): CommandPalette (#118), TabBar drag
// reorder (#117) and SpinBox locale formatting (#123) in a real window.
//
// The runners copy this file into the radui-go checkout under test, build
// it into the work folder's bin and delete the copy at once. It uses only
// radui's public API. Every change of the status line is also printed to
// stdout as "status: ...", so the runners can check what was clicked.
package main

import (
	"fmt"
	"log"
	"strconv"

	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/window"
)

func main() {
	app := window.NewApp()
	w, err := app.NewWindow(window.Options{Title: "qa2", AppID: "win.radon.radui.qa2", Width: 760, Height: 460})
	if err != nil {
		log.Fatal(err)
	}
	th, err := widget.NewTheme(widget.Light)
	if err != nil {
		log.Fatal(err)
	}
	root := widget.NewRoot(w, th)

	status := widget.NewLabel("Ready")
	say := func(s string) {
		status.SetText(s)
		fmt.Println("status:", s)
	}

	cmds := []widget.Command{
		{Title: "File: New", Shortcut: "Primary+N", Run: func() { say("ran File: New") }},
		{Title: "File: Open", Shortcut: "Primary+O", Run: func() { say("ran File: Open") }},
		{Title: "File: Save", Shortcut: "Primary+S", Run: func() { say("ran File: Save") }},
		{Title: "View: Zoom In", Shortcut: "Primary+Plus", Run: func() { say("ran View: Zoom In") }},
		{Title: "View: Zoom Out", Shortcut: "Primary+Minus", Run: func() { say("ran View: Zoom Out") }},
		{Title: "Disabled command", Disabled: true, Run: func() { say("BUG: ran a disabled command") }},
		{Title: "Öffnen (non-ASCII)", Run: func() { say("ran Öffnen") }},
	}
	pal := widget.NewCommandPalette(cmds)
	pal.OnClose = func() { say("palette closed") }
	open := widget.NewButton("Command palette", func() { root.ShowCommandPalette(pal) })

	names := []string{"one.txt", "two.txt", "three.txt", "four.txt", "five.txt", "six.txt", "seven.txt", "eight.txt"}
	tabs := widget.NewTabBar()
	for _, n := range names {
		tabs.Add(n)
	}
	tabs.Reorderable = true
	tabs.OnReorder = func(from, to int) {
		n := names[from]
		names = append(names[:from], names[from+1:]...)
		names = append(names[:to], append([]string{n}, names[to:]...)...)
		say("tabs: " + names[0] + ", " + names[1] + ", " + names[2] + ", " + names[3] + ", " + names[4] + " ... (moved " + n + " to place " + strconv.Itoa(to+1) + ")")
	}
	tabs.OnClose = func(i int) { say("close requested for tab " + strconv.Itoa(i+1)) }

	spin := func(loc string) widget.Widget {
		s := widget.NewSpinBox(-10000000, 10000000, 1234567.89, 1, func(v float64) { say("spin " + loc + " changed to " + strconv.FormatFloat(v, 'f', 2, 64)) })
		s.Decimals = 2
		s.LocaleFormat = true
		s.Locale = loc
		s.Label = loc
		// NewSpinBox rounded the value with Decimals at 0 (1234568):
		// set it again now that Decimals is 2 (W7C, 2.0 Windows rerun).
		s.SetValue(1234567.89)
		return widget.Row(widget.NewLabel(loc), s).WithGap(8)
	}

	root.SetContent(widget.Column(
		open,
		widget.NewLabel("Tabs (drag to reorder, Escape cancels, Ctrl+Shift+PageUp/PageDown moves):"),
		tabs,
		widget.NewLabel("SpinBox, LocaleFormat on:"),
		spin("en-US"), spin("de-DE"), spin("fr-FR"), spin("en-IN"), spin("ar-EG"),
		status,
	).WithPadding(widget.Pad(16)).WithGap(10))

	if err := widget.Run(app, root); err != nil {
		log.Fatal(err)
	}
}
