//go:build linux && (amd64 || arm64)

package gpu

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/paint"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/vulkan"
)

// A lost card is opened again so many times, unless it worked for a good
// while.
const (
	reopenings = 2
	goodWhile  = 5 * time.Minute
)

var openCard = vulkan.Open

// cards are the graphics cards that a Renderer has open. Its displays share
// them, one for each connection and so for each window.App, which can be on
// different goroutines.
type cards struct {
	cacheBytes int
	mu         sync.Mutex
	slots      map[uint64]*slot // by the cards' numbers
}

// slot is for one card.
type slot struct {
	engine  *engine  // that is open, or nil
	opening *opening // or nil
	opens   int      // since it was last closed without being lost
	opened  time.Time
}

// opening is a card that is being opened.
type opening struct {
	waiting map[*display]struct{}
	done    bool
	engine  *engine // if done; each display in waiting is a user
	err     error
}

// engine is an open card. When it is lost, windows change to another one.
type engine struct {
	card    *vulkan.Device
	painter *paint.Painter
	worked  atomic.Bool // the compositor took a frame of some window

	cards *cards
	slot  *slot
	users int // windows and displays; guarded by cards.mu
}

func newCards(cacheBytes int) *cards {
	return &cards{cacheBytes: cacheBytes, slots: map[uint64]*slot{}}
}

// open returns the card with the number, of which d is then a user, or what
// to wait for until it is open. d is woken then.
func (c *cards) open(number uint64, d *display) (*engine, *opening, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.slots[number]
	if s == nil {
		s = &slot{}
		c.slots[number] = s
	}
	if s.engine != nil && s.engine.card.Err() == nil {
		s.engine.users++
		return s.engine, nil, nil
	}
	s.engine = nil // lost; those that use it find out
	if s.opening == nil {
		if time.Since(s.opened) > goodWhile {
			s.opens = 0
		}
		if s.opens > reopenings {
			return nil, nil, unsupported(errors.New("the graphics card was lost too often"))
		}
		s.opened = time.Now()
		s.opens++
		s.opening = &opening{waiting: map[*display]struct{}{}}
		go c.run(s, s.opening, vulkan.Options{Card: number}, openCard)
	}
	s.opening.waiting[d] = struct{}{}
	return nil, s.opening, nil
}

// run opens a card for those that wait for it.
func (c *cards) run(s *slot, o *opening, options vulkan.Options, open func(vulkan.Options) (*vulkan.Device, error)) {
	card, err := open(options)
	var e *engine
	if err == nil {
		e = &engine{card: card, painter: paint.New(card, c.cacheBytes), cards: c, slot: s}
	}
	c.mu.Lock()
	o.done, o.engine, o.err = true, e, err
	s.opening, s.engine = nil, e
	var wake []func()
	for d := range o.waiting {
		wake = append(wake, d.wake)
	}
	alone := e != nil && len(o.waiting) == 0
	if alone {
		e.users = 1
	} else if e != nil {
		e.users = len(o.waiting)
	}
	c.mu.Unlock()
	if alone {
		e.drop() // everybody has left
	}
	for _, f := range wake {
		f()
	}
}

// opened returns the card if it is open by now, or nil.
func (c *cards) opened(o *opening) (*engine, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return o.engine, o.err
}

// leave is for a display that doesn't wait any more.
func (c *cards) leave(o *opening, d *display) {
	c.mu.Lock()
	delete(o.waiting, d)
	e := o.engine
	c.mu.Unlock()
	if e != nil {
		e.drop()
	}
}

func (e *engine) use() {
	e.cards.mu.Lock()
	defer e.cards.mu.Unlock()
	e.users++
}

func (e *engine) drop() {
	e.cards.mu.Lock()
	defer e.cards.mu.Unlock()
	if e.users--; e.users > 0 {
		return
	}
	if e.slot.engine == e {
		e.slot.engine = nil
		if e.card.Err() == nil {
			e.slot.opens = 0
		}
	}
	go func() { // a driver can take its time to end
		e.painter.Close()
		e.card.Close()
	}()
}
