//go:build (linux && (amd64 || arm64)) || windows || (darwin && arm64)

package gpu

import (
	"errors"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/paint"
)

// A driver can keep some memory for every frame and give it back only when
// the card is closed: NVIDIA's on Linux does (#650). After very many frames the
// display opens the card once more, moves its windows there and closes the
// old one. The pixels come along, so the app draws nothing for it and the
// windows show the same as before.

// grower is a card whose driver keeps memory for the frames that were sent.
type grower interface{ Grown() int64 }

// renewable is a chain that can go on with another opening of its card.
type renewable interface{ Renew(card device.Device) }

var (
	// So much is worth a new card, at a moment when no window draws.
	renewAt int64 = 50 << 20
	// An app that never rests gets it between two frames, of which the
	// second then comes some hundredths of a second late.
	renewAnyway int64 = 200 << 20
)

var errNotRenewable = errors.New("gpu: the window can't change to another card")

const (
	// A display rests when its windows had no frame for so long. It is less
	// than a blinking caret takes from one frame to the next.
	renewRest = 300 * time.Millisecond
	// So long a display waits after it couldn't change.
	renewPause = 10 * time.Minute
	// A display that found no moment for the new card tries again after so long.
	renewAgain = time.Minute
)

// renewWait is how long an open card waits for a good moment. Then it is
// closed, as two of them take much memory.
var renewWait = 10 * time.Second

// renewal is the way to a new card.
type renewal struct {
	opening *opening    // that the display waits for, or nil
	card    *openedCard // that is there and not yet used, or nil
	since   time.Time   // when card came
	after   time.Time   // not before that
	timed   bool        // due is set after a while
	due     atomic.Bool // the display may rest now
}

func (r *renewal) running() bool { return r.opening != nil || r.card != nil }

// drop ends it.
func (r *renewal) drop(d *display) {
	if r.opening != nil {
		d.cards.leave(r.opening, d)
	}
	if r.card != nil {
		go r.card.drop() // a driver can take its time to end
	}
	r.opening, r.card = nil, nil
}

// grown returns how much memory the driver keeps for the frames so far.
func (d *display) grown() int64 {
	if d.engine == nil || d.engine.card.Err() != nil {
		return 0 // open sees to it
	}
	if g, ok := d.engine.card.Device.(grower); ok {
		return g.Grown()
	}
	return 0
}

// renewLater has renewNow look whether the display rests, once it can and may
// change. It is called after each frame.
func (d *display) renewLater() {
	r := &d.renewal
	if r.timed || d.grown() < renewAt {
		return
	}
	r.timed = true
	wake := d.wake
	time.AfterFunc(max(renewRest-time.Since(d.engine.last), time.Until(r.after), time.Millisecond), func() {
		r.due.Store(true)
		wake()
	})
}

// renewNow changes to a new card if the display rests.
func (d *display) renewNow() {
	r := &d.renewal
	if r.due.Swap(false) {
		r.timed = false
	} else if !r.running() {
		return
	}
	if d.engine != nil && time.Since(d.engine.last) < renewRest {
		d.renewLater()
		return
	}
	if d.renew(true); !r.running() {
		d.renewLater() // if it couldn't change
	}
}

// renew changes to a new card if that is worth it. Rest is whether the display
// rests; it is false before each frame.
func (d *display) renew(rest bool) {
	e, r := d.engine, &d.renewal
	grown := d.grown()
	if grown < renewAt {
		return
	}
	if r.opening != nil {
		card, err := d.cards.opened(r.opening)
		if card == nil && err == nil {
			return
		}
		r.card, r.opening, r.since = card, nil, time.Now()
		if err != nil {
			r.after = time.Now().Add(renewPause)
			return
		}
	}
	if r.card != nil && time.Since(r.since) > renewWait && !rest && grown < renewAnyway {
		r.drop(d)
		r.after = time.Now().Add(renewAgain)
	}
	if !rest && grown < renewAnyway {
		return
	}
	if r.card == nil {
		if time.Now().Before(r.after) {
			return
		}
		r.card, r.opening = d.cards.renew(d.number, e.card, d)
		if r.since = time.Now(); r.card == nil {
			return // d is woken when it is there
		}
	}
	for s := range d.surfaces {
		if s.engine == e && s.picture != nil {
			return // in the middle of a frame, after which it looks again
		}
	}
	card := r.card
	r.card = nil
	if err := d.change(card); err != nil {
		r.after = time.Now().Add(renewPause)
		return
	}
	e.card.moveOn()
	d.wake() // a window may have waited for a picture of the old card
}

// moved is what a surface has on the new card.
type moved struct {
	canvas *paint.Canvas
	border []device.Texture
}

// change moves the display and its windows to card. After an error they are
// still where they were, and the card is given back.
func (d *display) change(card *openedCard) error {
	if err := card.Err(); err != nil {
		go card.drop()
		return err
	}
	old := d.engine
	e := &engine{card: card, display: d, painter: paint.New(card, d.cacheBytes), users: 1, worked: old.worked, last: old.last}
	card.remember(e)
	all := map[*surface]*moved{}
	for s := range d.surfaces {
		if s.engine != old {
			continue // on another card
		}
		m := &moved{}
		all[s] = m
		if err := s.move(e, m); err != nil {
			for _, m := range all {
				m.free()
			}
			e.drop()
			return err
		}
	}
	for s, m := range all {
		s.chain.(renewable).Renew(card.Device)
		if s.canvas != nil {
			s.canvas.Close()
		}
		s.freeBorder()
		s.freeEncoded() // it is made again
		s.canvas, s.border, s.engine = m.canvas, m.border, e
		e.users++
		old.drop()
	}
	d.engine = e
	old.drop()
	return nil
}

// move makes what s has once more, with the same pixels, for e.
func (s *surface) move(e *engine, m *moved) (err error) {
	if _, ok := s.chain.(renewable); !ok {
		return errNotRenewable
	}
	if s.canvas != nil {
		if m.canvas, err = s.canvas.MoveTo(e.painter); err != nil {
			return err
		}
	}
	if s.border == nil {
		return nil
	}
	m.border = make([]device.Texture, len(s.border))
	for i, x := range s.border {
		if x == nil {
			continue
		}
		z := x.Size()
		if m.border[i], err = e.card.NewTexture(x.Format(), z.X, z.Y, false); err != nil {
			m.border[i] = nil // not a nil pointer
			return err
		}
		if err = paint.CopyTexture(e.card, m.border[i], s.card, x, z); err != nil {
			return err
		}
	}
	return nil
}

func (m *moved) free() {
	if m.canvas != nil {
		m.canvas.Close()
	}
	for _, x := range m.border {
		if x != nil {
			x.Free()
		}
	}
}
