package notify_test

import (
	"context"
	"fmt"
	"log"

	"git.radon.win/radon/radlib-go/v2/sys/notify"
)

// Show a notification with a button and wait for the user's answer.
func Example() {
	n, err := notify.New(context.Background(), &notify.Options{AppName: "Example", DesktopEntry: "org.example.App"})
	if err != nil {
		log.Fatal(err)
	}
	defer n.Close()
	id, err := n.Send(context.Background(), notify.Notification{
		Title: "Download finished",
		Body:  "report.pdf is ready",
		Icon:  "folder-download",
		Actions: []notify.Action{
			{ID: notify.DefaultAction}, // clicks on the body
			{ID: "open", Label: "Open"},
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	for ev := range n.Events() {
		if ev.ID != id {
			continue
		}
		switch {
		case ev.Closed:
			fmt.Println("closed:", ev.Reason)
			return
		case ev.Action == "open", ev.Action == notify.DefaultAction:
			fmt.Println("open report.pdf")
			return
		}
	}
}

// Update a progress notification in place by sending with the same ID.
func ExampleNotifier_Send_replace() {
	n, err := notify.New(context.Background(), &notify.Options{AppName: "Example"})
	if err != nil {
		log.Fatal(err)
	}
	defer n.Close()
	ctx := context.Background()
	for pct := 0; pct <= 100; pct += 25 {
		n.Send(ctx, notify.Notification{
			ID:        "copy",
			Title:     "Copying files",
			Body:      fmt.Sprintf("%d%% done", pct),
			Transient: true,
		})
	}
}
