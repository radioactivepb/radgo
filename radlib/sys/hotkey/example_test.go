package hotkey_test

import (
	"context"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/sys/hotkey"
)

// A push-to-talk key that works while other programs have focus.
func Example() {
	hk, err := hotkey.Register(context.Background(), &hotkey.Options{AppID: "org.example.App"},
		hotkey.Hotkey{ID: "talk", Description: "Push to talk", Keys: "Ctrl+Alt+T"},
		hotkey.Hotkey{ID: "show", Description: "Show the main window", Keys: "Super+Shift+E"},
	)
	if err == hotkey.ErrUnavailable {
		log.Print("no global shortcuts on this desktop")
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	defer hk.Close()
	for _, b := range hk.Bindings() {
		fmt.Printf("%s is bound to %q\n", b.ID, b.Keys)
	}
	for ev := range hk.Events() {
		switch ev.ID {
		case "talk":
			fmt.Println("microphone on:", ev.Pressed)
		case "show":
			if ev.Pressed {
				fmt.Println("show the window")
			}
		}
	}
}
