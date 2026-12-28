package remote_test

import (
	"context"
	"log"

	"git.radon.win/radon/radgo/radlib/media/player/remote"
)

func Example() {
	ctx := context.Background()
	p, err := remote.Open(ctx, "https://example.org/live/master.m3u8", nil)
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()
	p.Play()
	if err := p.Wait(ctx); err != nil {
		log.Print(err)
	}
}
