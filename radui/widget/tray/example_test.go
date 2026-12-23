package tray_test

import (
	"context"
	"log"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/notify"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/tray"
)

// A chat app's tray icon: its menu shows the app's actions, and unread
// messages mark the icon as needing attention.
func ExampleNew() {
	run := func(r *widget.Root) {
		show := widget.NewAction("show", "Show Chat", func() {
			if w := r.Window(); w != nil { // nil on an offscreen host
				w.Activate("")
			}
		})
		mute := widget.NewAction("mute", "Mute", nil)
		mute.SetCheckable(true)

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		t, err := tray.New(ctx, r, &tray.Options{
			ID:         "org.example.Chat",
			Title:      "Chat",
			Icon:       "chat",
			Tooltip:    "Chat",
			OnActivate: show.Run,
			Menu: []*widget.MenuItem{
				show.MenuItem(),
				mute.MenuItem(),
				widget.Sep(),
				{Label: "Quit", Action: func() { r.Close() }},
			},
		})
		if err != nil {
			log.Print(err) // no tray: the app runs without one
			return
		}
		// The tray icon goes when the window closes.
		r.OnClose = func() bool {
			t.Close()
			return true
		}
		onUnread := func(n int) {
			if n > 0 {
				t.SetStatus(tray.NeedsAttention)
			} else {
				t.SetStatus(tray.Active)
			}
		}
		onUnread(3)
	}
	_ = run
}

// Clicks on a notification's buttons arrive on the UI goroutine.
func ExampleNotifyEvents() {
	run := func(r *widget.Root) {
		n, err := notify.New(context.Background(), &notify.Options{AppName: "Chat"})
		if err != nil {
			return
		}
		tray.NotifyEvents(r, n, func(ev notify.Event) {
			if w := r.Window(); w != nil && ev.Action == "reply" {
				w.Activate(ev.ActivationToken)
			}
		})
		go n.Send(context.Background(), notify.Notification{
			Title:   "Ada",
			Body:    "Lunch?",
			Actions: []notify.Action{{ID: "reply", Label: "Reply"}},
		})
	}
	_ = run
}

// An unread count on the app's icon, and a request for attention on
// the window when a message arrives while the user is elsewhere.
func ExampleNewBadge() {
	run := func(r *widget.Root) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		b, err := tray.NewBadge(ctx, r, &tray.BadgeOptions{DesktopID: "org.example.Chat"})
		if err != nil {
			log.Print(err) // nothing to show it on: carry on without
			return
		}
		r.OnClose = func() bool {
			b.Close()
			return true
		}
		onUnread := func(n int) {
			b.SetCount(n)
			if w := r.Window(); w != nil && n > 0 && !r.WindowFocused() {
				w.RequestAttention()
			}
		}
		onUnread(3)
	}
	_ = run
}
