//go:build windows

package d3d11

import (
	"errors"
	"fmt"
	"image"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// maxStream is the most bytes that a buffer has on every card.
const maxStream = 128 << 20

// texture returns the device's part of a texture that a frame uses.
func (d *Device) texture(t device.Texture) (*texture, error) {
	if x, ok := t.(*texture); ok && x.d == d && !x.freed {
		return x, nil
	}
	return nil, errors.New("d3d11: a texture that is missing, freed or another device's")
}

func (d *Device) checkUpload(f *device.Frame, u device.Upload) error {
	t, err := d.texture(u.Texture)
	if err != nil {
		return err
	}
	if t.image == 0 || !inside(t, u.Rect) || u.Offset < 0 || u.Offset%4 != 0 || u.Offset > f.Texels.Len()-u.Rect.Dx()*u.Rect.Dy()*t.format.Size() {
		return fmt.Errorf("d3d11: an upload to %v of a texture of %v", u.Rect, t.size)
	}
	return nil
}

func inside(t *texture, r image.Rectangle) bool {
	return !r.Empty() && r.In(image.Rectangle{Max: t.size})
}

// check finds the mistakes in a frame. With some of them Direct3D would
// read or write memory that isn't the frame's.
func (d *Device) check(f *device.Frame) error {
	for _, s := range []*device.Stream{&f.Instances, &f.Paints} {
		if s.Len() > maxStream {
			return fmt.Errorf("d3d11: %d bytes of instances or paints, the card takes %d", s.Len(), maxStream)
		}
	}
	for _, u := range f.Early {
		if err := d.checkUpload(f, u); err != nil {
			return err
		}
	}
	for _, o := range f.Ops {
		var err error
		switch {
		case o.Pass != nil:
			err = d.checkPass(f, o.Pass)
		case o.Run != nil:
			err = d.checkRun(f, o.Run)
		case o.Copy.Dst != nil:
			err = d.checkCopy(o.Copy)
		default:
			err = d.checkUpload(f, o.Upload)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (d *Device) checkCopy(c device.Copy) error {
	dst, err := d.texture(c.Dst)
	if err != nil {
		return err
	}
	src, err := d.texture(c.Src)
	if err != nil {
		return err
	}
	to := image.Rectangle{Min: c.At, Max: c.At.Add(c.Rect.Size())}
	if src.image == 0 || dst.image == 0 || !inside(src, c.Rect) || !inside(dst, to) || src.format != dst.format || src == dst && to.Overlaps(c.Rect) {
		return fmt.Errorf("d3d11: a copy of %v to %v", c.Rect, c.At)
	}
	return nil
}

func (d *Device) checkPass(f *device.Frame, p *device.Pass) error {
	target, err := d.texture(p.Target)
	if err != nil {
		return err
	}
	if target.target == 0 || p.Load > device.Discard {
		return errors.New("d3d11: a pass on a texture that is no target, or with a wrong Load")
	}
	n := f.Instances.Len() / device.InstanceSize
	for i := range p.Draws {
		w := &p.Draws[i]
		if w.First < 0 || w.Count < 0 || w.First > n || w.Count > n-w.First {
			return fmt.Errorf("d3d11: a draw of the %d instances from %d on, of %d", w.Count, w.First, n)
		}
		if w.Shader >= device.NumShaders || pixelShaders[w.Shader] == "" || w.Blend.Src >= device.NumFactors || w.Blend.Dst >= device.NumFactors {
			return errors.New("d3d11: a draw with an unknown shader or blend")
		}
		for _, t := range w.Textures {
			if t == nil {
				continue
			}
			x, err := d.texture(t)
			if err != nil {
				return err
			}
			if x == target {
				return errors.New("d3d11: a draw reads its own target")
			}
		}
	}
	return nil
}
