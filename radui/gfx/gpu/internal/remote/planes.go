//go:build windows || (darwin && arm64)

package remote

import (
	"errors"
	"fmt"
	"image"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// opPlanes has the token of a decoder's memory, and for each of its two planes
// a texture's number, its format and its size.

var _ device.Sharer = (*Device)(nil)

// Planes implements [device.Sharer].
func (d *Device) Planes(p vidframe.Shared, formats [2]device.Format) (ts [2]device.Texture, err error) {
	if p.Card != d.info.Card {
		return ts, errors.New("remote: the frame is on another card")
	}
	for i, s := range p.Sizes {
		if s.X <= 0 || s.Y <= 0 || s.X > d.info.MaxTexture || s.Y > d.info.MaxTexture || !d.info.Has(formats[i]) {
			return ts, fmt.Errorf("remote: a plane of %d x %d", s.X, s.Y)
		}
	}
	h, done, err := lendable(p)
	if err != nil {
		return ts, err
	}
	defer done()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return ts, d.err
	}
	token, err := d.pass(h)
	if err != nil {
		return ts, err
	}
	var b Body
	b.U64(token)
	var made [2]*texture
	for i := range made {
		made[i] = d.newTexture(formats[i], p.Sizes[i], false)
		b.U32(made[i].id, uint32(formats[i]))
		b.Int(p.Sizes[i].X, p.Sizes[i].Y)
	}
	if err := d.callTexture(opPlanes, b, made[:]...); err != nil {
		return ts, err
	}
	return [2]device.Texture{made[0], made[1]}, nil
}

// Refilled implements [device.Sharer]. The systems with helpers see to it.
func (d *Device) Refilled([2]device.Texture) {}

// planes is the helper's side of Planes.
func (s *Server) planes(r *Reader) error {
	token := r.U64()
	var ids [2]uint32
	var formats [2]device.Format
	var sizes [2]image.Point
	for i := range ids {
		ids[i], formats[i], sizes[i] = r.U32(), device.Format(r.U32()), r.Point()
	}
	h, done, err := s.lent(token)
	if err != nil {
		return err
	}
	defer done() // the textures hold the memory
	d, ok := s.dev.(device.Sharer)
	if !ok {
		return errors.New("remote: the card has no planes of others")
	}
	ts, err := d.Planes(vidframe.Shared{Handle: h, Card: s.dev.Info().Card, Sizes: sizes}, formats)
	if err != nil {
		return err
	}
	for i, t := range ts {
		s.SetTexture(ids[i], t)
	}
	return nil
}
