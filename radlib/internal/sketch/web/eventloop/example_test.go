package eventloop_test

import (
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/sketch/web/eventloop"
)

// page is a stand-in for browser glue over a web/dom document.
type page struct{ state eventloop.ReadyState }

func (p *page) SetReadyState(s eventloop.ReadyState)     { p.state = s; fmt.Println("readyState", s) }
func (p *page) SetHidden(bool)                           {}
func (p *page) NeedsStyleUpdate() bool                   { return false }
func (p *page) Fire(ev eventloop.LifecycleEvent, _ bool) { fmt.Println("fire", ev) }

// Example_window shows the planned shape of a window loop: a network
// goroutine feeds parser input with back-pressure, the parser finishes,
// and timers, microtasks and load events run in order on the loop
// goroutine. It compiles but is not run, because the loop is a sketch.
func Example_window() {
	clock := eventloop.NewVirtualClock(time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC))
	loop := eventloop.New(eventloop.KindWindow, &eventloop.Options{
		Clock:   clock,
		OnError: func(err error) { fmt.Println("error:", err) },
	})
	defer loop.Close()

	g, err := loop.NewGlobal(&page{}, nil)
	if err != nil {
		fmt.Println(err)
		return
	}

	// A fetch goroutine hands each body chunk to the loop. PostWait
	// blocks while the loop's queues are full, and fails once the
	// document goes away (g.Context is cancelled with it).
	ctx := g.Lifecycle().LoadContext()
	go func() {
		for _, chunk := range []string{"<p>Hello", " world"} {
			if err := g.PostWait(ctx, eventloop.SourceNetworking, func() { fmt.Println("parse", chunk) }); err != nil {
				return
			}
		}
		_ = g.PostWait(ctx, eventloop.SourceNetworking, func() { g.Lifecycle().ParserFinished() })
	}()

	if _, err := g.SetTimeout(10*time.Millisecond, func() { fmt.Println("timeout") }); err != nil {
		fmt.Println(err)
	}
	if err := loop.QueueMicrotask(func() { fmt.Println("microtask") }); err != nil {
		fmt.Println(err)
	}

	// Tests move a virtual clock; niton calls loop.Run(ctx) on the
	// goroutine it keeps for this loop.
	if _, err := loop.Advance(20 * time.Millisecond); err != nil {
		fmt.Println(err)
	}
}

// ExamplePriorityPolicy shows the default selection policy: input first,
// then the oldest normal task, with a starvation guard.
func ExamplePriorityPolicy() {
	var p eventloop.PriorityPolicy // zero value: the defaults
	queues := []eventloop.QueueState{
		{Source: eventloop.SourceUserInteraction, Runnable: 1, Wait: time.Millisecond},
		{Source: eventloop.SourceNetworking, Runnable: 40, Wait: 30 * time.Millisecond},
		{Source: eventloop.SourceTimer, Runnable: 1, Wait: 50 * time.Millisecond},
	}
	fmt.Println(queues[p.Pick(queues)].Source)

	queues = queues[1:] // input handled
	fmt.Println(queues[p.Pick(queues)].Source)

	queues[0].Wait = 150 * time.Millisecond // networking starved
	queues = append(queues, eventloop.QueueState{Source: eventloop.SourceRendering, Runnable: 1})
	fmt.Println(queues[p.Pick(queues)].Source)
	// Output:
	// user interaction
	// timer
	// networking
}

// ExampleVirtualClock shows deterministic time for tests: callbacks run
// inside Advance in deadline order, equal deadlines in registration order.
func ExampleVirtualClock() {
	start := time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)
	c := eventloop.NewVirtualClock(start)
	c.AfterFunc(5*time.Millisecond, func() { fmt.Println("b at", c.Now().Sub(start)) })
	c.AfterFunc(time.Millisecond, func() { fmt.Println("a at", c.Now().Sub(start)) })
	c.AfterFunc(5*time.Millisecond, func() { fmt.Println("c at", c.Now().Sub(start)) })
	stop := c.AfterFunc(2*time.Millisecond, func() { fmt.Println("never") })
	stop()
	c.Advance(10 * time.Millisecond)
	fmt.Println("now", c.Now().Sub(start))
	// Output:
	// a at 1ms
	// b at 5ms
	// c at 5ms
	// now 10ms
}
