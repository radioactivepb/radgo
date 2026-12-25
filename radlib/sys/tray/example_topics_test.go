package tray_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/tray"
)

// A menu with a checkbox, a separator and a submenu.
func ExampleMenuItem() {
	menu := []*tray.MenuItem{
		{Label: "_Open", OnClick: func() { fmt.Println("open") }},
		{Label: "Mute", Check: tray.Checkbox, OnToggle: func(on bool) { fmt.Println("mute:", on) }},
		{Separator: true},
		{Label: "Size", Submenu: []*tray.MenuItem{
			{Label: "Small", Check: tray.Radio, Checked: true},
			{Label: "Large", Check: tray.Radio},
		}},
	}
	t, err := tray.New(context.Background(), &tray.Options{ID: "org.example.App", Title: "Example", Icon: "dialog-information", Menu: menu})
	if err != nil {
		log.Print(err)
		return
	}
	defer t.Close()
}

// Change the icon and tooltip while the program runs.
func ExampleTray_SetStatus() {
	t, err := tray.New(context.Background(), &tray.Options{ID: "org.example.App", Title: "Example", Icon: "mail-read"})
	if err != nil {
		log.Print(err)
		return
	}
	defer t.Close()
	t.SetIcon("mail-unread")
	t.SetTooltip("3 new messages")
	t.SetStatus(tray.NeedsAttention)
}

// A program started at login waits for the panel or taskbar to come up,
// but not for ever: a desktop may have no tray at all.
func ExampleOptions_waitForHost() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t, err := tray.New(ctx, &tray.Options{ID: "org.example.App", Title: "Example", Icon: "mail-read", WaitForHost: true})
	if errors.Is(err, tray.ErrUnavailable) {
		log.Print("no system tray; carry on without one")
		return
	}
	if err != nil {
		log.Print(err)
		return
	}
	defer t.Close()
}

// Run the tray with a click handler; Poll must be called from the main
// loop on systems where it is needed.
func ExampleOptions() {
	t, err := tray.New(context.Background(), &tray.Options{
		ID:         "org.example.App",
		Title:      "Example",
		Icon:       "dialog-information",
		OnActivate: func() { fmt.Println("clicked") },
	})
	if err != nil {
		log.Print(err)
		return
	}
	defer t.Close()
	t.Poll()
}
