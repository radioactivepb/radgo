package mpris_test

import (
	"context"
	"log"
	"time"

	"git.radon.win/radon/radlib-go/v2/sys/mpris"
)

// A player that the desktop's media keys and media controls can drive.
// The callbacks hand the work to the program's own loop.
func Example() {
	commands := make(chan string, 8)
	send := func(c string) func() { return func() { commands <- c } }

	p, err := mpris.New(context.Background(), "example", &mpris.Options{
		Identity:     "Example Player",
		DesktopEntry: "org.example.Player",
		OnRaise:      send("raise"),
		OnPlayPause:  send("toggle"),
		OnNext:       send("next"),
		OnPrevious:   send("previous"),
		OnSetPosition: func(trackID string, pos time.Duration) {
			commands <- "seek " + pos.String()
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()

	p.SetMetadata(mpris.Metadata{
		TrackID: "42",
		Title:   "Song",
		Artists: []string{"Band"},
		Album:   "Album",
		ArtURL:  "file:///home/user/.cache/example/42.jpg",
		Length:  3*time.Minute + 20*time.Second,
	})
	p.SetStatus(mpris.Playing)

	for c := range commands {
		log.Println("desktop asked:", c)
	}
}

// Report progress: SetPosition as playback goes on, Seeked when it jumps,
// and turn off "next" at the end of the queue.
func ExamplePlayer_Seeked() {
	p, err := mpris.New(context.Background(), "example", nil)
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()

	p.SetPosition(42 * time.Second) // regular updates: no signal
	p.Seeked(10 * time.Second)      // the user jumped back
	p.SetCanGoNext(false)           // last track in the queue
}
