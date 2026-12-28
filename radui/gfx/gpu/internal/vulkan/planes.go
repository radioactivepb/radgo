//go:build linux && (amd64 || arm64)

package vulkan

import (
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

var _ device.Sharer = (*Device)(nil)

// ID is the card and its driver, as in vidframe.Shared.
func (d *Device) ID() [32]byte { return d.id }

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
	if !d.borrow || s.Card != d.id {
		return ts, errors.New("vulkan: the frame is on another card")
	}
	var made [2]*texture
	for i := range made {
		if made[i], err = d.borrowPlane(s, i, formats[i]); err != nil {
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
	t = &texture{d: d, size: size, format: f, lent: true, use: use{layout: layoutGeneral, stage: stageTop, foreign: true}}
	defer func() {
		if err != nil {
			b.Reset()
			d.destroy(b, dead{image: t.image, view: t.view, memory: t.memory})
			d.run(b, 0)
		}
	}()
	ep, e := chelper.New[externalMemoryImageCreateInfo](b)
	*e = externalMemoryImageCreateInfo{SType: 1000072001, HandleTypes: opaqueFD}
	ip, info := chelper.New[imageCreateInfo](b)
	*info = imageCreateInfo{
		SType: 14, PNext: ep, ImageType: 1, Format: formats[f], Extent: [3]uint32{uint32(size.X), uint32(size.Y), 1},
		MipLevels: 1, ArrayLayers: 1, Samples: 1, Usage: usageTransferSrc | usageTransferDst | usageSampled,
	}
	hp, h := chelper.New[uint64](b)
	b.Call(d.dv.CreateImage, d.dev, uint64(ip), 0, uint64(hp)).Check()
	rp, req := chelper.New[memoryRequirements](b)
	b.Call(d.dv.GetImageMemoryRequirements, d.dev, 0, uint64(rp)).Load(1, hp)
	if err := d.run(b, 0); err != nil {
		return nil, err
	}
	t.image = *h
	if req.Size > m.Size || req.MemoryTypeBits&(1<<m.Type) == 0 {
		return nil, errors.New("vulkan: the frame's memory doesn't fit")
	}
	fd, err := d.p.GiveFD(m.FD)
	if err != nil {
		return nil, err
	}
	dp, ded := chelper.New[memoryDedicatedAllocateInfo](b)
	*ded = memoryDedicatedAllocateInfo{SType: 1000127001, Image: t.image}
	mp, imp := chelper.New[importMemoryFdInfoKHR](b)
	*imp = importMemoryFdInfoKHR{SType: 1000074000, PNext: dp, HandleType: opaqueFD, Fd: int32(fd)}
	ap, a := chelper.New[memoryAllocateInfo](b)
	*a = memoryAllocateInfo{SType: 5, PNext: mp, AllocationSize: m.Size, MemoryTypeIndex: m.Type}
	kp, k := chelper.New[uint64](b)
	b.Call(d.dv.AllocateMemory, d.dev, uint64(ap), 0, uint64(kp)).Check()
	if err := d.run(b, 0); err != nil {
		if !errors.Is(err, chelper.ErrEnded) { // the driver has it only if it took the memory
			b.Reset()
			b.CloseFD(fd)
			d.run(b, 0)
		}
		return nil, err
	}
	t.memory = *k
	b.Call(d.dv.BindImageMemory, d.dev, t.image, t.memory, 0).Check()
	vp, v := chelper.New[imageViewCreateInfo](b)
	*v = imageViewCreateInfo{SType: 15, Image: t.image, ViewType: 1, Format: formats[f], SubresourceRange: wholeImage}
	wp, w := chelper.New[uint64](b)
	b.Call(d.dv.CreateImageView, d.dev, uint64(vp), 0, uint64(wp)).Check()
	if err := d.run(b, 0); err != nil {
		return nil, err
	}
	t.view = *w
	return t, nil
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
