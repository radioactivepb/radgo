//go:build linux && (amd64 || arm64)

package gpu

import (
	"errors"
	"fmt"
	"image"
	"os"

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
		if os.Getenv("RADUI_GPU") == "off" {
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

// A lost card is opened again so many times.
const reopenings = 2

// screen and chain are what is needed of a [present.Display] and a
// [present.Chain], and openCard is how the card is opened. Tests have
// others: the real ones need a graphics card that makes dma-bufs.
type screen interface {
	Card() (uint64, error)
	NewChain(card present.Card, s *wayland.Surface, translucent bool) (chain, error)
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
	users   int // windows, and the display
}

func (e *engine) drop() {
	if e.users--; e.users == 0 {
		e.painter.Close()
		e.card.Close()
	}
}

// open opens the card in the background and takes it when it is there.
func (d *display) open() error {
	if d.engine != nil && d.engine.card.Err() != nil {
		d.engine.drop()
		d.engine = nil
	}
	if d.engine != nil || d.err != nil {
		return d.err
	}
	if d.opening == nil {
		if d.opens > reopenings {
			d.err = unsupported(errors.New("the graphics card was lost too often"))
			return d.err
		}
		number, err := d.show.Card()
		if err != nil {
			return err
		}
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
	return &surface{engine: d.engine, chain: chain, options: o}, nil
}

// surface draws a window.
type surface struct {
	*engine
	chain   chain
	options render.WindowOptions
	canvas  *paint.Canvas
	picture *present.Picture // that the frame goes to, nil outside of frames
	content image.Rectangle
	border  device.Texture // or nil
	whole   bool           // the canvas has the last frame shown
	kept    bool           // whole when the frame began
}

// frame is the canvas during a frame.
type frame struct {
	*paint.Canvas
	kept bool
}

func (f frame) Kept() bool { return f.kept }

func (s *surface) problem(err error) error {
	if errors.Is(err, present.ErrUnsupported) {
		return unsupported(err)
	}
	return err
}

func (s *surface) Ready(size image.Point) (bool, error) {
	if err := s.card.Err(); err != nil {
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
		return nil, err
	}
	s.picture, s.content = p, content
	s.kept, s.whole = s.whole, false
	return &frame{s.canvas, s.kept}, nil
}

func (s *surface) End(damage []image.Rectangle, border *gfx.Surface) error {
	p := s.picture
	s.picture = nil
	all := image.Rectangle{Max: p.Size}
	if border != nil && (s.border == nil || s.border.Size() != p.Size) {
		if s.border != nil {
			s.border.Free()
		}
		var err error
		if s.border, err = s.card.NewTexture(device.BGRA8, p.Size.X, p.Size.Y, false); err != nil {
			s.border = nil
			s.canvas.End(nil)
			return err
		}
	}
	if damage == nil || !s.kept || border != nil {
		damage = []image.Rectangle{all}
	} else {
		for i, r := range damage {
			damage[i] = r.Add(s.content.Min).Intersect(s.content)
		}
	}
	t, err := s.canvas.End(func(f *device.Frame) {
		if border != nil {
			to := f.Upload(s.border, all, false)
			for y := range p.Size.Y {
				copy(to[y*p.Size.X*4:][:p.Size.X*4], border.Pix[y*border.Stride:])
			}
		}
		parts := []present.Part{{Texture: s.canvas.Texture(), From: image.Rectangle{Max: s.content.Size()}, At: s.content.Min}}
		if s.border != nil {
			for _, r := range around(all, s.content) {
				parts = append(parts, present.Part{Texture: s.border, From: r, At: r.Min})
			}
		}
		s.chain.Copy(f, p, damage, parts...)
	})
	if err != nil {
		return err
	}
	if err := s.chain.Attach(p, t); err != nil {
		return err
	}
	s.whole = true
	return nil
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
	if s.border != nil {
		s.border.Free()
	}
	s.drop()
}
