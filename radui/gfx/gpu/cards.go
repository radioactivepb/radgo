//go:build (linux && (amd64 || arm64)) || windows || (darwin && arm64)

package gpu

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// A lost card is opened again so many times, and then left alone until a good
// while after the last time. If it worked for that long, they don't count.
const (
	reopenings = 4
	goodWhile  = 5 * time.Minute
)

// A driver that crashed while it opened the card is left alone for so long.
// A window that learns of it waits a little longer until it asks again, but
// there can be many windows, and all of them would use up the reopenings at
// once.
const crashPause = 4 * time.Second

// A card that isn't there is asked for again as long as anyone wants it, with
// pauses that grow from crashPause to this one.
const longestPause = time.Minute

// awayError is why a card can't be had now, though nothing is wrong with it:
// Windows updates its driver, for example. It is a [render.ErrBusy].
type awayError struct{ error }

func (e awayError) Unwrap() error      { return e.error }
func (e awayError) Is(also error) bool { return also == render.ErrBusy }

// cards are the graphics cards that a Renderer has open. Its displays share
// them, one for each window.App, which can be on different goroutines. Each has a
// Painter of its own: a Painter keeps what any of its open frames may use, so
// an App that stops in the middle of one would fill the card's memory for all.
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
	failure error         // of the last opening, if it was a passing one
	failed  time.Time     // when that was
	pause   time.Duration // from then on
	missed  int           // openings in a row that found the card away
	worked  bool          // it was open before
}

// openedCard is a card that displays use.
type openedCard struct {
	device.Device
	cards *cards
	slot  *slot

	// Guarded by cards.mu.
	users   int
	former  *openedCard          // that it is to take over from, while that is open
	engines map[*engine]struct{} // of the users who are told when the card is lost
}

// hold makes one more user of the card, by somebody who is one already.
func (o *openedCard) hold() {
	o.cards.mu.Lock()
	o.users++
	o.cards.mu.Unlock()
}

// Idle reports whether the card has drawn all frames, as far as it can say,
// and has it give back the memory of what was freed.
func (o *openedCard) Idle() (bool, error) {
	if c, ok := o.Device.(interface{ Idle() (bool, error) }); ok {
		return c.Idle()
	}
	return true, nil
}

// Planes implements [device.Sharer], with an error if the card can't.
func (o *openedCard) Planes(s vidframe.Shared, formats [2]device.Format) ([2]device.Texture, error) {
	if d, ok := o.Device.(device.Sharer); ok {
		return d.Planes(s, formats)
	}
	return [2]device.Texture{}, errNoSharing
}

// Refilled implements [device.Sharer].
func (o *openedCard) Refilled(ts [2]device.Texture) { o.Device.(device.Sharer).Refilled(ts) }

var (
	_            device.Sharer = (*openedCard)(nil)
	errNoSharing               = errors.New("gpu: this device can't draw from the memory of others")
)

// losable is a card that can say when it is lost: the channel is closed then,
// or when the card is closed.
type losable interface{ Lost() <-chan struct{} }

// remember has e's display be woken when the card is lost.
func (o *openedCard) remember(e *engine) {
	l, ok := o.Device.(losable)
	if !ok {
		return
	}
	o.cards.mu.Lock()
	defer o.cards.mu.Unlock()
	if o.engines == nil {
		o.engines = map[*engine]struct{}{}
		go func() {
			<-l.Lost()
			o.cards.mu.Lock()
			var wake []func()
			for e := range o.engines {
				wake = append(wake, e.display.wake)
			}
			o.cards.mu.Unlock()
			for _, f := range wake {
				f()
			}
		}()
	}
	o.engines[e] = struct{}{}
}

func (o *openedCard) forget(e *engine) {
	o.cards.mu.Lock()
	defer o.cards.mu.Unlock()
	delete(o.engines, e)
}

// moveOn has the displays that still use o change to the card that has taken
// over from it. They may rest, and wouldn't find out.
func (o *openedCard) moveOn() {
	o.cards.mu.Lock()
	var wake []func()
	for e := range o.engines {
		e.display.renewal.due.Store(true)
		wake = append(wake, e.display.wake)
	}
	o.cards.mu.Unlock()
	for _, f := range wake {
		f()
	}
}

// opening is a card that is being opened.
type opening struct {
	before  time.Time // the slot's opened
	renews  bool      // the slot's card is good, but another is to take over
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
			err := errors.New("the graphics card was lost too often")
			if s.failure != nil {
				err = fmt.Errorf("%w; the last time: %w", err, s.failure)
			}
			return nil, nil, err // it may be worth asking again later
		}
		if s.failure != nil && time.Since(s.failed) < s.pause {
			return nil, nil, s.failure
		}
		s.opening = &opening{before: s.opened, waiting: map[*display]struct{}{}}
		s.opened = time.Now()
		s.opens++
		go c.run(s, s.opening, number, openCard)
	}
	s.opening.waiting[d] = struct{}{}
	return nil, s.opening, nil
}

// renew returns another opening of the card with the number, to take over from
// old, of which d is then a user. Or it returns what to wait for, as open does.
// It is no loss of the card, and those that use old go on.
func (c *cards) renew(number uint64, old *openedCard, d *display) (*openedCard, *opening) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := old.slot
	if s.card != nil && s.card != old && s.card.Err() == nil {
		s.card.users++ // another display was first
		return s.card, nil
	}
	if s.opening == nil {
		s.opening = &opening{renews: true, waiting: map[*display]struct{}{}}
		go c.run(s, s.opening, number, openCard)
	}
	s.opening.waiting[d] = struct{}{}
	return nil, s.opening
}

// run opens a card for those that wait for it.
func (c *cards) run(s *slot, o *opening, number uint64, open func(uint64) (device.Device, error)) {
	d, err := open(number)
	c.mu.Lock()
	// What a card or driver lacks it will lack again. But if this one has
	// worked, it lacks nothing: it isn't there, or its driver can't start yet,
	// as after a long sleep or while the driver is updated.
	gone := err != nil && (away(err) || s.worked && !passing(err))
	if gone {
		err = awayError{err}
	}
	s.opening, s.failure, o.err = nil, nil, err
	s.pause = crashPause
	if gone {
		s.pause = min(crashPause<<min(s.missed, 10), longestPause)
		s.missed++
	} else {
		s.missed = 0
	}
	alone := false
	if err != nil {
		if gone || passing(err) {
			s.failure, s.failed = err, time.Now()
		}
		if !o.renews && (gone || !passing(err)) {
			s.opens, s.opened = s.opens-1, o.before // it wasn't lost
		}
	} else {
		o.card = &openedCard{Device: d, cards: c, slot: s, users: len(o.waiting)}
		if o.renews {
			o.card.former = s.card
		}
		s.card, s.worked = o.card, true
		if id := d.Info().Card; id != [32]byte{} {
			vidframe.DrawsWith.Store(&id)
			if node := d.Info().Node; node != 0 {
				vidframe.DrawsOn.Store(&vidframe.DrawingCard{Card: id, Node: node})
			} else {
				vidframe.DrawsOn.Store(nil)
			}
		}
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
	for p := &o.slot.card; last && *p != nil; p = &(*p).former {
		if *p != o {
			continue
		}
		*p = o.former // which is still in use, if it isn't nil
		if o.slot.card == nil && o.Err() == nil {
			o.slot.opens = 0
		}
		break
	}
	c.mu.Unlock()
	if last {
		o.Close()
	}
}
