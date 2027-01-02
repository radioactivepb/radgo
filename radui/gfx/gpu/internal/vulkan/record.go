//go:build linux && (amd64 || arm64)

package vulkan

import (
	"image"
	"unsafe"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// recorder writes a frame's operations into its command buffer.
type recorder struct {
	d        *Device
	f        *frame
	b        *chelper.Batch
	at, len  [3]int // where the streams are in the staging buffer
	barriers []imageMemoryBarrier
	from, to uint32 // stages of the barriers
}

// want makes sure that t can be used for u. The barriers are collected.
func (r *recorder) want(t *texture, u use) {
	old := t.use
	if old.layout == u.layout && !old.write && !u.write {
		if old.stage&u.stage == u.stage {
			return
		}
		u.stage |= old.stage // the next write waits for all of them
		u.access |= old.access
	}
	src := uint32(0)
	if old.write {
		src = old.access
	}
	from, to := uint32(familyIgnored), uint32(familyIgnored)
	if old.foreign != u.foreign && old.layout != layoutUndefined {
		from, to = r.d.family, familyForeign
		if t.lent && !t.dmaBuf {
			to = familyExternal
		}
		if old.foreign {
			from, to = to, from
		}
	}
	r.barriers = append(r.barriers, imageMemoryBarrier{
		SType: 45, SrcAccessMask: src, DstAccessMask: u.access, OldLayout: old.layout, NewLayout: u.layout,
		SrcQueueFamilyIndex: from, DstQueueFamilyIndex: to, Image: t.image, SubresourceRange: wholeImage,
	})
	r.from |= max(old.stage, stageTop)
	r.to |= u.stage
	t.use = u
}

func (r *recorder) flush() {
	if len(r.barriers) == 0 {
		return
	}
	p, s := chelper.Slice[imageMemoryBarrier](r.b, len(r.barriers))
	copy(s, r.barriers)
	r.b.Call(r.d.dv.CmdPipelineBarrier, r.f.cb, uint64(r.from), uint64(r.to), 0, 0, 0, 0, 0, uint64(len(s)), uint64(p))
	r.barriers, r.from, r.to = r.barriers[:0], 0, 0
}

var colorLayer = imageSubresourceLayers{AspectMask: aspectColor, LayerCount: 1}

// early carries out the early uploads, with one call for neighbours in the
// list that go to the same texture.
func (r *recorder) early(us []device.Upload) {
	for len(us) > 0 {
		n := 1
		for n < len(us) && us[n].Texture == us[0].Texture {
			n++
		}
		r.uploads(us[:n])
		us = us[n:]
	}
}

func (r *recorder) upload(u device.Upload) {
	one := [1]device.Upload{u}
	r.uploads(one[:])
}

// uploads copies from the staging buffer to one texture. The areas don't
// overlap.
func (r *recorder) uploads(us []device.Upload) {
	t := us[0].Texture.(*texture)
	r.want(t, useUpload)
	r.flush()
	p, s := chelper.Slice[bufferImageCopy](r.b, len(us))
	if s == nil {
		return // Run reports it
	}
	for i, u := range us {
		s[i] = bufferImageCopy{
			BufferOffset: uint64(r.at[2] + u.Offset), ImageSubresource: colorLayer,
			ImageOffset: [3]int32{int32(u.Rect.Min.X), int32(u.Rect.Min.Y), 0},
			ImageExtent: [3]uint32{uint32(u.Rect.Dx()), uint32(u.Rect.Dy()), 1},
		}
	}
	r.b.Call(r.d.dv.CmdCopyBufferToImage, r.f.cb, r.f.staging.handle, t.image, layoutTransferDst, uint64(len(s)), uint64(p))
}

func (r *recorder) copy(c device.Copy) {
	src, dst := c.Src.(*texture), c.Dst.(*texture)
	from, to := uint64(layoutTransferSrc), uint64(layoutTransferDst)
	if src == dst {
		r.want(src, use{layoutGeneral, stageTransfer, accessTransferRead | accessTransferWrite, true, false})
		from, to = layoutGeneral, layoutGeneral
	} else {
		r.want(src, useCopy)
		r.want(dst, useUpload)
	}
	r.flush()
	p, s := chelper.New[imageCopy](r.b)
	*s = imageCopy{
		SrcSubresource: colorLayer, SrcOffset: [3]int32{int32(c.Rect.Min.X), int32(c.Rect.Min.Y), 0},
		DstSubresource: colorLayer, DstOffset: [3]int32{int32(c.At.X), int32(c.At.Y), 0},
		Extent: [3]uint32{uint32(c.Rect.Dx()), uint32(c.Rect.Dy()), 1},
	}
	r.b.Call(r.d.dv.CmdCopyImage, r.f.cb, src.image, from, dst.image, to, 1, uint64(p))
}

func (r *recorder) pass(p *device.Pass) {
	d, b, cb := r.d, r.b, r.f.cb
	target := p.Target.(*texture)
	for _, w := range p.Draws {
		for _, t := range w.Textures {
			if t, ok := t.(*texture); ok {
				r.want(t, t.sampled())
			}
		}
	}
	if len(p.Draws) > 0 {
		r.want(d.dummy, useSampled)
	}
	if p.Load != device.Keep {
		target.use.layout = layoutUndefined // what it holds isn't needed
	}
	r.want(target, useTarget)
	r.flush()

	r.begin(target, p.Load, p.Color)
	var last device.Draw
	first := true
	for _, w := range p.Draws {
		clip := w.Clip.Intersect(image.Rectangle{Max: target.size})
		if clip.Empty() || w.Count == 0 {
			continue
		}
		if first || w.Shader != last.Shader || w.Blend != last.Blend {
			b.Call(d.dv.CmdBindPipeline, cb, 0, d.pipelines[pipelineKey{w.Shader, w.Blend, target.format}])
		}
		if first || w.Textures != last.Textures {
			r.descriptors(w)
		}
		if first || clip != last.Clip {
			sp, s := chelper.New[rect2D](b)
			*s = rect2D{int32(clip.Min.X), int32(clip.Min.Y), uint32(clip.Dx()), uint32(clip.Dy())}
			b.Call(d.dv.CmdSetScissor, cb, 0, 1, uint64(sp))
		}
		if first || w.Args != last.Args {
			pp, c := chelper.New[pushConstants](b)
			*c = pushConstants{[2]float32{float32(target.size.X), float32(target.size.Y)}, w.Args}
			b.Call(d.dv.CmdPushConstants, cb, d.layout, shaderVertex|shaderFragment, 0, uint64(unsafe.Sizeof(*c)), uint64(pp))
		}
		b.Call(d.dv.CmdDraw, cb, 4, uint64(w.Count), 0, uint64(w.First))
		last, first = w, false
		last.Clip = clip
	}
	b.Call(d.dv.CmdEndRendering, cb)
}

// begin begins a pass on all of target. The barriers are done.
func (r *recorder) begin(target *texture, load device.Load, color [4]float32) {
	d, b := r.d, r.b
	w, h := target.size.X, target.size.Y
	ap, a := chelper.New[renderingAttachmentInfo](b)
	*a = renderingAttachmentInfo{
		SType: 1000044001, ImageView: target.view, ImageLayout: layoutColor,
		LoadOp: [...]uint32{device.Keep: 0, device.Clear: 1, device.Discard: 2}[load], ClearValue: color,
	}
	ip, info := chelper.New[renderingInfo](b)
	*info = renderingInfo{
		SType: 1000044000, RenderArea: rect2D{Width: uint32(w), Height: uint32(h)}, LayerCount: 1,
		ColorAttachmentCount: 1, PColorAttachments: ap,
	}
	b.Call(d.dv.CmdBeginRendering, r.f.cb, uint64(ip))
	vp, v := chelper.New[viewport](b)
	*v = viewport{Width: float32(w), Height: float32(h), MaxDepth: 1}
	b.Call(d.dv.CmdSetViewport, r.f.cb, 0, 1, uint64(vp))
}

func (r *recorder) descriptors(w device.Draw) {
	d, b := r.d, r.b
	wp, writes := chelper.Slice[writeDescriptorSet](b, 2+device.Slots)
	bp, bufs := chelper.Slice[descriptorBufferInfo](b, 2)
	mp, imgs := chelper.Slice[descriptorImageInfo](b, device.Slots)
	for i := range bufs {
		bufs[i] = descriptorBufferInfo{Buffer: r.f.staging.handle, Offset: uint64(r.at[i]), Range: uint64(r.len[i])}
		writes[i] = writeDescriptorSet{
			SType: 35, DstBinding: uint32(i), DescriptorCount: 1, DescriptorType: descriptorStorageBuffer,
			PBufferInfo: bp + ptr(i)*ptr(unsafe.Sizeof(bufs[0])),
		}
	}
	for i := range imgs {
		t := d.dummy
		if x := w.Textures[i]; x != nil {
			t = x.(*texture)
		}
		imgs[i] = descriptorImageInfo{ImageView: t.view, ImageLayout: t.sampled().layout}
		writes[2+i] = writeDescriptorSet{
			SType: 35, DstBinding: uint32(2 + i), DescriptorCount: 1, DescriptorType: descriptorSampledImage,
			PImageInfo: mp + ptr(i)*ptr(unsafe.Sizeof(imgs[0])),
		}
	}
	b.Call(d.dv.CmdPushDescriptorSetKHR, r.f.cb, 0, d.layout, 0, uint64(len(writes)), uint64(wp))
}
