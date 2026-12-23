// Package mainloop runs functions on the main thread that package
// window's event loop owns, for packages that have to call AppKit from
// another goroutine (widget/print). It is not an exported API: apps have
// window's App.Post, whose events arrive on the same thread.
//
// The window backend opens a Loop, runs what is queued on it once in
// every turn, and closes it with the app. The package has no platform
// code, so its tests run anywhere.
package mainloop

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
)

// ErrClosed is returned by Do when the app was closed before the
// function ran.
var ErrClosed = errors.New("mainloop: the app is closed")

// Loop hands functions to one event loop.
type Loop struct {
	wake  func()
	modal func(run func())
	done  chan struct{}

	mu     sync.Mutex
	queue  []*call
	closed bool

	held map[uintptr]int // only on the loop's thread
}

type call struct {
	fn    func()
	modal bool
	ran   chan struct{}
}

var current atomic.Pointer[Loop]

// Open makes a Loop and makes it the process's Current one. wake ends
// the event loop's wait and may be called from any goroutine. modal
// calls run, which blocks in a native modal loop, and brings the event
// loop's own state in step before and after.
func Open(wake func(), modal func(run func())) *Loop {
	l := &Loop{wake: wake, modal: modal, done: make(chan struct{})}
	current.Store(l)
	return l
}

// Current returns the last Loop opened, or nil when there is none or it
// is closed.
func Current() *Loop { return current.Load() }

// Done is closed when the loop is.
func (l *Loop) Done() <-chan struct{} { return l.done }

// Do runs fn on the loop's thread and returns once it has. It returns
// ctx's error if ctx ends before fn has started, in which case fn never
// runs, and ErrClosed if the loop closes first. It must not be called
// on the loop's own thread, where it would wait for itself.
func (l *Loop) Do(ctx context.Context, fn func()) error { return l.do(ctx, fn, false) }

// DoModal is Do for a function that blocks in a native modal loop.
func (l *Loop) DoModal(ctx context.Context, fn func()) error { return l.do(ctx, fn, true) }

func (l *Loop) do(ctx context.Context, fn func(), modal bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c := &call{fn: fn, modal: modal, ran: make(chan struct{})}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return ErrClosed
	}
	l.queue = append(l.queue, c)
	// Under the lock, so that Close, after which wake must not be
	// called, waits for it.
	l.wake()
	l.mu.Unlock()
	select {
	case <-c.ran:
		return nil
	case <-ctx.Done():
		if l.drop(c) {
			return ctx.Err()
		}
	case <-l.done:
		if l.drop(c) {
			return ErrClosed
		}
	}
	<-c.ran // it had started
	return nil
}

// drop takes c off the queue and reports whether it was still there.
func (l *Loop) drop(c *call) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	i := slices.Index(l.queue, c)
	if i < 0 {
		return false
	}
	l.queue = slices.Delete(l.queue, i, i+1)
	return true
}

// Pending reports whether functions are queued for Run.
func (l *Loop) Pending() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.queue) > 0
}

// Hold says that the sheet on native window win must not be taken away,
// as it belongs to work that goes on, until release is called. Both are
// for the loop's thread, like Held.
func (l *Loop) Hold(win uintptr) (release func()) {
	if l.held == nil {
		l.held = map[uintptr]int{}
	}
	l.held[win]++
	return func() {
		if l.held[win]--; l.held[win] <= 0 {
			delete(l.held, win)
		}
	}
}

// Held reports whether the sheet on native window win is held.
func (l *Loop) Held(win uintptr) bool { return l.held[win] > 0 }

// Run runs the queued functions, oldest first. The event loop calls it
// on its thread. A function queued meanwhile waits for the next Run,
// for which its wake counts.
func (l *Loop) Run() {
	l.mu.Lock()
	n := len(l.queue)
	l.mu.Unlock()
	for ; n > 0; n-- {
		l.mu.Lock()
		if len(l.queue) == 0 { // dropped, or closed by the last one
			l.mu.Unlock()
			return
		}
		c := l.queue[0]
		l.queue = slices.Delete(l.queue, 0, 1)
		l.mu.Unlock()
		l.run(c)
	}
}

func (l *Loop) run(c *call) {
	defer close(c.ran)
	if c.modal {
		l.modal(c.fn)
		return
	}
	c.fn()
}

// Close ends the loop: Done closes, and functions that have not started
// never run. Closing it again does nothing.
func (l *Loop) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.closed = true
	current.CompareAndSwap(l, nil)
	close(l.done)
}
