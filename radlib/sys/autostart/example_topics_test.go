package autostart_test

import (
	"context"
	"fmt"
	"log"

	"git.radon.win/radon/radlib-go/v2/sys/autostart"
)

// Start the program at login.
func ExampleEnable() {
	app := autostart.App{
		ID:   "org.example.App",
		Name: "Example",
		Args: []string{"--minimized"},
	}
	if err := autostart.Enable(context.Background(), app); err != nil {
		log.Print(err)
	}
}

// Show the state for a settings checkbox.
func ExampleEnabled() {
	on, err := autostart.Enabled("org.example.App")
	if err != nil {
		log.Print(err)
		return
	}
	fmt.Println("start at login:", on)
}

// Stop starting at login.
func ExampleDisable() {
	if err := autostart.Disable(context.Background(), "org.example.App"); err != nil {
		log.Print(err)
	}
}
