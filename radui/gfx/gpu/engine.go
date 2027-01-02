//go:build (linux && (amd64 || arm64)) || windows || (darwin && arm64)

package gpu

import (
	"errors"
	"fmt"
	"image"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/paint"
	"git.radon.win/radon/radgo/radui/internal/render"
)

func unsupported(err error) error {
	if errors.Is(err, render.ErrUnsupported) {
		return err
	}
	return fmt.Errorf("%w: %w", render.ErrUnsupported, err)
}

// turnedOff returns an error if the user has turned the package off.
func turnedOff() error {
	if isOff(os.Getenv("RADUI_GPU")) {
		return unsupported(errors.New("it is turned off by RADUI_GPU"))
	}
	return nil
}

// isOff reports whether an environment variable turns something off.
func isOff(v string) bool {
	switch strings.ToLower(v) {
	case "off", "no", "false", "0":
		return true
	}
	return false
}

// screen is where the windows of a display are shown. Each system has its
// own, and so have the tests. It also has the variable openCard, which opens a
// card by its number, and the functions passing and away for what that returns.
type screen interface {
	// Card returns the number of the graphics card that puts the screen
	// together: the one to draw on.
	Card() (uint64, error)
	Close()
}

// chain is the pictures that a window is shown from. An error that is a
// render.ErrUnsupported says that this card can't draw the window.
type chain interface {
	// Next returns a picture of the size to draw the next frame on, the same
	// until it is shown, or nil while the screen has all of them.
	Next(size image.Point) (picture, error)
	// Copy adds the copies to f that bring p up to date. Damage is what
	// differs from the last frame.
	Copy(f *device.Frame, p picture, damage []image.Rectangle, parts ...device.Part)
	// Show shows p once the frame is drawn that t stands for.
	Show(p picture, t device.Ticket) error
	Close()
}

// picture is one of a chain's pictures. Nil is none.
type picture any

// display draws the windows of a window.App.
type display struct {
	cards      *cards
	cacheBytes int
	wake       func()
	show       screen
	engine     *engine  // nil until the card is open
	opening    *opening // that the display waits for
	surfaces   map[*surface]struct{}
	renewal    renewal
	number     uint64 // of the card that was opened
	recheck    bool   // the screen may be another card's now
	err        error
	about      render.Card
}

// engine draws with an open card. When that is lost, windows change to
// another one.
type engine struct {
	card    *openedCard
	display *display
	painter *paint.Painter
	users   int          // windows, and the display
	worked  bool         // the screen took a frame of some window
	wide    *atomic.Bool // the card is ready for wide canvases; nil if it wasn't asked to
	last    time.Time    // when a window of the display had its last frame
}

func (e *engine) drop() {
	if e.users--; e.users == 0 {
		e.card.forget(e)
		go func() { // a driver can take its time to end
			e.painter.Close()
			e.card.drop()
		}()
	}
}

// open opens the card in the background and takes it when it is there.
func (d *display) open() error {
	if d.recheck && d.engine != nil {
		number, err := d.show.Card()
		if err != nil {
			return err
		}
		if number != d.number {
			d.engine.drop()
			d.engine = nil
		}
	}
	d.recheck = false
	if d.engine != nil && d.engine.card.Err() != nil {
		d.engine.drop()
		d.engine = nil
	}
	if d.engine == nil {
		d.renewal.drop(d)
	}
	if d.engine != nil || d.err != nil {
		return d.err
	}
	var card *openedCard
	if d.opening == nil {
		number, err := d.show.Card()
		if err != nil {
			return err
		}
		d.number = number
		if card, d.opening, err = d.cards.open(number, d); err != nil {
			return err // the window asks again after a while
		}
	}
	if d.opening != nil {
		var err error
		if card, err = d.cards.opened(d.opening); err != nil {
			d.opening = nil
			if errors.As(err, new(awayError)) || passing(err) {
				return err // the window asks again after a while
			}
			d.err = unsupported(err)
			return d.err
		}
	}
	if card != nil {
		i := card.Info()
		d.opening, d.about = nil, render.Card{Name: i.Name, NoHelper: i.NoHelper}
		d.engine = &engine{card: card, display: d, painter: paint.New(card, d.cacheBytes), users: 1}
		card.remember(d.engine)
	}
	return nil
}

func (d *display) Card() render.Card { return d.about }

func (d *display) Close() {
	if d.opening != nil {
		d.cards.leave(d.opening, d)
		d.opening = nil
	}
	d.renewal.drop(d)
	if d.engine != nil {
		d.engine.drop()
		d.engine = nil
	}
	if d.show != nil {
		d.show.Close()
	}
	d.err = errors.New("gpu: the display is closed")
}

// newWindow returns what draws a window whose chain comes from newChain, or
// nil while the card is being opened.
func (d *display) newWindow(o render.WindowOptions, newChain func(card device.Device) (chain, error)) (render.Window, error) {
	if err := d.open(); err != nil || d.engine == nil {
		return nil, err
	}
	chain, err := newChain(d.engine.card.Device)
	if err != nil {
		return nil, err
	}
	d.engine.users++
	s := &surface{engine: d.engine, chain: chain, options: o}
	s.startHDR()
	if d.surfaces == nil {
		d.surfaces = map[*surface]struct{}{}
	}
	d.surfaces[s] = struct{}{}
	return s, nil
}

// surface draws a window.
type surface struct {
	*engine
	chain   chain
	options render.WindowOptions
	canvas  *paint.Canvas
	picture picture     // that the frame goes to, nil outside of frames
	size    image.Point // of the picture that the last frame went to
	content image.Rectangle
	corners []render.Corner
	border  []device.Texture // the strips around the content, nil without a border
	whole   bool             // the canvas has the last frame shown
	kept    bool             // whole when the frame began
	hdr     hdr

	// The look for what became of the last frame. If the card failed on it,
	// and the app draws no other one, nobody else would find out.
	frames, seen uint64      // shown, and those when the look began
	looking      bool        // one is due
	due          atomic.Bool // now
}

// restPause is how long after a frame that is.
const restPause = time.Second

func (s *surface) lookLater() {
	s.looking, s.seen = true, s.frames
	wake := s.display.wake // s.display is read through s.engine, which can change
	time.AfterFunc(restPause, func() {
		s.due.Store(true)
		wake()
	})
}

// look finds out what became of the last frame.
func (s *surface) look() {
	s.looking = false
	c, ok := s.card.Device.(interface{ Idle() (bool, error) })
	if !ok {
		return
	}
	if s.frames == s.seen {
		if idle, err := c.Idle(); idle || err != nil {
			return
		}
	}
	s.lookLater()
}

// frame is the canvas during a frame.
type frame struct {
	*paint.Canvas
	kept bool
}

func (f frame) Kept() bool { return f.kept }

func (s *surface) problem(err error) error {
	switch {
	case errors.Is(err, render.ErrUnsupported) && s.worked:
		// It did work, so the screen may have changed to another card.
		s.display.recheck = true
		return fmt.Errorf("gpu: %v", err) // which is worth trying again
	case errors.Is(err, device.ErrBusy):
		return fmt.Errorf("%w: %w", render.ErrBusy, err)
	}
	return err
}

func (s *surface) Ready(size image.Point) (bool, error) {
	s.display.renew(false)
	if ok, err := s.card.Ready(s.display, s.display.wake); !ok {
		return false, err
	}
	s.hdrChange(size)
	p, err := s.chain.Next(size)
	if p == nil && err == nil && s.hdr.wide && s.hdr.chain.Headroom() == 0 {
		// There can be no wide pictures after all.
		s.hdrChange(size)
		p, err = s.chain.Next(size)
	}
	return p != nil, s.problem(err)
}

func (s *surface) Begin(size image.Point, content image.Rectangle) (render.Canvas, error) {
	p, err := s.chain.Next(size)
	if err != nil {
		return nil, s.problem(err)
	}
	if p == nil {
		return nil, errors.New("gpu: there is no picture to draw on")
	}
	if n := content.Size(); s.canvas == nil {
		if s.canvas, err = s.painter.NewCanvas(n.X, n.Y); err != nil {
			return nil, s.problem(err)
		}
		s.canvas.Opaque = !s.options.Translucent
	} else if n != s.content.Size() {
		s.whole = false
		if err := s.canvas.Resize(n.X, n.Y); err != nil {
			return nil, s.problem(err)
		}
	}
	if content != s.content {
		s.whole = false
	}
	if err := s.setLight(); err != nil {
		return nil, s.problem(err)
	}
	if err := s.canvas.Begin(); err != nil {
		return nil, s.problem(err)
	}
	s.picture, s.size, s.content = p, size, content
	s.kept, s.whole = s.whole, false
	return &frame{s.canvas, s.kept}, nil
}

// SetCorners is for render.CornerWindow.
func (s *surface) SetCorners(c []render.Corner) { s.corners = c }

var _ render.CornerWindow = (*surface)(nil)

func (s *surface) End(damage []image.Rectangle, border *gfx.Surface) error {
	p := s.picture
	s.picture = nil
	all := image.Rectangle{Max: s.size}
	strips := around(all, s.content)
	if border != nil {
		if err := s.newBorder(strips); err != nil {
			s.canvas.End(nil)
			return s.problem(err)
		}
	}
	if damage == nil || !s.kept {
		damage = []image.Rectangle{all}
	} else {
		for i, r := range damage {
			damage[i] = r.Add(s.content.Min).Intersect(s.content)
		}
		if border != nil {
			damage = append(damage, strips...)
		}
	}
	encode := s.hdr.wide && !s.plain()
	if encode {
		if err := s.newEncoded(s.size); err != nil {
			s.canvas.End(nil)
			return s.problem(err)
		}
	} else {
		s.freeEncoded()
	}
	s.canvas.Cut(s.corners)
	t, err := s.canvas.End(func(f *device.Frame) {
		parts := []device.Part{{Texture: s.canvas.Texture(), From: image.Rectangle{Max: s.content.Size()}, At: s.content.Min}}
		for i, x := range s.border {
			r := strips[i]
			if r.Empty() {
				continue
			}
			from := image.Rectangle{Max: r.Size()}
			if border != nil {
				to, n := f.Upload(x, from, false), r.Dx()*4
				for y := range r.Dy() {
					copy(to[y*n:][:n], border.Pix[(r.Min.Y+y)*border.Stride+r.Min.X*4:])
				}
			}
			parts = append(parts, device.Part{Texture: x, From: from, At: r.Min})
		}
		if encode {
			parts = s.encode(f, damage, parts)
		}
		s.chain.Copy(f, p, damage, parts...)
	})
	if err != nil {
		return s.problem(err)
	}
	if err := s.chain.Show(p, t); err != nil {
		return err
	}
	s.hdr.drawn(s.canvas.HasHDR(), s.kept)
	s.whole, s.worked = true, true
	s.frames++
	s.last = time.Now()
	s.display.renewLater()
	if !s.looking {
		s.lookLater()
	}
	return nil
}

// newBorder makes textures for the strips unless there are fitting ones.
func (s *surface) newBorder(strips []image.Rectangle) error {
	fits := s.border != nil
	for i, x := range s.border {
		fits = fits && (strips[i].Empty() || x != nil && x.Size() == strips[i].Size())
	}
	if fits {
		return nil
	}
	s.freeBorder()
	s.border = make([]device.Texture, len(strips))
	for i, r := range strips {
		if r.Empty() {
			continue
		}
		x, err := s.card.NewTexture(device.BGRA8, r.Dx(), r.Dy(), false)
		if err != nil {
			s.freeBorder()
			return err
		}
		s.border[i] = x
	}
	return nil
}

func (s *surface) freeBorder() {
	for _, x := range s.border {
		if x != nil {
			x.Free()
		}
	}
	s.border = nil
}

// around returns the parts of all outside of in.
func around(all, in image.Rectangle) []image.Rectangle {
	return []image.Rectangle{
		image.Rect(all.Min.X, all.Min.Y, all.Max.X, in.Min.Y),
		image.Rect(all.Min.X, in.Min.Y, in.Min.X, in.Max.Y),
		image.Rect(in.Max.X, in.Min.Y, all.Max.X, in.Max.Y),
		image.Rect(all.Min.X, in.Max.Y, all.Max.X, all.Max.Y),
	}
}

func (s *surface) Err() error {
	if s.due.Swap(false) {
		s.look()
	}
	s.display.renewNow()
	return s.card.Err()
}

func (s *surface) Drop() {
	s.picture = nil
	s.canvas.End(nil)
	s.display.renewLater()
}

func (s *surface) Close() {
	if s.picture != nil {
		s.Drop()
	}
	s.chain.Close()
	if s.canvas != nil {
		s.canvas.Close()
	}
	s.freeBorder()
	s.freeEncoded()
	s.hdr.stopTimer()
	d := s.display
	delete(d.surfaces, s)
	if len(d.surfaces) == 0 {
		d.renewal.drop(d) // nobody asks for it any more
	}
	s.drop()
}
