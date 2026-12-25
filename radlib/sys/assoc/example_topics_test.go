package assoc_test

import (
	"context"
	"fmt"
	"log"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/assoc"
)

// Find out which program opens a MIME type, without changing anything.
func ExampleDefault() {
	app, err := assoc.Default("text/plain")
	if err != nil {
		log.Print(err)
		return
	}
	fmt.Println("text files open with", app)
}

// Open a file or link with the user's default program.
func ExampleOpen() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := assoc.Open(ctx, "https://example.com/"); err != nil {
		log.Print(err)
	}
}

// Receive links and files that other launches of the program hand over,
// so one running instance can open them.
func ExampleReceiver() {
	r, err := assoc.NewReceiver()
	if err != nil {
		log.Print(err)
		return
	}
	defer r.Close()
	urls, files := r.Poll() // call from the main loop
	fmt.Println(len(urls), "links,", len(files), "files")
}

// Undo RegisterContext when the program is uninstalled.
func ExampleUnregisterContext() {
	app := assoc.App{ID: "org.example.App", Name: "Example"}
	if err := assoc.UnregisterContext(context.Background(), app); err != nil {
		log.Print(err)
	}
}
