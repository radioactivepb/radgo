package notify_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"git.radon.win/radon/radgo/radlib/app/instance"
	"git.radon.win/radon/radgo/radlib/sys/notify"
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

// Keep notifications clickable after the program has ended (Windows),
// in a program that runs only one copy at a time.
func Example_startOnClick() {
	const appID = "org.example.Mail"
	ctx := context.Background()
	opts := &notify.Options{AppName: "Mail", DesktopEntry: appID, StartOnClick: true}
	args := os.Args[1:]

	// First, before flags and before looking for a running copy: take the
	// click and turn it into ordinary arguments.
	if notify.IsActivation(os.Args) {
		args = nil
		n, err := notify.New(ctx, opts)
		if err != nil {
			log.Fatal(err)
		}
		select {
		case ev := <-n.Events():
			args = []string{"--notification", ev.ID, ev.Action}
		case <-time.After(30 * time.Second):
		}
		n.Close()
	}

	// A copy that runs already gets the arguments, click included.
	// app/instance does not support Windows yet: there, use a lock and a
	// channel of your own in this place, or let several copies run.
	var messages <-chan *instance.Message
	inst, err := instance.Start(appID, args)
	switch {
	case errors.Is(err, instance.ErrRunning):
		return
	case err == nil:
		defer inst.Close()
		messages = inst.Messages()
	case !errors.Is(err, errors.ErrUnsupported):
		log.Fatal(err)
	}

	n, err := notify.New(ctx, opts)
	if err != nil {
		log.Fatal(err)
	}
	defer n.Close()
	show := func(args []string) { fmt.Println("open", args) }
	show(args)
	for {
		select {
		case m := <-messages:
			show(m.Args)
			m.Reply(nil)
		case ev := <-n.Events():
			if ev.Action != "" {
				show([]string{"--notification", ev.ID, ev.Action})
			}
		}
	}
}
