package nowplaying_test

import (
	"context"
	"log"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/nowplaying"
)

// A player that the media keys and the system's media controls can
// drive. The callbacks hand the work to the program's own loop.
func Example() {
	commands := make(chan string, 8)
	send := func(c string) func() { return func() { commands <- c } }

	s, err := nowplaying.New(context.Background(), &nowplaying.Options{
		Name:       "example",
		Identity:   "Example Player",
		OnPlay:     send("play"),
		OnPause:    send("pause"),
		OnNext:     send("next"),
		OnPrevious: send("previous"),
		OnSetPosition: func(pos time.Duration) {
			commands <- "seek to " + pos.String()
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()

	s.SetMetadata(nowplaying.Metadata{
		Title:   "Song",
		Artists: []string{"Band"},
		Album:   "Album",
		ArtURL:  "https://example.com/cover.jpg",
		Length:  3*time.Minute + 20*time.Second,
	})
	s.SetStatus(nowplaying.Playing)

	for c := range commands {
		log.Println("system asked:", c)
	}
}

// Report progress while playing, a jump with Seeked, and turn off
// "next" on the last track of the queue.
func ExampleSession_Seeked() {
	s, err := nowplaying.New(context.Background(), nil)
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()

	s.SetPosition(42 * time.Second) // every few seconds while playing
	s.Seeked(10 * time.Second)      // the user jumped back
	s.SetCanGoNext(false)           // last track in the queue
}

// Show a cover read from the audio file, such as the picture media/tags
// returns. Art wins over ArtURL.
func ExampleMetadata_art() {
	var s *nowplaying.Session // from New
	var cover []byte          // PNG or JPEG bytes
	s.SetMetadata(nowplaying.Metadata{Title: "Song", Art: cover})
}
