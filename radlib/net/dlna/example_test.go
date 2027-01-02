package dlna_test

import (
	"context"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radlib/media/player/remote"
	"git.radon.win/radon/radgo/radlib/net/dlna"
)

// Lists the films of the first media server on the network and plays one here.
func Example() {
	ctx := context.Background()
	found, err := dlna.Find(ctx, nil)
	if err != nil || len(found.Servers) == 0 {
		log.Fatal("no media server: ", err)
	}
	srv := found.Servers[0]
	page, err := srv.Search(ctx, "", `upnp:class derivedfrom "object.item.videoItem"`, 0, 0)
	if err != nil || len(page.Entries) == 0 {
		log.Fatal("no films: ", err) // some can't search: go through folders with All
	}
	film := page.Entries[0]
	fmt.Println(film.Title, film.Duration(), film.Cover)
	if len(film.Media) == 0 {
		return
	}
	p, err := remote.Open(ctx, film.Media[0].URL, &remote.Options{Client: srv.Client()})
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()
	p.Play()
}

// Plays a film of a server on a TV.
func ExampleRenderer() {
	ctx := context.Background()
	found, err := dlna.Find(ctx, nil)
	if err != nil || len(found.Servers) == 0 || len(found.Renderers) == 0 {
		log.Fatal("no server or no TV: ", err)
	}
	for e, err := range found.Servers[0].All(ctx, "") {
		if err != nil {
			log.Fatal(err)
		}
		if e.Kind != dlna.Video {
			continue
		}
		tv := found.Renderers[0]
		if err := tv.Load(ctx, e); err != nil {
			log.Fatal(err)
		}
		if err := tv.Play(ctx); err != nil {
			log.Fatal(err)
		}
		return
	}
}
