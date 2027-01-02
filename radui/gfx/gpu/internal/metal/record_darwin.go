//go:build arm64

package metal

import (
	"errors"
	"image"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/objc"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// recorder writes a frame's operations into its command buffer. Metal looks
// after the order of what reads and writes a texture by itself.
type recorder struct {
	d      *Device
	f      *frame
	buffer objc.ID   // the MTLCommandBuffer
	before []objc.ID // those of the frame that are committed, held for its ticket
	blit   objc.ID   // the MTLBlitCommandEncoder in use, or 0

	// Arguments that go by their address.
	at, to size // an MTLOrigin
	size   size
	clip   area
	target [2]float32
	args   [6]uint32
}

// record writes and commits the command buffer, and makes the frame's
// ticket. d.mu is held, and there is an autorelease pool.
func (d *Device) record(f *frame, end func(*recorder)) (err error) {
	c, s := &d.call, &d.sel
	r := &recorder{d: d, f: f, buffer: c.msg(d.queue, s.CommandBuffer)}
	if r.buffer == 0 {
		return d.fail(errors.New("no command buffer"))
	}
	defer func() {
		if err != nil {
			for _, b := range r.before {
				b.Release()
			}
		}
	}()
	for _, u := range f.f.Early {
		r.upload(u)
	}
	for _, o := range f.f.Ops {
		switch {
		case o.Pass != nil:
			if err := r.pass(o.Pass); err != nil {
				return err // what isn't committed isn't drawn
			}
		case o.Run != nil:
			if err := r.run(o.Run); err != nil {
				return err
			}
		case o.Copy.Dst != nil:
			r.copy(o.Copy)
		default:
			r.upload(o.Upload)
		}
	}
	if end != nil {
		end(r)
	}
	r.endBlit()
	d.serial++
	c.msg(r.buffer, s.EncodeSignal, uintptr(d.event), uintptr(d.serial))
	f.ticket = &ticket{d: d, value: d.serial, event: c.msg(d.event, s.Retain), buffer: c.msg(r.buffer, s.Retain), before: r.before}
	c.msg(r.buffer, s.Commit)
	return nil
}

// copies returns the encoder for copies.
func (r *recorder) copies() objc.ID {
	if r.blit == 0 {
		r.blit = r.d.call.msg(r.buffer, r.d.sel.BlitEncoder)
	}
	return r.blit
}

func (r *recorder) endBlit() {
	if r.blit != 0 {
		r.d.call.msg(r.blit, r.d.sel.EndEncoding)
		r.blit = 0
	}
}

func origin(p image.Point) size { return size{uint(p.X), uint(p.Y), 0} }
func extent(p image.Point) size { return size{uint(p.X), uint(p.Y), 1} }

func (r *recorder) upload(u device.Upload) {
	t, c := u.Texture.(*texture), &r.d.call
	e := r.copies()
	r.size, r.to = extent(u.Rect.Size()), origin(u.Rect.Min)
	row := u.Rect.Dx() * t.format.Size()
	c.to(e, r.d.sel.CopyToTexture).
		Int(uintptr(r.f.buffers[texels])).Int(uintptr(u.Offset)).Int(uintptr(row)).Int(uintptr(row * u.Rect.Dy())).Ptr(unsafe.Pointer(&r.size)).
		Int(uintptr(t.image)).Int(0).Int(0).Ptr(unsafe.Pointer(&r.to))
	c.send()
}

func (r *recorder) copy(p device.Copy) {
	c := &r.d.call
	e := r.copies()
	r.at, r.size, r.to = origin(p.Rect.Min), extent(p.Rect.Size()), origin(p.At)
	c.to(e, r.d.sel.CopyTexture).
		Int(uintptr(p.Src.(*texture).image)).Int(0).Int(0).Ptr(unsafe.Pointer(&r.at)).Ptr(unsafe.Pointer(&r.size)).
		Int(uintptr(p.Dst.(*texture).image)).Int(0).Int(0).Ptr(unsafe.Pointer(&r.to))
	c.send()
}

// read copies a part of a texture to a buffer.
func (r *recorder) read(t *texture, from image.Rectangle, buffer objc.ID, row int) {
	c := &r.d.call
	e := r.copies()
	r.at, r.size = origin(from.Min), extent(from.Size())
	c.to(e, r.d.sel.CopyToBuffer).
		Int(uintptr(t.image)).Int(0).Int(0).Ptr(unsafe.Pointer(&r.at)).Ptr(unsafe.Pointer(&r.size)).
		Int(uintptr(buffer)).Int(0).Int(uintptr(row)).Int(uintptr(row * from.Dy()))
	c.send()
}

var loads = [...]uintptr{device.Keep: loadLoad, device.Clear: loadClear, device.Discard: loadDontCare}

func (r *recorder) pass(p *device.Pass) error {
	r.endBlit()
	d, c, s := r.d, &r.d.call, &r.d.sel
	target := p.Target.(*texture)
	desc := c.msg(objc.Class("MTLRenderPassDescriptor"), s.PassDescriptor)
	a := c.msg(c.msg(desc, s.ColorAttachments), s.At, 0)
	c.msg(a, s.SetTexture, uintptr(target.image))
	c.msg(a, s.SetLoadAction, loads[p.Load])
	c.msg(a, s.SetStoreAction, storeStore)
	if p.Load == device.Clear {
		c.to(a, s.SetClearColor).Float(float64(p.Color[0])).Float(float64(p.Color[1])).Float(float64(p.Color[2])).Float(float64(p.Color[3]))
		c.send()
	}
	e := c.msg(r.buffer, s.RenderEncoder, uintptr(desc))
	if e == 0 {
		return d.fail(errors.New("no encoder for a pass"))
	}
	defer c.msg(e, s.EndEncoding)

	var last device.Draw
	first := true
	for i := range p.Draws {
		w := &p.Draws[i]
		clip := w.Clip.Intersect(image.Rectangle{Max: target.size})
		if clip.Empty() || w.Count == 0 {
			continue
		}
		if first {
			r.target = [2]float32{float32(target.size.X), float32(target.size.Y)}
			c.to(e, s.SetVertexBytes).Ptr(unsafe.Pointer(&r.target)).Int(unsafe.Sizeof(r.target)).Int(1)
			c.send()
			c.msg(e, s.SetVertexBuffer, uintptr(r.f.buffers[instances]), 0, 0)
			words := r.f.buffers[paints]
			if words == 0 {
				words = d.nothing
			}
			c.msg(e, s.SetFragmentBuffer, uintptr(words), 0, 0)
		}
		if first || w.Shader != last.Shader || w.Blend != last.Blend {
			c.msg(e, s.SetPipeline, uintptr(d.pipelines[pipelineKey{w.Shader, w.Blend, target.format}]))
		}
		if first || w.Args != last.Args {
			r.args = w.Args
			c.to(e, s.SetFragmentBytes).Ptr(unsafe.Pointer(&r.args)).Int(unsafe.Sizeof(r.args)).Int(1)
			c.send()
		}
		for i, t := range w.Textures {
			if first || t != last.Textures[i] {
				x := d.dummy
				if t != nil {
					x = t.(*texture)
				}
				c.msg(e, s.SetFragmentTexture, uintptr(x.image), uintptr(i))
			}
		}
		if first || clip != last.Clip {
			r.clip = area{uint(clip.Min.X), uint(clip.Min.Y), uint(clip.Dx()), uint(clip.Dy())}
			c.to(e, s.SetScissor).Ptr(unsafe.Pointer(&r.clip))
			c.send()
		}
		c.msg(e, s.Draw, triangleStrip, 0, 4, uintptr(w.Count), uintptr(w.First))
		last, first = *w, false
		last.Clip = clip
	}
	return nil
}
