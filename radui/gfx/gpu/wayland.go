//go:build linux && (amd64 || arm64)

package gpu

import (
	"image"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/present"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/vulkan"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// openCard opens the card with the number that Linux gave it.
var openCard = func(number uint64) (device.Device, error) {
	d, err := vulkan.Open(vulkan.Options{Card: number})
	if err != nil {
		return nil, err // not a nil *vulkan.Device
	}
	return d, nil
}

func (r *Renderer) setup() {
	all := newCards()
	r.inside.Wayland = func(reg *wayland.Registry) render.Display {
		d := &waylandDisplay{display: display{cards: all, cacheBytes: r.cacheBytes, wake: reg.Conn().Wake}}
		if d.err = turnedOff(); d.err != nil {
			return d
		}
		if p, err := present.NewDisplay(reg); err != nil {
			d.err = unsupported(err)
		} else {
			d.show, d.present = p, p
		}
		return d
	}
}

// waylandDisplay draws the windows of a connection.
type waylandDisplay struct {
	display
	present *present.Display
}

func (d *waylandDisplay) NewWindow(s *wayland.Surface, o render.WindowOptions) (render.Window, error) {
	return d.newWindow(o, func(card device.Device) (chain, error) {
		c, err := d.present.NewChain(card.(present.Card), s, o.Translucent || o.Decorated)
		if err != nil {
			return nil, err
		}
		return waylandChain{c}, nil
	})
}

type waylandChain struct{ *present.Chain }

func (c waylandChain) Next(size image.Point) (picture, error) {
	p, err := c.Chain.Next(size)
	if p == nil {
		return nil, err // not a nil *present.Picture
	}
	return p, err
}

func (c waylandChain) Copy(f *device.Frame, p picture, damage []image.Rectangle, parts ...device.Part) {
	c.Chain.Copy(f, p.(*present.Picture), damage, parts...)
}

func (c waylandChain) Show(p picture, t device.Ticket) error {
	return c.Attach(p.(*present.Picture), t)
}
