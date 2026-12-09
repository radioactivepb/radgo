package eventloop_test

import (
	"fmt"
	"time"

	"git.radon.win/radon/radlib-go/web/eventloop"
)

// page is a stand-in for a web/dom document.
type page struct{ ready eventloop.Readiness }

func (p *page) FullyActive() bool                        { return true }
func (p *page) Hidden() bool                             { return false }
func (p *page) SetReadiness(r eventloop.Readiness)       { p.ready = r }
func (p *page) Fire(ev eventloop.LifecycleEvent, _ bool) { fmt.Println("fire", ev) }

// Example shows the intended shape of a window loop: a network goroutine
// posts parser input, the parser finishes, and timers and load events run
// in order on the loop goroutine. It compiles but is not run: the loop is
// a sketch.
func Example() {
	clock := eventloop.NewVirtualClock(time.Date(2026, 12, 8, 21, 0, 0, 0, time.UTC))
	loop := eventloop.New(&eventloop.Options{Kind: eventloop.KindWindow, Clock: clock})
	defer loop.Close()

	doc := &page{}
	g, err := loop.NewGlobal(doc)
	if err != nil {
		fmt.Println(err)
		return
	}

	// A fetch goroutine hands each body chunk to the loop.
	go func() {
		for _, chunk := range []string{"<p>Hello", " world"} {
			_ = g.Post(eventloop.SourceNetworking, func() { fmt.Println("parse", chunk) })
		}
		_ = g.Post(eventloop.SourceNetworking, func() { g.Loading().ParserFinished() })
	}()

	_, _ = g.SetTimeout(func() { fmt.Println("timeout") }, 10*time.Millisecond)
	_ = loop.QueueMicrotask(func() { fmt.Println("microtask") })

	// Tests step a virtual clock; a browser calls Run on its loop goroutine.
	if _, err := loop.Advance(20 * time.Millisecond); err != nil {
		fmt.Println(err)
	}
	// niton instead calls loop.Run(ctx) on a goroutine kept for the loop.
}
