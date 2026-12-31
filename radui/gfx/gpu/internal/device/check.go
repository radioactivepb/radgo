package device

import (
	"errors"
	"fmt"
	"image"
)

// Check finds the mistakes in a frame, for devices whose graphics API runs
// inside the app and would end it or touch memory that isn't the frame's.
// The function look says whether a texture can be drawn on, or returns an
// error if it can't be used at all, and known whether a program can be used
// for a format. maxStream is the most bytes that the
// instances and the paints may have.
func (f *Frame) Check(look func(Texture) (target bool, err error), known func(Program, Format) bool, maxStream int) error {
	c := checker{f, look}
	for _, s := range []*Stream{&f.Instances, &f.Paints} {
		if s.Len() > maxStream {
			return fmt.Errorf("device: %d bytes of instances or paints, the card takes %d", s.Len(), maxStream)
		}
	}
	for _, u := range f.Early {
		if err := c.upload(u); err != nil {
			return err
		}
	}
	for _, o := range f.Ops {
		var err error
		switch {
		case o.Pass != nil:
			err = c.pass(o.Pass)
		case o.Run != nil:
			err = o.Run.Check(look, known, f.Paints.Len())
		case o.Copy.Dst != nil:
			err = c.copy(o.Copy)
		default:
			err = c.upload(o.Upload)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type checker struct {
	f    *Frame
	look func(Texture) (bool, error)
}

func inside(t Texture, r image.Rectangle) bool {
	return !r.Empty() && r.In(image.Rectangle{Max: t.Size()})
}

func (c checker) upload(u Upload) error {
	if _, err := c.look(u.Texture); err != nil {
		return err
	}
	if !inside(u.Texture, u.Rect) || u.Offset < 0 || u.Offset%max(4, u.Texture.Format().Size()) != 0 ||
		u.Offset > c.f.Texels.Len()-u.Rect.Dx()*u.Rect.Dy()*u.Texture.Format().Size() {
		return fmt.Errorf("device: an upload to %v of a texture of %v", u.Rect, u.Texture.Size())
	}
	return nil
}

func (c checker) copy(p Copy) error {
	if _, err := c.look(p.Dst); err != nil {
		return err
	}
	if _, err := c.look(p.Src); err != nil {
		return err
	}
	to := image.Rectangle{Min: p.At, Max: p.At.Add(p.Rect.Size())}
	if !inside(p.Src, p.Rect) || !inside(p.Dst, to) || p.Src.Format() != p.Dst.Format() || p.Src == p.Dst && to.Overlaps(p.Rect) {
		return fmt.Errorf("device: a copy of %v to %v", p.Rect, p.At)
	}
	return nil
}

func (c checker) pass(p *Pass) error {
	target, err := c.look(p.Target)
	if err != nil {
		return err
	}
	if !target || p.Load > Discard {
		return errors.New("device: a pass on a texture that is no target, or with a wrong Load")
	}
	n := c.f.Instances.Len() / InstanceSize
	for i := range p.Draws {
		w := &p.Draws[i]
		if w.First < 0 || w.Count < 0 || w.First > n || w.Count > n-w.First {
			return fmt.Errorf("device: a draw of the %d instances from %d on, of %d", w.Count, w.First, n)
		}
		if w.Shader >= NumShaders || w.Blend.Src >= NumFactors || w.Blend.Dst >= NumFactors {
			return errors.New("device: a draw with an unknown shader or blend")
		}
		for _, t := range w.Textures {
			if t == nil {
				continue
			}
			if _, err := c.look(t); err != nil {
				return err
			}
			if t == p.Target {
				return errors.New("device: a draw reads its own target")
			}
		}
	}
	return nil
}
