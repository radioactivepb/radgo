//go:build windows

package d3d11

import (
	"image"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// memory returns n bytes of memory that isn't Go's.
func memory(at uintptr, n int) []byte { return unsafe.Slice(win32.FromLParam[byte](at), n) }

// draw carries out the frame's operations.
func (d *Device) draw(f *device.Frame) error {
	if err := d.fill(instances, f.Instances.Bytes()); err != nil {
		return err
	}
	if err := d.fill(paints, f.Paints.Bytes()); err != nil {
		return err
	}
	a := &d.args
	// Whoever shows the frames uses the context too, so nothing is known
	// of its state.
	d.ctx.call(ctxClearState)
	d.ctx.call(ctxIASetInputLayout, uintptr(d.layout))
	d.ctx.call(ctxIASetTopology, topologyStrip)
	a.buffer, a.stride, a.offset = d.streams[instances].buffer, device.InstanceSize, 0
	d.ctx.call(ctxIASetVertexBuffers, 0, 1, uintptr(unsafe.Pointer(&a.buffer)), uintptr(unsafe.Pointer(&a.stride)), uintptr(unsafe.Pointer(&a.offset)))
	d.ctx.call(ctxVSSetShader, uintptr(d.vertex), 0, 0)
	a.buffer = d.sizes
	d.ctx.call(ctxVSSetConstantBuffers, 0, 1, uintptr(unsafe.Pointer(&a.buffer)))
	d.ctx.call(ctxPSSetConstantBuffers, 0, 1, uintptr(unsafe.Pointer(&a.buffer)))
	d.ctx.call(ctxRSSetState, uintptr(d.raster))

	texels := f.Texels.Bytes()
	for _, u := range f.Early {
		d.upload(u, texels)
	}
	var has push // what the constant buffer has
	for _, o := range f.Ops {
		switch {
		case o.Pass != nil:
			if err := d.pass(o.Pass, &has); err != nil {
				return err
			}
		case o.Run != nil:
			if err := d.run(o.Run, f.Paints.Bytes()); err != nil {
				return err
			}
		case o.Copy.Dst != nil:
			d.copyPart(o.Copy.Dst.(*texture).image, o.Copy.At, o.Copy.Src.(*texture).image, o.Copy.Rect)
		default:
			d.upload(o.Upload, texels)
		}
	}
	d.ctx.call(ctxClearState) // and forget the textures
	return nil
}

func (d *Device) upload(u device.Upload, texels []byte) {
	t := u.Texture.(*texture)
	b := &d.args.from
	*b = box{Left: uint32(u.Rect.Min.X), Top: uint32(u.Rect.Min.Y), Right: uint32(u.Rect.Max.X), Bottom: uint32(u.Rect.Max.Y), Back: 1}
	d.ctx.call(ctxUpdateSubresource, uintptr(t.image), 0, uintptr(unsafe.Pointer(b)), uintptr(unsafe.Pointer(&texels[u.Offset])), uintptr(u.Rect.Dx()*t.format.Size()), 0)
}

func (d *Device) pass(p *device.Pass, has *push) error {
	a := &d.args
	target := p.Target.(*texture)
	// A texture can't be bound to be drawn on and to be read at once.
	a.resource = [resources]object{}
	d.ctx.call(ctxPSSetShaderResources, 0, resources, uintptr(unsafe.Pointer(&a.resource)))
	a.target = target.target
	d.ctx.call(ctxOMSetRenderTargets, 1, uintptr(unsafe.Pointer(&a.target)), 0)
	switch p.Load {
	case device.Clear:
		a.color = p.Color
		d.ctx.call(ctxClearRenderTargetView, uintptr(target.target), uintptr(unsafe.Pointer(&a.color)))
	case device.Discard:
		d.ctx.call(ctxDiscardView, uintptr(target.target))
	}
	if len(p.Draws) == 0 {
		return nil
	}
	a.view = viewport{W: float32(target.size.X), H: float32(target.size.Y), MaxDepth: 1}
	d.ctx.call(ctxRSSetViewports, 1, uintptr(unsafe.Pointer(&a.view)))
	var last device.Draw
	first := true
	for _, w := range p.Draws {
		clip := w.Clip.Intersect(image.Rectangle{Max: target.size})
		if clip.Empty() || w.Count == 0 {
			continue
		}
		if c := (push{[2]float32{float32(target.size.X), float32(target.size.Y)}, w.Args}); c != *has {
			if err := d.write(d.sizes, unsafe.Slice((*byte)(unsafe.Pointer(&c)), unsafe.Sizeof(c))); err != nil {
				return err
			}
			*has = c
		}
		if first || w.Shader != last.Shader {
			d.ctx.call(ctxPSSetShader, uintptr(d.pixel[w.Shader]), 0, 0)
		}
		if first || w.Blend != last.Blend {
			b, err := d.blend(w.Blend)
			if err != nil {
				return err
			}
			d.ctx.call(ctxOMSetBlendState, uintptr(b), 0, 0xffffffff)
		}
		if first || w.Textures != last.Textures {
			for i, t := range w.Textures {
				a.resource[i] = 0
				if t != nil {
					a.resource[i] = t.(*texture).view
				}
			}
			a.resource[device.Slots] = d.streams[paints].view
			d.ctx.call(ctxPSSetShaderResources, 0, resources, uintptr(unsafe.Pointer(&a.resource)))
		}
		if first || clip != last.Clip {
			a.clip = rect{int32(clip.Min.X), int32(clip.Min.Y), int32(clip.Max.X), int32(clip.Max.Y)}
			d.ctx.call(ctxRSSetScissorRects, 1, uintptr(unsafe.Pointer(&a.clip)))
		}
		d.ctx.call(ctxDrawInstanced, 4, uintptr(w.Count), 0, uintptr(w.First))
		last, first = w, false
		last.Clip = clip
	}
	return nil
}

// The factors for colours, and for the alpha, where Direct3D doesn't take
// those of a colour.
var factors = [device.NumFactors][2]uint32{
	device.Zero: {1, 1}, device.One: {2, 2}, device.SrcAlpha: {5, 5}, device.OneMinusSrcAlpha: {6, 6},
	device.DstAlpha: {7, 7}, device.OneMinusDstAlpha: {8, 8}, device.OneMinusSrc1Color: {17, 19},
}

// blend returns the state for b, and makes it the first time.
func (d *Device) blend(b device.Blend) (object, error) {
	if x, ok := d.blends[b]; ok {
		return x, nil
	}
	var desc blendDesc
	t := &desc.Targets[0]
	src, dst := factors[b.Src], factors[b.Dst]
	*t = struct{ Enable, Src, Dst, Op, SrcAlpha, DstAlpha, OpAlpha, Mask uint32 }{1, src[0], dst[0], 1, src[1], dst[1], 1, 15}
	if b == device.Replace {
		t.Enable = 0
	}
	var x object
	if err := d.dev.try("CreateBlendState", devCreateBlendState, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&x))); err != nil {
		return 0, d.problem(err)
	}
	d.blends[b] = x
	return x, nil
}
