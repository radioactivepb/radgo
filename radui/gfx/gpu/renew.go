//go:build (linux && (amd64 || arm64)) || windows || (darwin && arm64)

package gpu

import (
	"errors"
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

// renewPause is how long a display waits after it couldn't change.
const renewPause = 10 * time.Minute

// renewal is the way to a new card.
type renewal struct {
	opening *opening    // that the display waits for, or nil
	card    *openedCard // that is there and not yet used, or nil
	after   time.Time   // not before that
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

// renew changes to a new card if that is worth it and the moment is good. It
// is called with rest false before each frame, and with true after one that no
// other follows and when the new card may be open.
func (d *display) renew(rest bool) {
	e, r := d.engine, &d.renewal
	if e == nil || e.card.Err() != nil {
		return // open sees to it
	}
	g, ok := e.card.Device.(grower)
	if !ok {
		return
	}
	grown := g.Grown()
	rest = rest && time.Since(e.last) >= restPause
	if grown < renewAt || !rest && grown < renewAnyway {
		return
	}
	if !r.running() {
		if time.Now().Before(r.after) {
			return
		}
		r.card, r.opening = d.cards.renew(d.number, e.card, d)
	}
	if r.opening != nil {
		card, err := d.cards.opened(r.opening)
		if card == nil && err == nil {
			return
		}
		r.card, r.opening = card, nil
		if err != nil {
			r.after = time.Now().Add(renewPause)
			return
		}
	}
	for s := range d.surfaces {
		if s.engine == e && s.picture != nil {
			return // in the middle of a frame
		}
	}
	card := r.card
	r.card = nil
	if err := d.change(card); err != nil {
		r.after = time.Now().Add(renewPause)
	}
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
