package tray

// The parts of the macOS backend's menu handling that need no AppKit:
// whether a menu can be changed where it is, which menu waits for Poll
// and the order of OnMenu's calls. They build on every platform so they
// can be tested on Linux.

import "sync"

// macItems lists the items of a menu that have an NSMenuItem: a hidden
// separator has none, every other item has one, hidden or not.
func macItems(items []*MenuItem) []*MenuItem {
	var out []*MenuItem
	for _, it := range items {
		if !it.Separator || !it.Hidden {
			out = append(out, it)
		}
	}
	return out
}

// macSameShape reports whether the NSMenuItems of the menu a can show b:
// the same number of them at every level, each at its position the same
// kind (separator, submenu or plain item).
func macSameShape(a, b []*MenuItem) bool {
	x, y := macItems(a), macItems(b)
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i].Separator != y[i].Separator {
			return false
		}
		if x[i].Separator {
			continue
		}
		if (len(x[i].Submenu) > 0) != (len(y[i].Submenu) > 0) || !macSameShape(x[i].Submenu, y[i].Submenu) {
			return false
		}
	}
	return true
}

// menuStep is how a menu given to SetMenu gets shown.
type menuStep int

const (
	menuLater  menuStep = iota // wait for Poll
	menuChange                 // change the NSMenuItems: at once on the main thread, else queued to it
	menuBuild                  // make a new NSMenu, on the main thread
)

// menuSync keeps track of what the NSMenuItems show and of a menu that
// waits for Poll. The menus are the tray's own copies.
type menuSync struct {
	shown   []*MenuItem // what the NSMenuItems show, or are about to
	next    []*MenuItem // the menu that waits for Poll
	waiting bool
	// queued is set when changes were sent to the main thread: they may
	// still be on their way, so the NSMenuItems they go to must not be
	// changed directly, or an older menu could end up on top.
	queued bool
	// inPlace says that NSMenuItems can be changed: a click then tells
	// its tag as it happens.
	inPlace bool
}

// set takes the menu c, given to SetMenu on the main thread or not, and
// says how to show it.
func (s *menuSync) set(c []*MenuItem, main bool) menuStep {
	same := s.inPlace && len(c) > 0 && len(s.shown) > 0 && macSameShape(s.shown, c)
	s.next, s.waiting = nil, false // c is newer than what waited
	switch {
	case main && (!same || s.queued):
		s.shown, s.queued = c, false
		return menuBuild
	case !main && !same:
		s.next, s.waiting = c, true
		return menuLater
	}
	s.shown = c
	s.queued = s.queued || !main
	return menuChange
}

// take gives Poll the menu that waits, if one does.
func (s *menuSync) take() ([]*MenuItem, bool) {
	c, ok := s.next, s.waiting
	s.next, s.waiting = nil, false
	return c, ok
}

// menuEvents runs OnMenu, in order, on a goroutine of its own. Its calls
// take turns, starting with true. A nil menuEvents does nothing.
type menuEvents struct {
	f    func(open bool)
	wake chan struct{}
	done chan struct{}

	mu     sync.Mutex
	queue  []bool
	last   bool // the newest value queued
	closed bool
}

// newMenuEvents returns nil for a nil f.
func newMenuEvents(f func(open bool)) *menuEvents {
	if f == nil {
		return nil
	}
	e := &menuEvents{f: f, wake: make(chan struct{}, 1), done: make(chan struct{})}
	go e.run()
	return e
}

// push queues a call and returns at once.
func (e *menuEvents) push(open bool) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.last == open {
		return
	}
	e.last = open
	e.queue = append(e.queue, open)
	select {
	case e.wake <- struct{}{}:
	default: // one is on its way
	}
}

func (e *menuEvents) run() {
	for {
		select {
		case <-e.done:
			return
		case <-e.wake:
		}
		for {
			e.mu.Lock()
			if len(e.queue) == 0 { // close empties it
				e.mu.Unlock()
				break
			}
			open := e.queue[0]
			e.queue = e.queue[1:]
			e.mu.Unlock()
			e.f(open)
		}
	}
}

// close ends the goroutine. No call starts after it; it does not wait
// for one that is running.
func (e *menuEvents) close() {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.closed {
		e.closed, e.queue = true, nil
		close(e.done)
	}
}
