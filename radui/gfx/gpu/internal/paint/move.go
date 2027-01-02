package paint

import (
	"image"
	"slices"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// MoveTo returns a canvas of p, which can be another device's, with the size
// and the pixels of c. c stays as it is, but what SaveBackdrop has kept isn't
// taken along. It goes through ordinary memory and waits for c's card.
func (c *Canvas) MoveTo(p *Painter) (*Canvas, error) {
	n, err := p.NewCanvas(c.size.X, c.size.Y)
	if err != nil {
		return nil, err
	}
	n.Opaque = c.Opaque
	if err := n.SetLight(c.light); err != nil {
		n.Close()
		return nil, err
	}
	if c.saved {
		if err := CopyTexture(p.dev, n.base.texture, c.p.dev, c.base.texture, c.size); err != nil {
			n.Close()
			return nil, err
		}
		n.base.filled, n.saved = true, true
		n.opaque.rows = slices.Clone(c.opaque.rows)
	}
	return n, nil
}

// CopyTexture copies the first pixels of from, a texture of the device old,
// to the texture to of new.
func CopyTexture(new device.Device, to device.Texture, old device.Device, from device.Texture, size image.Point) error {
	const most = 16 << 20 // bytes at once: a frame keeps its memory for a while
	stride := size.X * from.Format().Size()
	rows := max(most/max(stride, 1), 1)
	pix := make([]byte, stride*min(rows, size.Y))
	for y := 0; y < size.Y; y += rows {
		r := image.Rect(0, y, size.X, min(y+rows, size.Y))
		if err := old.Read(from, r, pix, stride); err != nil {
			return err
		}
		f, err := new.NewFrame()
		if err != nil {
			return err
		}
		copy(f.Upload(to, r, false), pix)
		if _, err := new.Submit(f); err != nil {
			return err
		}
	}
	return new.Err()
}
