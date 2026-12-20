package autostart_test

import (
	"context"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/sys/autostart"
)

// A "Start at login" checkbox.
func Example() {
	const id = "org.example.App"
	on, err := autostart.Enabled(id)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("starts at login:", on)
	want := true // the checkbox's new state
	if want {
		err = autostart.Enable(context.Background(), autostart.App{
			ID: id, Name: "Example", Args: []string{"--minimized"},
			Reason: "Example keeps your notes in sync",
		})
	} else {
		err = autostart.Disable(context.Background(), id)
	}
	if err != nil {
		log.Fatal(err)
	}
}
