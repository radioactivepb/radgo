//go:build linux && (amd64 || arm64)

package vulkan

import (
	"errors"
	"fmt"
	"image"
	"math/bits"
	"slices"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

var _ device.Sharer = (*Device)(nil)

// sampled returns how a draw uses t.
func (t *texture) sampled() use {
	if t.lent {
		return useLent
	}
	return useSampled
}

// Planes implements [device.Sharer] for memory that a decoder has on the same
// card. The images are made as vidframe.Shared says.
func (d *Device) Planes(s vidframe.Shared, formats [2]device.Format) (ts [2]device.Texture, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return ts, err
	}
	if !d.borrow || s.Card != d.info.Card {
		return ts, errors.New("vulkan: the frame is on another card")
	}
	var made [2]*texture
	for i := range made {
		if s.Buffers != nil {
			made[i], err = d.borrowBuffer(&s.Buffers[i], s.Sizes[i], formats[i])
		} else {
			made[i], err = d.borrowPlane(s, i, formats[i])
		}
		if err != nil {
			b := d.p.NewBatch()
			defer b.Free()
			for _, t := range made[:i] {
				d.destroy(b, dead{image: t.image, view: t.view, memory: t.memory})
			}
			d.run(b, 0)
			return ts, d.unborrowed(err)
		}
	}
	return [2]device.Texture{made[0], made[1]}, nil
}

// unborrowed sorts errors: a driver may refuse memory without being lost.
func (d *Device) unborrowed(err error) error {
	const deviceLost = -4
	var c *chelper.CallError
	if errors.Is(err, chelper.ErrEnded) || errors.As(err, &c) && c.Result == deviceLost {
		return d.fail(err)
	}
	return err
}

func (d *Device) borrowPlane(s vidframe.Shared, i int, f device.Format) (t *texture, err error) {
	size, m := s.Sizes[i], s.Memory[i]
	if size.X <= 0 || size.Y <= 0 || size.X > d.info.MaxTexture || size.Y > d.info.MaxTexture || !d.info.Has(f) || m.Type >= d.memory.MemoryTypeCount {
		return nil, fmt.Errorf("vulkan: a plane of %d x %d", size.X, size.Y)
	}
	b := d.p.NewBatch()
	defer b.Free()
	x := &texture{d: d, size: size, format: f, lent: true, use: use{layout: layoutGeneral, stage: stageTop, foreign: true}}
	defer func() {
		if err != nil {
			b.Reset()
			d.destroy(b, dead{image: x.image, view: x.view, memory: x.memory})
			d.run(b, 0)
		}
	}()
	ep, e := chelper.New[externalMemoryImageCreateInfo](b)
	*e = externalMemoryImageCreateInfo{SType: 1000072001, HandleTypes: opaqueFD}
	req, err := d.lentImage(b, x, imageCreateInfo{PNext: ep, Usage: usageTransferSrc | usageTransferDst | usageSampled})
	if err != nil {
		return nil, err
	}
	if req.Size > m.Size || req.MemoryTypeBits&(1<<m.Type) == 0 {
		return nil, errors.New("vulkan: the frame's memory doesn't fit")
	}
	fd, err := d.p.GiveFD(m.FD)
	if err != nil {
		return nil, err
	}
	return x, d.lentMemory(b, x, opaqueFD, fd, m.Size, m.Type)
}

// lentImage makes the image of t, which has no memory yet. info has what is
// special about it.
func (d *Device) lentImage(b *chelper.Batch, t *texture, info imageCreateInfo) (*memoryRequirements, error) {
	info.SType, info.ImageType, info.Format, info.Extent = 14, 1, formats[t.format], [3]uint32{uint32(t.size.X), uint32(t.size.Y), 1}
	info.MipLevels, info.ArrayLayers, info.Samples = 1, 1, 1
	ip, i := chelper.New[imageCreateInfo](b)
	*i = info
	hp, h := chelper.New[uint64](b)
	b.Call(d.dv.CreateImage, d.dev, uint64(ip), 0, uint64(hp)).Check()
	rp, req := chelper.New[memoryRequirements](b)
	b.Call(d.dv.GetImageMemoryRequirements, d.dev, 0, uint64(rp)).Load(1, hp)
	if err := d.run(b, 0); err != nil {
		return nil, err
	}
	t.image = *h
	return req, nil
}

// lentMemory gives t the memory that fd, a descriptor of the helper, stands for,
// and a view. The driver owns fd afterwards.
func (d *Device) lentMemory(b *chelper.Batch, t *texture, handle uint32, fd uint64, size uint64, kind uint32) error {
	dp, ded := chelper.New[memoryDedicatedAllocateInfo](b)
	*ded = memoryDedicatedAllocateInfo{SType: 1000127001, Image: t.image}
	mp, imp := chelper.New[importMemoryFdInfoKHR](b)
	*imp = importMemoryFdInfoKHR{SType: 1000074000, PNext: dp, HandleType: handle, Fd: int32(fd)}
	ap, a := chelper.New[memoryAllocateInfo](b)
	*a = memoryAllocateInfo{SType: 5, PNext: mp, AllocationSize: size, MemoryTypeIndex: kind}
	kp, k := chelper.New[uint64](b)
	b.Call(d.dv.AllocateMemory, d.dev, uint64(ap), 0, uint64(kp)).Check()
	if err := d.run(b, 0); err != nil {
		if !errors.Is(err, chelper.ErrEnded) { // the driver has it only if it took the memory
			b.Reset()
			b.CloseFD(fd)
			d.run(b, 0)
		}
		return err
	}
	t.memory = *k
	b.Call(d.dv.BindImageMemory, d.dev, t.image, t.memory, 0).Check()
	vp, v := chelper.New[imageViewCreateInfo](b)
	*v = imageViewCreateInfo{SType: 15, Image: t.image, ViewType: 1, Format: formats[t.format], SubresourceRange: wholeImage}
	wp, w := chelper.New[uint64](b)
	b.Call(d.dv.CreateImageView, d.dev, uint64(vp), 0, uint64(wp)).Check()
	if err := d.run(b, 0); err != nil {
		return err
	}
	t.view = *w
	return nil
}

// borrowBuffer makes a texture of a plane that another driver has in a dma-buf.
func (d *Device) borrowBuffer(m *vidframe.DMABuf, size image.Point, f device.Format) (t *texture, err error) {
	if !d.borrowBufs {
		return nil, errors.New("vulkan: the driver doesn't take dma-bufs")
	}
	if size.X <= 0 || size.Y <= 0 || size.X > d.info.MaxTexture || size.Y > d.info.MaxTexture || !d.info.Has(f) || m.Offset >= m.Size {
		return nil, fmt.Errorf("vulkan: a plane of %d x %d", size.X, size.Y)
	}
	b := d.p.NewBatch()
	defer b.Free()
	if err := d.canBorrow(b, m.Modifier, size, f); err != nil {
		return nil, err
	}
	b.Reset()
	x := &texture{d: d, size: size, format: f, lent: true, dmaBuf: true, use: use{layout: layoutGeneral, stage: stageTop, foreign: true}}
	defer func() {
		if err != nil {
			b.Reset()
			d.destroy(b, dead{image: x.image, view: x.view, memory: x.memory})
			d.run(b, 0)
		}
	}()
	lp, l := chelper.New[subresourceLayout](b)
	*l = subresourceLayout{Offset: m.Offset, RowPitch: m.Pitch}
	op, order := chelper.New[imageDrmFormatModifierExplicitCreateInfoEXT](b)
	*order = imageDrmFormatModifierExplicitCreateInfoEXT{SType: 1000158004, DrmFormatModifier: m.Modifier, DrmFormatModifierPlaneCount: 1, PPlaneLayouts: lp}
	ep, e := chelper.New[externalMemoryImageCreateInfo](b)
	*e = externalMemoryImageCreateInfo{SType: 1000072001, PNext: op, HandleTypes: dmaBuf}
	req, err := d.lentImage(b, x, imageCreateInfo{PNext: ep, Tiling: tilingModifier, Usage: usageSampled})
	if err != nil {
		return nil, err
	}
	need := *req
	fd, err := d.p.GiveFD(m.FD)
	if err != nil {
		return nil, err
	}
	b.Reset()
	pp, props := chelper.New[memoryFdPropertiesKHR](b)
	props.SType = 1000074001
	b.Call(d.dv.GetMemoryFdPropertiesKHR, d.dev, dmaBuf, fd, uint64(pp)).Check()
	err = d.run(b, 0)
	kinds := props.MemoryTypeBits & need.MemoryTypeBits
	if kind := uint32(bits.TrailingZeros32(kinds)); err == nil && (need.Size > m.Size || kind >= d.memory.MemoryTypeCount) {
		err = errors.New("vulkan: the frame's memory doesn't fit")
	}
	if err != nil {
		if !errors.Is(err, chelper.ErrEnded) {
			b.Reset()
			b.CloseFD(fd)
			d.run(b, 0)
		}
		return nil, err
	}
	b.Reset()
	return x, d.lentMemory(b, x, dmaBuf, fd, need.Size, uint32(bits.TrailingZeros32(kinds)))
}

// canBorrow asks the driver whether it can draw from a dma-buf with this order
// of samples.
func (d *Device) canBorrow(b *chelper.Batch, modifier uint64, size image.Point, f device.Format) error {
	ap, all := chelper.Slice[drmFormatModifierPropertiesEXT](b, maxModifiers)
	lp, list := chelper.New[drmFormatModifierPropertiesListEXT](b)
	*list = drmFormatModifierPropertiesListEXT{SType: 1000158000, DrmFormatModifierCount: maxModifiers, PDrmFormatModifierProperties: ap}
	pp, props := chelper.New[formatProperties2](b)
	*props = formatProperties2{SType: 1000059002, PNext: lp}
	b.Call(d.vk.GetPhysicalDeviceFormatProperties2, d.phys, uint64(formats[f]), uint64(pp))
	mp, mod := chelper.New[physicalDeviceImageDrmFormatModifierInfoEXT](b)
	*mod = physicalDeviceImageDrmFormatModifierInfoEXT{SType: 1000158002, DrmFormatModifier: modifier}
	ep, ext := chelper.New[physicalDeviceExternalImageFormatInfo](b)
	*ext = physicalDeviceExternalImageFormatInfo{SType: 1000071000, PNext: mp, HandleType: dmaBuf}
	ip, info := chelper.New[physicalDeviceImageFormatInfo2](b)
	*info = physicalDeviceImageFormatInfo2{SType: 1000059004, PNext: ep, Format: formats[f], Type: 1, Tiling: tilingModifier, Usage: usageSampled}
	op, external := chelper.New[externalImageFormatProperties](b)
	external.SType = 1000071001
	rp, limits := chelper.New[imageFormatProperties2](b)
	*limits = imageFormatProperties2{SType: 1000059003, PNext: op}
	r := b.Call(d.vk.GetPhysicalDeviceImageFormatProperties2, d.phys, uint64(ip), uint64(rp))
	if err := d.run(b, 0); err != nil {
		return err
	}
	n, err := chelper.Count(&list.DrmFormatModifierCount, maxModifiers)
	if err != nil {
		return err
	}
	const sampled, importable = 1, 4 // VK_FORMAT_FEATURE_SAMPLED_IMAGE_BIT, VK_EXTERNAL_MEMORY_FEATURE_IMPORTABLE_BIT
	most := limits.ImageFormatProperties.MaxExtent
	if r.Int32() == 0 && external.ExternalMemoryProperties.ExternalMemoryFeatures&importable != 0 && uint32(size.X) <= most[0] && uint32(size.Y) <= most[1] &&
		slices.ContainsFunc(all[:n], func(m drmFormatModifierPropertiesEXT) bool {
			return m.DrmFormatModifier == modifier && m.DrmFormatModifierPlaneCount == 1 && m.DrmFormatModifierTilingFeatures&sampled != 0
		}) {
		return nil
	}
	return fmt.Errorf("vulkan: the driver can't draw from a dma-buf with the layout %#x", modifier)
}

// Refilled implements [device.Sharer]: the next draw takes the memory over from
// the decoder again.
func (d *Device) Refilled(ts [2]device.Texture) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, t := range ts {
		if t, ok := t.(*texture); ok && t.lent {
			t.use = use{layout: layoutGeneral, stage: stageTop, foreign: true}
		}
	}
}
