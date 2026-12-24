//go:build linux && (amd64 || arm64)

package gpu

import (
	"errors"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/chelper"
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
// different goroutines. Each has a Painter of its own: a Painter keeps what
// any of its open frames may use, so an App that stops in the middle of one
// would fill the card's memory for all.
type cards struct {
	mu    sync.Mutex
	slots map[uint64]*slot // by the cards' numbers
}

// slot is for one card.
type slot struct {
	card    *openedCard // or nil
	opening *opening    // or nil
	opens   int         // since it was last closed without being lost
	opened  time.Time
}

// openedCard is a card that displays use.
type openedCard struct {
	*vulkan.Device
	cards *cards
	slot  *slot
	users int // guarded by cards.mu
}

// opening is a card that is being opened.
type opening struct {
	waiting map[*display]struct{}
	card    *openedCard // when it is there; each display in waiting is a user
	err     error
}

func newCards() *cards { return &cards{slots: map[uint64]*slot{}} }

// open returns the card with the number, of which d is then a user, or what
// to wait for until it is open. d is woken then.
func (c *cards) open(number uint64, d *display) (*openedCard, *opening, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.slots[number]
	if s == nil {
		s = &slot{}
		c.slots[number] = s
	}
	if s.card != nil && s.card.Err() == nil {
		s.card.users++
		return s.card, nil, nil
	}
	s.card = nil // lost; those that use it find out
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
	d, err := open(options)
	c.mu.Lock()
	s.opening, o.err = nil, err
	alone := false
	if err != nil {
		if !passing(err) {
			s.opens-- // it wasn't lost
		}
	} else {
		o.card = &openedCard{Device: d, cards: c, slot: s, users: len(o.waiting)}
		s.card = o.card
		if alone = len(o.waiting) == 0; alone {
			o.card.users = 1
		}
	}
	var wake []func()
	for w := range o.waiting {
		wake = append(wake, w.wake)
	}
	c.mu.Unlock()
	if alone {
		o.card.drop() // everybody has left
	}
	for _, f := range wake {
		f()
	}
}

// passing reports whether a card that couldn't be opened because of err may
// open the next time: its driver crashed or hung. That counts as a loss.
// What a card or driver lacks it will lack again.
func passing(err error) bool { return errors.Is(err, chelper.ErrEnded) }

// opened returns the card if it is open by now, or nil.
func (c *cards) opened(o *opening) (*openedCard, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return o.card, o.err
}

// leave is for a display that doesn't wait any more.
func (c *cards) leave(o *opening, d *display) {
	c.mu.Lock()
	delete(o.waiting, d)
	card := o.card
	c.mu.Unlock()
	if card != nil {
		go card.drop()
	}
}

// drop is for a user that doesn't need the card any more. The last one
// closes it, which can take a driver some time.
func (o *openedCard) drop() {
	c := o.cards
	c.mu.Lock()
	o.users--
	last := o.users == 0
	if last && o.slot.card == o {
		o.slot.card = nil
		if o.Err() == nil {
			o.slot.opens = 0
		}
	}
	c.mu.Unlock()
	if last {
		o.Close()
	}
}
