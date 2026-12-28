//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"errors"
	"fmt"
	"image"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"weak"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/video"
)

// With Options.KeepOnCard a picture is copied to two images, one for each
// plane, whose memory another program on the same card can open. The renderer
// of radui/gfx/gpu draws from them, so that the picture never leaves the card.
// If somebody wants the samples after all, load brings them.

// planes are the images of a frame.
type planes struct {
	shared         vidframe.Shared
	bits           uint32
	images, memory [2]uint64
}

var shareNumbers atomic.Uint64

// formats returns what the images of the planes are made of.
func planeFormats(bits uint32) [2]uint32 {
	if bits > 8 {
		return [2]uint32{formatR16, formatRG16}
	}
	return [2]uint32{formatR8, formatRG8}
}

// planeUsage and the rest of what makes an image have to be the same in the
// program that opens the memory: see vidframe.Shared.
const planeUsage = usageTransferSrc | usageTransferDst | usageSampled

func (s *session) planeSizes() [2]image.Point {
	return [2]image.Point{s.extent, {(s.extent.X + 1) / 2, (s.extent.Y + 1) / 2}}
}

// canKeep asks the driver whether pictures of s can stay on the card.
func (d *Decoder) canKeep(s *session) (bool, error) {
	if !d.keep {
		return false, nil
	}
	b := d.b
	b.Reset()
	var ok [2]func() bool
	for i, f := range planeFormats(s.bits) {
		ep, e := chelper.New[physicalDeviceExternalImageFormatInfo](b)
		*e = physicalDeviceExternalImageFormatInfo{SType: 1000071000, HandleType: opaqueFD}
		ip, in := chelper.New[physicalDeviceImageFormatInfo2](b)
		*in = physicalDeviceImageFormatInfo2{SType: 1000059004, PNext: ep, Format: f, Type: imageType2D, Usage: planeUsage}
		xp, x := chelper.New[externalImageFormatProperties](b)
		*x = externalImageFormatProperties{SType: 1000071001}
		pp, p := chelper.New[imageFormatProperties2](b)
		*p = imageFormatProperties2{SType: 1000059003, PNext: xp}
		r := b.Call(d.vk.GetPhysicalDeviceImageFormatProperties2, d.gpu.phys, uint64(ip), uint64(pp))
		ok[i] = func() bool {
			const both = 2 | 4 // it can be exported and imported
			m := p.ImageFormatProperties.MaxExtent
			return int32(r.Uint64()) == 0 && x.ExternalMemoryProperties.ExternalMemoryFeatures&both == both &&
				int(m.Width) >= s.extent.X && int(m.Height) >= s.extent.Y
		}
	}
	if err := d.run(0); err != nil {
		return false, err
	}
	return ok[0]() && ok[1](), nil
}

// newPlanes makes the images for a frame of s.
func (d *Decoder) newPlanes(s *session) (x *planes, err error) {
	x = &planes{bits: s.bits}
	x.shared = vidframe.Shared{ID: shareNumbers.Add(1), Sizes: s.planeSizes(), Card: d.gpu.id}
	for i := range x.shared.Memory {
		x.shared.Memory[i].FD = -1
	}
	defer func() {
		if err != nil {
			d.bin(x, 0)
			x = nil
		}
	}()
	b := d.b
	for i, f := range planeFormats(s.bits) {
		size := x.shared.Sizes[i]
		ep, e := chelper.New[externalMemoryImageCreateInfo](b)
		*e = externalMemoryImageCreateInfo{SType: 1000072001, HandleTypes: opaqueFD}
		cp, c := chelper.New[imageCreateInfo](b)
		*c = imageCreateInfo{
			SType: 14, PNext: ep, ImageType: imageType2D, Format: f, Extent: extent3D{uint32(size.X), uint32(size.Y), 1},
			MipLevels: 1, ArrayLayers: 1, Samples: 1, Usage: planeUsage,
		}
		ip, img := chelper.New[uint64](b)
		b.Call(d.dv.CreateImage, d.dev, uint64(cp), 0, uint64(ip)).Check()
		rp, r := chelper.New[memoryRequirements](b)
		b.Call(d.dv.GetImageMemoryRequirements, d.dev, 0, uint64(rp)).Load(1, ip)
		if err := d.run(0); err != nil {
			return x, err
		}
		x.images[i] = *img
		kind, err := d.memoryType(r.MemoryTypeBits, 0, memoryDeviceLocal)
		if err != nil {
			return x, err
		}
		dp, ded := chelper.New[memoryDedicatedAllocateInfo](b)
		*ded = memoryDedicatedAllocateInfo{SType: 1000127001, Image: x.images[i]}
		op, o := chelper.New[exportMemoryAllocateInfo](b)
		*o = exportMemoryAllocateInfo{SType: 1000072002, PNext: dp, HandleTypes: opaqueFD}
		ap, a := chelper.New[memoryAllocateInfo](b)
		*a = memoryAllocateInfo{SType: 5, PNext: op, AllocationSize: r.Size, MemoryTypeIndex: kind}
		mp, m := chelper.New[uint64](b)
		b.Call(d.dv.AllocateMemory, d.dev, uint64(ap), 0, uint64(mp)).Check()
		size64 := r.Size
		if err := d.run(int(min(size64, 1<<33))); err != nil {
			return x, err
		}
		x.memory[i] = *m
		b.Call(d.dv.BindImageMemory, d.dev, x.images[i], x.memory[i], 0).Check()
		gp, g := chelper.New[memoryGetFdInfo](b)
		*g = memoryGetFdInfo{SType: 1000074002, Memory: x.memory[i], HandleType: opaqueFD}
		fp, n := chelper.New[[2]int32](b)
		n[0] = -1
		b.Call(d.dv.GetMemoryFdKHR, d.dev, uint64(gp), uint64(fp)).Check()
		fd := b.SendFD(fp)
		if err := d.run(0); err != nil {
			return x, err
		}
		v := vidframe.VulkanMemory{Size: size64, Type: kind}
		if v.FD, err = fd.Take(); err != nil {
			return x, err
		}
		if x.shared.Memory[i] = v; v.FD < 0 {
			return x, errors.New("the driver gave no descriptor")
		}
	}
	return x, nil
}

// bin gives x up once a job is done.
func (d *Decoder) bin(x *planes, job uint64) {
	x.close()
	for i := range x.images {
		d.dying = append(d.dying, dead{image: x.images[i], memory: x.memory[i], job: job})
	}
}

func (x *planes) close() {
	for i := range x.shared.Memory {
		if m := &x.shared.Memory[i]; m.FD >= 0 {
			syscall.Close(m.FD)
			m.FD = -1
		}
	}
}

// fits reports whether the images have the size and the format of s.
func (x *planes) fits(s *session) bool {
	return x.bits == s.bits && x.shared.Sizes == s.planeSizes()
}

// bars returns the barriers for both images. They stay in the general layout
// so that readers in two programs needn't agree on another. from and to are
// queue families.
func (x *planes) bars(old uint32, from, to uint32) []imageMemoryBarrier2 {
	out := make([]imageMemoryBarrier2, 2)
	for i := range out {
		out[i] = imageMemoryBarrier2{
			SType: 1000314002, SrcStageMask: stageAll, SrcAccessMask: accessWrite, DstStageMask: stageAll, DstAccessMask: accessRead | accessWrite,
			OldLayout: old, NewLayout: layoutGeneral, SrcQueueFamilyIndex: from, DstQueueFamilyIndex: to,
			Image: x.images[i], SubresourceRange: imageSubresourceRange{AspectMask: aspectColor, LevelCount: 1, LayerCount: 1},
		}
	}
	return out
}

// copyPlanes copies t to the images of x and hands them to other programs.
func (r *recorder) copyPlanes(cb uint64, t *texture, x *planes) {
	r.barrier(cb, x.bars(layoutUndefined, familyIgnored, familyIgnored))
	for i, aspect := range [2]uint32{aspectPlane0, aspectPlane1} {
		p, c := chelper.New[imageCopy](r.b)
		size := x.shared.Sizes[i]
		*c = imageCopy{
			SrcSubresource: imageSubresourceLayers{AspectMask: aspect, BaseArrayLayer: t.layer, LayerCount: 1},
			DstSubresource: imageSubresourceLayers{AspectMask: aspectColor, LayerCount: 1},
			Extent:         extent3D{uint32(size.X), uint32(size.Y), 1},
		}
		r.b.Call(r.d.dv.CmdCopyImage, cb, t.image, layoutTransferSrc, x.images[i], layoutGeneral, 1, uint64(p))
	}
	r.barrier(cb, x.bars(layoutGeneral, uint32(r.d.copier), familyExternal))
}

// load brings the samples of a frame that is done to memory that the app can
// read. d.mu is locked.
func (d *Decoder) load(x *pixels) error {
	if x.fetched {
		return nil
	}
	if d.err != nil {
		return d.err
	}
	if x.block == nil {
		k, err := d.p.Alloc(x.size)
		if err != nil {
			return err
		}
		x.block = k
	}
	b := d.b
	b.Reset()
	if x.buf.handle == 0 {
		var err error
		if x.buf, err = d.newBuffer(x.size, bufferTransferDst, 0, true); err != nil {
			return d.problem(err)
		}
		b.Reset()
	}
	r := recorder{d: d, b: b}
	cb := d.loader.buffer
	r.begin(cb)
	r.barrier(cb, x.planes.bars(layoutGeneral, familyExternal, uint32(d.copier)))
	sample := uint32(1)
	if x.planes.bits > 8 {
		sample = 2
	}
	for i, size := range x.planes.shared.Sizes {
		p, c := chelper.New[bufferImageCopy](b)
		*c = bufferImageCopy{
			BufferOffset: uint64(i * x.chromaAt), BufferRowLength: uint32(x.stride) / sample / uint32(i+1), BufferImageHeight: uint32(size.Y),
			ImageSubresource: imageSubresourceLayers{AspectMask: aspectColor, LayerCount: 1},
			ImageExtent:      extent3D{uint32(size.X), uint32(size.Y), 1},
		}
		b.Call(d.dv.CmdCopyImageToBuffer, cb, x.planes.images[i], layoutGeneral, x.buf.handle, 1, uint64(p))
	}
	r.barrier(cb, x.planes.bars(layoutGeneral, uint32(d.copier), familyExternal))
	b.Call(d.dv.EndCommandBuffer, cb).Check()
	q := d.queues[0].handle
	if d.copier != d.gpu.decode {
		q = d.queues[1].handle
	}
	d.loader.count++
	r.submit(q, cb, 0, 0, d.loader.semaphore, d.loader.count)
	for end := time.Now().Add(d.lim.picture); ; {
		sp, sem := chelper.New[uint64](b)
		*sem = d.loader.semaphore
		vp, v := chelper.New[uint64](b)
		*v = d.loader.count
		wp, w := chelper.New[semaphoreWaitInfo](b)
		*w = semaphoreWaitInfo{SType: 1000207004, SemaphoreCount: 1, PSemaphores: sp, PValues: vp}
		b.Call(d.dv.WaitSemaphores, d.dev, uint64(wp), uint64(waitTurn)).Check()
		np, n := chelper.New[uint64](b)
		b.Call(d.dv.GetSemaphoreCounterValue, d.dev, d.loader.semaphore, uint64(np)).Check()
		if err := d.run(0); err != nil {
			return d.fail(err)
		}
		if *n >= d.loader.count {
			break
		}
		if time.Now().After(end) {
			return d.fail(fmt.Errorf("the card has not copied a picture in %v", d.lim.picture))
		}
		b.Reset()
	}
	b.Reset()
	b.Call(d.p.Memcpy(), uint64(x.block.Ptr), x.buf.mapped, uint64(x.size))
	if err := d.run(x.size); err != nil {
		return d.fail(err)
	}
	x.fetched = true
	return nil
}

// lent has the frames whose samples are on the card.
var lent sync.Map // weak.Pointer[video.Frame] -> *pixels

// SharedOf returns the memory that a frame has on the card.
func SharedOf(f *video.Frame) (vidframe.Shared, bool) {
	v, ok := lent.Load(weak.Make(f))
	if !ok {
		return vidframe.Shared{}, false
	}
	return v.(*lending).shared, true
}

// lending is a frame's share of its pixels.
type lending struct {
	x      *pixels
	shared vidframe.Shared
}

// lend makes f one whose samples stay on the card until somebody asks for
// them. fill gives it its planes then.
func (d *Decoder) lend(f *video.Frame, x *pixels, crop image.Rectangle, fill func(*video.Frame)) {
	s := x.planes.shared
	s.At = crop.Min
	lent.Store(weak.Make(f), &lending{x, s})
	f.OnLoad = func(f *video.Frame) error {
		d.mu.Lock()
		defer d.mu.Unlock()
		if err := d.load(x); err != nil {
			return err
		}
		// Who asks once will ask for the next ones too.
		d.plain = plainFrames
		fill(f)
		return nil
	}
}

// plainFrames is how many frames go to ordinary memory at once after one was
// asked for: bringing each one later takes longer. Then it is tried again.
var plainFrames = 30 // tests change it

// loadLent brings the samples of all frames that are out, since nobody can do
// it when the decoder is closed.
func (d *Decoder) loadLent() {
	var xs []*pixels
	lent.Range(func(_, v any) bool {
		if x := v.(*lending).x; x.pool == d.pool && !slices.Contains(xs, x) {
			xs = append(xs, x)
		}
		return true
	})
	for _, x := range xs {
		if d.load(x) != nil {
			return
		}
	}
}
