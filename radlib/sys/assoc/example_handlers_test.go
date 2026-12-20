package assoc_test

import (
	"context"
	"fmt"
	"log"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/assoc"
)

// Build an "Open with" menu for a file, then open the file with the
// program the user picks.
func ExampleHandlersForFile() {
	const path = "/home/me/Pictures/cat.png"
	handlers, err := assoc.HandlersForFile(path)
	if err != nil {
		log.Print(err)
		return
	}
	for i, h := range handlers {
		mark := ""
		if h.Default {
			mark = " (default)"
		}
		fmt.Printf("%d. %s%s\n", i+1, h.Name, mark)
	}
	if len(handlers) == 0 {
		return
	}
	picked := handlers[0] // the user's choice
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := assoc.OpenWith(ctx, picked, path); err != nil {
		log.Print(err)
	}
}

// List the programs that handle a link scheme.
func ExampleHandlers() {
	handlers, err := assoc.Handlers("x-scheme-handler/mailto")
	if err != nil {
		log.Print(err)
		return
	}
	for _, h := range handlers {
		fmt.Println(h.Name, h.ID)
	}
}

// "Show in folder" for a finished download.
func ExampleReveal() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := assoc.Reveal(ctx, "/home/me/Downloads/episode-42.mp3"); err != nil {
		log.Print(err)
	}
}
