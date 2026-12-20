package tray_test

import (
	"context"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/sys/tray"
)

// A tray icon with a menu: a plain item, a checkbox, a radio group in a
// submenu and Quit.
func Example() {
	quit := make(chan struct{})
	t, err := tray.New(context.Background(), &tray.Options{
		ID:         "org.example.App",
		Title:      "Example",
		Icon:       "applications-internet",
		Tooltip:    "Example is running",
		OnActivate: func() { fmt.Println("show the main window") },
		Menu: []*tray.MenuItem{
			{Label: "_Open", OnClick: func() { fmt.Println("open") }},
			{Label: "Do not disturb", Check: tray.Checkbox, OnToggle: func(on bool) { fmt.Println("dnd:", on) }},
			{Label: "Quality", Submenu: []*tray.MenuItem{
				{Label: "Low", Check: tray.Radio},
				{Label: "High", Check: tray.Radio, Checked: true},
			}},
			{Separator: true},
			{Label: "_Quit", OnClick: func() { close(quit) }},
		},
	})
	if err == tray.ErrUnavailable {
		log.Print("no system tray; carry on without one")
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	defer t.Close()
	t.SetTooltip("3 new messages")
	t.SetStatus(tray.NeedsAttention)
	<-quit
}
