//go:build linux && (amd64 || arm64)

package gpu

import (
	"errors"
	"fmt"
	"image"
	"os"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/paint"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/present"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/vulkan"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

func (r *Renderer) setup() {
	r.inside.Wayland = func(reg *wayland.Registry) render.Display {
		d := &display{cacheBytes: r.cacheBytes, wake: reg.Conn().Wake}
		switch strings.ToLower(os.Getenv("RADUI_GPU")) {
		case "off", "no", "false", "0":
			d.err = unsupported(errors.New("it is turned off by RADUI_GPU"))
			return d
		}
		if p, err := present.NewDisplay(reg); err != nil {
			d.err = unsupported(err)
		} else {
			d.show = presentScreen{p}
		}
		return d
	}
}

func unsupported(err error) error { return fmt.Errorf("%w: %w", render.ErrUnsupported, err) }

// A lost card is opened again so many times, unless it worked for a good
// while.
const (
	reopenings = 2
	goodWhile  = 5 * time.Minute
)

// screen and chain are what is needed of a [present.Display] and a
// [present.Chain], and openCard is how the card is opened. Tests have
// others: the real ones need a graphics card that makes dma-bufs.
type screen interface {
	Card() (uint64, error)
	NewChain(card present.Card, s *wayland.Surface, translucent bool) (chain, error)
	Close()
}

type chain interface {
	Next(size image.Point) (*present.Picture, error)
	Copy(f *device.Frame, p *present.Picture, damage []image.Rectangle, parts ...present.Part)
	Attach(p *present.Picture, t device.Ticket) error
	Close()
}

var openCard = vulkan.Open

type presentScreen struct{ *present.Display }

func (p presentScreen) NewChain(card present.Card, s *wayland.Surface, translucent bool) (chain, error) {
	c, err := p.Display.NewChain(card, s, translucent)
	if err != nil {
		return nil, err // not a nil *present.Chain
	}
	return c, nil
}

// display draws the windows of a connection.
type display struct {
	cacheBytes int
	wake       func()
	show       screen
	engine     *engine // nil until the card is open
	opening    chan opened
	opens      int
	opened     time.Time // when it was last opened
	number     uint64    // of the card that was opened
	recheck    bool      // the compositor may draw with another card now
	err        error
	name       string
}

type opened struct {
	*engine
	err error
}

// engine is an open card. When it is lost, windows change to another one.
type engine struct {
	card    *vulkan.Device
	painter *paint.Painter
	users   int  // windows, and the display
	worked  bool // the compositor took a frame of some window
}

func (e *engine) drop() {
	if e.users--; e.users == 0 {
		go func() { // a driver can take its time to end
			e.painter.Close()
			e.card.Close()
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
			d.engine, d.opens = nil, 0
		}
	}
	d.recheck = false
	if d.engine != nil && d.engine.card.Err() != nil {
		d.engine.drop()
		d.engine = nil
	}
	if d.engine != nil || d.err != nil {
		return d.err
	}
	if d.opening == nil {
		if time.Since(d.opened) > goodWhile {
			d.opens = 0
		}
		if d.opens > reopenings {
			d.err = unsupported(errors.New("the graphics card was lost too often"))
			return d.err
		}
		number, err := d.show.Card()
		if err != nil {
			return err
		}
		d.number, d.opened = number, time.Now()
		d.opens++
		d.opening = make(chan opened, 1)
		go func(c chan<- opened, open func(vulkan.Options) (*vulkan.Device, error), cacheBytes int) {
			card, err := open(vulkan.Options{Card: number})
			if err != nil {
				c <- opened{err: err}
			} else {
				c <- opened{engine: &engine{card: card, painter: paint.New(card, cacheBytes), users: 1}}
			}
			d.wake()
		}(d.opening, openCard, d.cacheBytes)
	}
	select {
	case o := <-d.opening:
		d.opening = nil
		if o.err != nil {
			d.err = unsupported(o.err)
			return d.err
		}
		d.engine, d.name = o.engine, o.card.Info().Name
	default:
	}
	return nil
}

func (d *display) Card() string { return d.name }

func (d *display) Close() {
	if c := d.opening; c != nil {
		d.opening = nil
		go func() {
			if o := <-c; o.err == nil {
				o.drop()
			}
		}()
	}
	if d.engine != nil {
		d.engine.drop()
		d.engine = nil
	}
	if d.show != nil {
		d.show.Close()
	}
	d.err = errors.New("gpu: the connection is closed")
}

func (d *display) NewWindow(s *wayland.Surface, o render.WindowOptions) (render.Window, error) {
	if err := d.open(); err != nil || d.engine == nil {
		return nil, err
	}
	chain, err := d.show.NewChain(d.engine.card, s, o.Translucent || o.Decorated)
	if errors.Is(err, present.ErrUnsupported) {
		return nil, unsupported(err)
	} else if err != nil {
		return nil, err
	}
	d.engine.users++
	return &surface{engine: d.engine, display: d, chain: chain, options: o}, nil
}

// surface draws a window.
type surface struct {
	*engine
	display *display
	chain   chain
	options render.WindowOptions
	canvas  *paint.Canvas
	picture *present.Picture // that the frame goes to, nil outside of frames
	content image.Rectangle
	border  []device.Texture // the strips around the content, nil without a border
	whole   bool             // the canvas has the last frame shown
	kept    bool             // whole when the frame began
}

// frame is the canvas during a frame.
type frame struct {
	*paint.Canvas
	kept bool
}

func (f frame) Kept() bool { return f.kept }

func (s *surface) problem(err error) error {
	switch {
	case errors.Is(err, present.ErrUnsupported) && s.worked:
		// It did work, so the compositor may have changed to another card.
		s.display.recheck = true
	case errors.Is(err, present.ErrUnsupported):
		return unsupported(err)
	case errors.Is(err, device.ErrBusy):
		return fmt.Errorf("%w: %w", render.ErrBusy, err)
	}
	return err
}

func (s *surface) Ready(size image.Point) (bool, error) {
	if ok, err := s.card.Ready(s.display.wake); !ok {
		return false, err
	}
	p, err := s.chain.Next(size)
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
			return nil, err
		}
		s.canvas.Opaque = !s.options.Translucent
	} else if n != s.content.Size() {
		s.whole = false
		if err := s.canvas.Resize(n.X, n.Y); err != nil {
			return nil, err
		}
	}
	if size != p.Size || content != s.content {
		s.whole = false
	}
	if err := s.canvas.Begin(); err != nil {
		return nil, s.problem(err)
	}
	s.picture, s.content = p, content
	s.kept, s.whole = s.whole, false
	return &frame{s.canvas, s.kept}, nil
}

func (s *surface) End(damage []image.Rectangle, border *gfx.Surface) error {
	p := s.picture
	s.picture = nil
	all := image.Rectangle{Max: p.Size}
	strips := around(all, s.content)
	if border != nil {
		if err := s.newBorder(strips); err != nil {
			s.canvas.End(nil)
			return err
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
	t, err := s.canvas.End(func(f *device.Frame) {
		parts := []present.Part{{Texture: s.canvas.Texture(), From: image.Rectangle{Max: s.content.Size()}, At: s.content.Min}}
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
			parts = append(parts, present.Part{Texture: x, From: from, At: r.Min})
		}
		s.chain.Copy(f, p, damage, parts...)
	})
	if err != nil {
		return s.problem(err)
	}
	if err := s.chain.Attach(p, t); err != nil {
		return err
	}
	s.whole, s.worked = true, true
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

func (s *surface) Drop() {
	s.picture = nil
	s.canvas.End(nil)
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
	s.drop()
}
