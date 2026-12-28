package dbusapp_test

import (
	"context"
	"errors"
	"log"

	"git.radon.win/radon/radgo/radlib/sys/dbusapp"
)

// The functions hand the work to the program's own loop, and the token
// with it.
func ExampleServe() {
	type request struct {
		uris   []string
		action string
		token  string
	}
	requests := make(chan request, 8)

	app, err := dbusapp.Serve(context.Background(), "org.example.Viewer", &dbusapp.Options{
		OnActivate: func(p dbusapp.Platform) { requests <- request{token: p.ActivationToken} },
		OnOpen: func(uris []string, p dbusapp.Platform) {
			requests <- request{uris: uris, token: p.ActivationToken}
		},
		OnAction: func(name string, _ []any, p dbusapp.Platform) {
			requests <- request{action: name, token: p.ActivationToken}
		},
	})
	switch {
	case errors.Is(err, dbusapp.ErrUnavailable):
		log.Print("no D-Bus session: the desktop starts the program with its Exec line")
	case err != nil:
		log.Fatal(err)
	default:
		defer app.Close()
	}

	for r := range requests {
		log.Println("show the window with token", r.token, "and open", r.uris, r.action)
	}
}
