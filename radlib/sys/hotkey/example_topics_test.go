package hotkey_test

import (
	"context"
	"errors"
	"log"

	"git.radon.win/radon/radgo/radlib/sys/hotkey"
)

// Let the user change the keys in the desktop's own settings.
func ExampleManager_Configure() {
	m, err := hotkey.Register(context.Background(), &hotkey.Options{AppID: "org.example.App"},
		hotkey.Hotkey{ID: "show", Description: "Show the window", Keys: "Ctrl+Alt+S"})
	if err != nil {
		log.Print(err)
		return
	}
	defer m.Close()
	if err := m.Configure(context.Background(), ""); err != nil {
		log.Print(err)
	}
}

// Bad key names are reported as ErrBadKeys, an unsupported desktop as
// ErrUnavailable.
func ExampleRegister_errors() {
	_, err := hotkey.Register(context.Background(), &hotkey.Options{AppID: "org.example.App"},
		hotkey.Hotkey{ID: "x", Keys: "Ctrl+NoSuchKey"})
	switch {
	case errors.Is(err, hotkey.ErrBadKeys):
		log.Print("fix the key string")
	case errors.Is(err, hotkey.ErrUnavailable):
		log.Print("offer a menu item instead")
	case err != nil:
		log.Print(err)
	}
}
