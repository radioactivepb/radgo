//go:build (linux && (amd64 || arm64)) || windows || (darwin && arm64)

package gpu

import (
	"image"
	"os"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/paint"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// While a window shows HDR video on a screen that is brighter than white, its
// canvas is a wide one (see package paint), and so are the chain's pictures.
// Everything else in the window keeps its colours. DESIGN.md says more.

// wideChain is a chain that can have wide pictures, for screens with HDR.
type wideChain interface {
	// Headroom returns how many times as bright as white the window's screen
	// can be: 1 if it can't, or while that isn't known, and 0 if the chain
	// can't have wide pictures, or not any more. The display's wake function
	// is called when it changes.
	Headroom() float64
	// SetWide says whether Next returns wide pictures from now on. The window
	// goes on to show the last one.
	SetWide(wide bool)
	// Encoding says which numbers a wide picture has. It changes only during a
	// call of Headroom.
	Encoding() device.Encoding
	// Rest says that the window has no HDR video any more, until Headroom is
	// called again.
	Rest()
}

const (
	// A screen that is hardly brighter than white isn't worth it.
	leastHeadroom = 1.2
	// A window that has changed to wide pictures or back keeps them for so
	// long, whatever happens: a film that is hardly begun, or a window on its
	// way between two screens.
	hdrStay = time.Second
	// A screen that gets brighter or darker step by step is followed so often.
	hdrFollow = 200 * time.Millisecond
	// A frame that draws only a part of the window doesn't say whether a film
	// is still somewhere else in it. The app is asked for a whole frame after
	// so long without one, and ever less often if there is one.
	hdrLook, hdrLookLongest = time.Second, time.Minute
)

// hdr is what a surface knows of its HDR video.
type hdr struct {
	chain   wideChain // nil where there is no HDR
	film    bool      // there is some on the canvas, as far as is known
	blind   bool      // the frames since then didn't tell
	known   time.Time // when one did
	look    time.Duration
	refused bool // no memory was left for a wide canvas, until the film ends

	wide    bool
	light   paint.Light
	numbers device.Encoding // of the wide pictures
	changed time.Time       // wide
	lit     time.Time       // light

	asked bool        // the app is asked for a frame that changes something
	timer *time.Timer // sets due, nil without one
	until time.Time   // when it does
	due   atomic.Bool

	full    bool           // there is no memory for the next
	encoded device.Texture // the whole picture as the screen wants it, when wide
	fresh   bool           // with nothing in it yet
}

// hdrOff reports whether the user has turned HDR off.
func hdrOff() bool { return isOff(os.Getenv("RADUI_HDR")) }

// startHDR finds out whether the window can ever have HDR.
func (s *surface) startHDR() {
	if c, ok := s.chain.(wideChain); ok && !hdrOff() && s.card.Info().Has(device.RGBA16F) {
		s.hdr.chain = c
	}
}

// hdrNext returns what the next frame should be: a wide one or not, for which
// headroom, and whether that changes anything now. If it will only later, the
// display is woken then.
func (s *surface) hdrNext() (wide bool, headroom float64, change bool) {
	h := &s.hdr
	if h.chain == nil || !h.film && !h.wide {
		return false, 0, false
	}
	headroom = h.chain.Headroom()
	wide = h.film && !h.refused && headroom > 1 && (h.wide || s.prepared())
	var at time.Time
	switch {
	case h.wide && (headroom == 0 || h.full):
		return false, headroom, true
	case wide != h.wide:
		at = h.changed.Add(hdrStay)
	case !wide:
		return wide, headroom, false
	case headroom != h.light.Headroom || h.chain.Encoding() != h.numbers:
		at = h.lit.Add(hdrFollow)
	case h.blind:
		at = h.known.Add(h.look)
	default:
		return wide, headroom, false
	}
	wait := time.Until(at)
	if wait > 0 && (h.timer == nil || at.Before(h.until)) {
		h.stopTimer() // such as the one for the next look, in a minute
		wake := s.display.wake
		h.until = at
		h.timer = time.AfterFunc(wait, func() {
			h.due.Store(true)
			wake()
		})
	}
	return wide, headroom, wait <= 0
}

func (h *hdr) stopTimer() {
	if h.timer != nil {
		h.timer.Stop()
		h.timer = nil
	}
}

// hdrChange makes the next frame a wide one or not. The app then draws all of
// it, which is also how a film is found that is there no more.
func (s *surface) hdrChange(size image.Point) {
	h := &s.hdr
	if h.due.Swap(false) {
		h.stopTimer()
	}
	h.asked = false // this is the frame, even if nothing is to change any more
	encoded := h.chain != nil && h.chain.Encoding().Output != device.AsIs
	if h.wide && encoded && s.newEncoded(size) != nil { // the window has become larger
		h.refused, h.full = true, true
	}
	wide, headroom, change := s.hdrNext()
	if !change {
		return
	}
	now := time.Now()
	switch {
	case wide && !h.wide && encoded:
		if err := s.newEncoded(size); err != nil {
			h.refused = true // the film looks as on any screen
			return
		}
	case !wide:
		s.freeEncoded()
		h.full = false
	case headroom == h.light.Headroom && h.chain.Encoding() == h.numbers:
		h.look = min(2*h.look, hdrLookLongest)
	}
	if wide != h.wide {
		h.wide, h.changed = wide, now
		h.chain.SetWide(wide)
		if !wide && !h.film {
			h.chain.Rest()
		}
	}
	h.numbers = h.chain.Encoding()
	h.light, h.lit = paint.Light{Headroom: headroom, Curve: h.numbers.Curve}, now
	s.whole = false
}

// Again is for render.ChangingWindow.
func (s *surface) Again() bool {
	h := &s.hdr
	if h.due.Swap(false) {
		h.stopTimer()
	}
	if _, _, change := s.hdrNext(); !change || h.asked {
		return false
	}
	h.asked = true
	return true
}

// HDR is for render.ChangingWindow.
func (s *surface) HDR() bool {
	return s.hdr.wide && s.hdr.film && s.canvas != nil && s.canvas.Format() == device.RGBA16F
}

var _ render.ChangingWindow = (*surface)(nil)

// setLight has the canvas be one for the next frame.
func (s *surface) setLight() error {
	h, was := &s.hdr, s.canvas.Format()
	defer func() {
		if s.canvas.Format() != was {
			s.whole = false // also if there is memory for it only now, in the middle of a film
		}
	}()
	if !h.wide {
		return s.canvas.SetLight(nil)
	}
	l := h.light
	if err := s.canvas.SetLight(&l); err != nil {
		h.refused = true // but the picture is a wide one, and can be all the same
	}
	return nil
}

// drawn notes what a frame that was shown has told. Film says that it drew
// HDR video.
func (h *hdr) drawn(film, kept bool) {
	switch {
	case film:
		if kept || h.look == 0 {
			h.look = hdrLook
		}
		h.film, h.blind, h.known = true, false, time.Now()
	case !kept:
		if h.film && !h.wide {
			h.chain.Rest()
		}
		h.film, h.blind, h.refused = false, false, false
	case h.film:
		h.blind = true
	}
}

// newEncoded makes the texture for what is encoded unless there is a fitting
// one.
func (s *surface) newEncoded(size image.Point) error {
	h := &s.hdr
	if h.encoded != nil && h.encoded.Size() == size {
		return nil
	}
	s.freeEncoded()
	t, err := s.card.NewTexture(device.RGBA16F, size.X, size.Y, true)
	if err != nil {
		return err
	}
	h.encoded, h.fresh = t, true
	return nil
}

func (s *surface) freeEncoded() {
	if s.hdr.encoded != nil {
		s.hdr.encoded.Free()
		s.hdr.encoded = nil
	}
}

// plain reports whether the numbers of the canvas are those that the screen
// gets, so that there is nothing to encode. A border has other ones.
func (s *surface) plain() bool {
	return s.hdr.chain.Encoding().Output == device.AsIs && s.canvas.Format() == device.RGBA16F && s.content == image.Rectangle{Max: s.size}
}

// encode adds to f that the parts are encoded where there is damage, and
// returns what to copy in their place.
func (s *surface) encode(f *device.Frame, damage []image.Rectangle, parts []device.Part) []device.Part {
	h, all := &s.hdr, image.Rectangle{Max: s.size}
	if h.fresh {
		damage, h.fresh = []image.Rectangle{all}, false
	}
	paint.Encode(f, h.encoded, damage, len(damage) == 1 && damage[0] == all, h.numbers, parts...)
	return []device.Part{{Texture: h.encoded, From: all}}
}

// preparer is a card that can ready itself for targets of a format in the
// background. Otherwise the first frame would wait for that.
type preparer interface{ Prepare(f device.Format) error }

// prepared reports whether the card is ready for wide canvases, and has it get
// ready.
func (e *engine) prepared() bool {
	if e.wide == nil {
		done := &atomic.Bool{}
		e.wide = done
		p, ok := e.card.Device.(preparer)
		if !ok {
			done.Store(true)
			return true
		}
		card, wake := e.card, e.display.wake
		card.hold()
		go func() {
			err := p.Prepare(device.RGBA16F)
			card.drop()
			if err == nil { // else the card says so soon, or the film looks as on any screen
				done.Store(true)
				wake()
			}
		}()
	}
	return e.wide.Load()
}
