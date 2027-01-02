//go:build linux && (amd64 || arm64)

package vulkan

import (
	"errors"
	"fmt"
	"image"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// texture is an image with memory of its own.
type texture struct {
	d                   *Device
	size                image.Point
	format              device.Format
	target              bool
	shared              bool // see NewShared
	lent                bool // see Planes
	dmaBuf              bool // it is lent by another driver
	image, view, memory uint64

	// Guarded by d.mu.
	use   use
	last  uint64 // serial of the last frame that uses it
	mark  uint64 // of the last frame that was looked at with it
	old   use    // what use was before that frame
	freed bool
}

// use is what an image was last used for.
type use struct {
	layout, stage, access uint32
	write                 bool
	foreign               bool // the compositor or a decoder has it
}

var (
	useUpload  = use{layoutTransferDst, stageTransfer, accessTransferWrite, true, false}
	useCopy    = use{layoutTransferSrc, stageTransfer, accessTransferRead, false, false}
	useSampled = use{layoutShaderRead, stageFragment, accessShaderRead, false, false}
	useTarget  = use{layoutColor, stageColorOutput, accessColorRead | accessColorWrite, true, false}
	useLent    = use{layoutGeneral, stageFragment, accessShaderRead, false, false}
	useForeign = use{layoutGeneral, stageBottom, 0, false, true}
)

func (t *texture) Size() image.Point     { return t.size }
func (t *texture) Format() device.Format { return t.format }

func (t *texture) Free() {
	t.d.mu.Lock()
	defer t.d.mu.Unlock()
	if !t.freed {
		t.freed = true
		t.d.dying = append(t.d.dying, dead{serial: t.last, image: t.image, view: t.view, memory: t.memory})
		if len(t.d.dying) > 32 && t.d.Err() == nil {
			t.d.collect()
		}
	}
}

// dead is something to destroy once the frame with the serial is done.
type dead struct {
	serial                      uint64
	image, view, buffer, memory uint64
	pipeline                    uint64
	queries                     [2]uint64
}

// NewTexture makes a texture.
func (d *Device) NewTexture(f device.Format, w, h int, target bool) (device.Texture, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.Err(); err != nil {
		return nil, err
	}
	var t *texture
	err := d.retry(func() (err error) {
		t, err = d.newTexture(f, w, h, target)
		return err
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

func (d *Device) newTexture(f device.Format, w, h int, target bool) (*texture, error) {
	if w <= 0 || h <= 0 || w > d.info.MaxTexture || h > d.info.MaxTexture || !d.info.Has(f) {
		return nil, fmt.Errorf("vulkan: a texture of %d x %d", w, h)
	}
	b := d.p.NewBatch()
	defer b.Free()
	usage := uint32(usageTransferSrc | usageTransferDst | usageSampled)
	if target {
		usage |= usageColor
	}
	ip, info := chelper.New[imageCreateInfo](b)
	*info = imageCreateInfo{
		SType: 14, ImageType: 1, Format: formats[f], Extent: [3]uint32{uint32(w), uint32(h), 1},
		MipLevels: 1, ArrayLayers: 1, Samples: 1, Usage: usage,
	}
	hp, h1 := chelper.New[uint64](b)
	b.Call(d.dv.CreateImage, d.dev, uint64(ip), 0, uint64(hp)).Check()
	rp, req := chelper.New[memoryRequirements](b)
	b.Call(d.dv.GetImageMemoryRequirements, d.dev, 0, uint64(rp)).Load(1, hp)
	if err := d.run(b, 0); err != nil {
		return nil, d.problem(err)
	}
	t := &texture{d: d, size: image.Pt(w, h), format: f, target: target, image: *h1}
	if err := d.bind(b, t, *req); err != nil {
		d.destroy(b, dead{image: t.image, view: t.view, memory: t.memory})
		d.run(b, 0)
		return nil, d.problem(err)
	}
	return t, nil
}

func (d *Device) bind(b *chelper.Batch, t *texture, req memoryRequirements) error {
	var err error
	if t.memory, err = d.allocate(b, req, memoryDeviceLocal, 0, t.image, 0, 0); err != nil {
		return err
	}
	b.Call(d.dv.BindImageMemory, d.dev, t.image, t.memory, 0).Check()
	vp, v := chelper.New[imageViewCreateInfo](b)
	*v = imageViewCreateInfo{SType: 15, Image: t.image, ViewType: 1, Format: formats[t.format], SubresourceRange: wholeImage}
	hp, h := chelper.New[uint64](b)
	b.Call(d.dv.CreateImageView, d.dev, uint64(vp), 0, uint64(hp)).Check()
	if err := d.run(b, 0); err != nil {
		return err
	}
	t.view = *h
	return nil
}

// allocate gets memory for an image or a buffer, with all properties in
// need and, if there is such memory, those in wish.
func (d *Device) allocate(b *chelper.Batch, req memoryRequirements, wish, need uint32, image, buffer uint64, next ptr) (uint64, error) {
	kind := -1
	for _, want := range []uint32{wish | need, need} {
		for i, t := range d.memory.MemoryTypes[:d.memory.MemoryTypeCount] {
			if kind < 0 && req.MemoryTypeBits&(1<<i) != 0 && t.PropertyFlags&want == want {
				kind = i
			}
		}
	}
	if kind < 0 {
		return 0, fmt.Errorf("%w of the right kind", errMemory)
	}
	dp, ded := chelper.New[memoryDedicatedAllocateInfo](b)
	*ded = memoryDedicatedAllocateInfo{SType: 1000127001, PNext: next, Image: image, Buffer: buffer}
	ap, a := chelper.New[memoryAllocateInfo](b)
	*a = memoryAllocateInfo{SType: 5, PNext: dp, AllocationSize: req.Size, MemoryTypeIndex: uint32(kind)}
	hp, h := chelper.New[uint64](b)
	b.Call(d.dv.AllocateMemory, d.dev, uint64(ap), 0, uint64(hp)).Check()
	// The driver may clear the memory, or move other memory out of the way.
	if err := d.run(b, int(req.Size)); err != nil {
		return 0, err
	}
	return *h, nil
}

// destroy adds the calls that destroy x.
func (d *Device) destroy(b *chelper.Batch, x dead) {
	if x.view != 0 {
		b.Call(d.dv.DestroyImageView, d.dev, x.view, 0)
	}
	if x.image != 0 {
		b.Call(d.dv.DestroyImage, d.dev, x.image, 0)
	}
	if x.buffer != 0 {
		b.Call(d.dv.DestroyBuffer, d.dev, x.buffer, 0)
	}
	if x.pipeline != 0 {
		b.Call(d.dv.DestroyPipeline, d.dev, x.pipeline, 0)
	}
	for _, q := range x.queries {
		if q != 0 {
			b.Call(d.dv.DestroyQueryPool, d.dev, q, 0)
		}
	}
	if x.memory != 0 {
		b.Call(d.dv.FreeMemory, d.dev, x.memory, 0)
	}
}

// errMemory is part of the errors that only mean that memory is used up.
var errMemory = errors.New("vulkan: out of memory")

// problem sorts errors: running out of memory is an ordinary one, all
// others mean that the device is lost.
func (d *Device) problem(err error) error {
	if usedUp(err) {
		return fmt.Errorf("%w: %w", errMemory, err)
	}
	return d.fail(err)
}

func usedUp(err error) bool {
	var c *chelper.CallError
	if errors.As(err, &c) {
		const outOfHostMemory, outOfDeviceMemory, tooManyObjects = -1, -2, -10
		return c.Result == outOfHostMemory || c.Result == outOfDeviceMemory || c.Result == tooManyObjects
	}
	return errors.Is(err, chelper.ErrNoRoom) || errors.Is(err, errMemory)
}

// retry calls f, and once more if memory was used up and some could be
// given back.
func (d *Device) retry(f func() error) error {
	err := f()
	if err == nil || !usedUp(err) || d.Err() != nil {
		return err
	}
	// Frames that the card isn't done with in time keep their memory.
	if _, err := d.await(0); err != nil {
		return err
	}
	for _, x := range d.free {
		x.shrink()
	}
	if d.collect() != nil {
		return d.Err()
	}
	return f()
}

// buffer is a buffer that the helper has mapped.
type buffer struct {
	handle, memory uint64
	mapped         uint64 // address in the helper only
	size           int
}

// newBuffer makes a buffer in memory with the properties in wish, or, since
// there can be little of that, in any that the helper can write to.
func (d *Device) newBuffer(size int, usage, wish uint32) (buffer, error) {
	k, err := d.makeBuffer(size, usage, wish)
	if err != nil && wish != 0 {
		k, err = d.makeBuffer(size, usage, 0)
	}
	if err != nil {
		return buffer{}, d.problem(err)
	}
	return k, nil
}

func (d *Device) makeBuffer(size int, usage, wish uint32) (buffer, error) {
	b := d.p.NewBatch()
	defer b.Free()
	ip, info := chelper.New[bufferCreateInfo](b)
	*info = bufferCreateInfo{SType: 12, Size: uint64(size), Usage: usage}
	hp, h := chelper.New[uint64](b)
	b.Call(d.dv.CreateBuffer, d.dev, uint64(ip), 0, uint64(hp)).Check()
	rp, req := chelper.New[memoryRequirements](b)
	b.Call(d.dv.GetBufferMemoryRequirements, d.dev, 0, uint64(rp)).Load(1, hp)
	if err := d.run(b, 0); err != nil {
		return buffer{}, err
	}
	k := buffer{handle: *h, size: size}
	var err error
	k.memory, err = d.allocate(b, *req, wish, memoryHostVisible|memoryHostCoherent, 0, k.handle, 0)
	if err == nil {
		b.Call(d.dv.BindBufferMemory, d.dev, k.handle, k.memory, 0).Check()
		mp, m := chelper.New[uint64](b)
		b.Call(d.dv.MapMemory, d.dev, k.memory, 0, ^uint64(0), 0, uint64(mp)).Check()
		if err = d.run(b, size); err == nil {
			k.mapped = *m
			return k, nil
		}
	}
	d.destroy(b, dead{buffer: k.handle, memory: k.memory})
	d.run(b, 0)
	return buffer{}, err
}
