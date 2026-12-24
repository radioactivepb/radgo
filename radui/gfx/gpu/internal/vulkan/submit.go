//go:build linux && (amd64 || arm64)

package vulkan

import (
	"errors"
	"fmt"
	"image"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/chelper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// frame is the device's part of a [device.Frame]. Frames are used again
// and again, so that a running app makes no new objects.
type frame struct {
	d      *Device
	f      *device.Frame
	b      *chelper.Batch
	blocks [3]*chelper.Block // memory of the frame's streams
	old    []*chelper.Block  // what the streams have outgrown
	err    error             // no memory for a stream

	staging              buffer // what the card reads
	cb, fence, semaphore uint64

	small  int // uses in a row that needed little of the memory
	serial uint64
	ticket *ticket
}

// NewFrame returns an empty frame.
func (d *Device) NewFrame() (*device.Frame, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.lost(); err != nil {
		return nil, err
	}
	d.collect()
	if n := len(d.free); n > 0 {
		f := d.free[n-1]
		d.free = d.free[:n-1]
		return f.f, nil
	}
	f, err := d.newFrame()
	if err != nil {
		return nil, d.problem(err)
	}
	return f.f, nil
}

func (d *Device) newFrame() (*frame, error) {
	f := &frame{d: d, f: &device.Frame{}, b: d.p.NewBatch()}
	f.f.Private = f
	for i, s := range f.streams() {
		s.Grow = func(n int) []byte {
			k, err := d.p.Alloc(n)
			if err != nil {
				f.err = err
				return make([]byte, n)
			}
			if old := f.blocks[i]; old != nil {
				f.old = append(f.old, old) // the stream has yet to copy from it
			}
			f.blocks[i] = k
			return k.Data
		}
	}
	b := f.b
	ap, a := chelper.New[commandBufferAllocateInfo](b)
	*a = commandBufferAllocateInfo{SType: 40, CommandPool: d.pool, CommandBufferCount: 1}
	cp, cb := chelper.New[uint64](b)
	b.Call(d.dv.AllocateCommandBuffers, d.dev, uint64(ap), uint64(cp)).Check()
	fp, fi := chelper.New[fenceCreateInfo](b)
	*fi = fenceCreateInfo{SType: 8, Flags: 1} // signalled, as after a frame
	fhp, fence := chelper.New[uint64](b)
	b.Call(d.dv.CreateFence, d.dev, uint64(fp), 0, uint64(fhp)).Check()
	var sem *uint64
	if d.syncFiles {
		ep, e := chelper.New[exportSemaphoreCreateInfo](b)
		*e = exportSemaphoreCreateInfo{SType: 1000077000, HandleTypes: syncFD}
		sp, s := chelper.New[semaphoreCreateInfo](b)
		*s = semaphoreCreateInfo{SType: 9, PNext: ep}
		var hp ptr
		hp, sem = chelper.New[uint64](b)
		b.Call(d.dv.CreateSemaphore, d.dev, uint64(sp), 0, uint64(hp)).Check()
	}
	if err := b.Run(); err != nil {
		return nil, err
	}
	f.cb, f.fence = *cb, *fence
	if sem != nil {
		f.semaphore = *sem
	}
	b.Reset()
	return f, nil
}

func (f *frame) streams() [3]*device.Stream {
	return [3]*device.Stream{&f.f.Instances, &f.f.Paints, &f.f.Texels}
}

// recycle makes the frame ready for the next use.
func (f *frame) recycle() {
	f.f.Reset()
	f.b.Reset()
	for _, k := range f.old {
		k.Free()
	}
	f.old = f.old[:0]
	const large, often = 4 << 20, 100
	f.small++
	shrink := f.small > often && f.staging.size > large
	if shrink {
		f.d.dying = append(f.d.dying, dead{buffer: f.staging.handle, memory: f.staging.memory})
		f.staging = buffer{}
	}
	if shrink || f.err != nil { // after an error a stream may be in ordinary memory
		for i, s := range f.streams() {
			s.Release()
			if f.blocks[i] != nil {
				f.blocks[i].Free()
				f.blocks[i] = nil
			}
		}
	}
	f.err, f.ticket = nil, nil
	f.d.free = append(f.d.free, f)
}

// Drop gives a frame back that isn't submitted.
func (d *Device) Drop(f *device.Frame) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.lost() == nil {
		f.Private.(*frame).recycle()
	}
}

// collect takes back the frames that are done and destroys what waited
// for them.
func (d *Device) collect() {
	b := d.p.NewBatch()
	defer b.Free()
	for len(d.flying) > 0 && d.flying[0].ticket.Done() {
		f := d.flying[0]
		// The frame is done, but Vulkan wants to hear it from the fence.
		fp, fence := chelper.New[uint64](b)
		*fence = f.fence
		b.Call(d.dv.WaitForFences, d.dev, 1, uint64(fp), 1, uint64(gpuTimeout)).Check()
		f.recycle()
		d.flying = d.flying[1:]
	}
	done := d.serial
	if len(d.flying) > 0 {
		done = d.flying[0].serial - 1
	}
	n := 0
	for _, x := range d.dying {
		if x.serial > done {
			d.dying[n] = x
			n++
			continue
		}
		d.destroy(b, x)
	}
	d.dying = d.dying[:n]
	if err := b.Run(); err != nil {
		d.fail(err)
	}
}

// Submit sends a frame off.
func (d *Device) Submit(df *device.Frame) (device.Ticket, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, err := d.submit(df, nil)
	if err != nil {
		return nil, err
	}
	return t, nil
}

func (d *Device) submit(df *device.Frame, end func(r *recorder)) (*ticket, error) {
	if err := d.lost(); err != nil {
		return nil, err
	}
	f := df.Private.(*frame)
	fail := func(err error) (*ticket, error) {
		if d.err == nil {
			f.recycle()
		}
		return nil, err
	}
	if f.err != nil {
		return fail(f.err)
	}
	if err := d.check(df); err != nil {
		return fail(err)
	}
	b := f.b
	r := &recorder{d: d, f: f, b: b}

	// Lay the streams out in the staging buffer and copy them there.
	const align = 256 // the most that Vulkan lets a device ask for
	size := 0
	var sizes [3]int
	for i, s := range f.streams() {
		r.at[i], sizes[i] = size, s.Len()
		r.len[i] = max(align, (s.Len()+align-1)&^(align-1))
		size += r.len[i]
	}
	if size > f.staging.size {
		old := f.staging
		var err error
		f.staging, err = d.newBuffer(max(size, 2*old.size, 1<<18), bufferTransferSrc|bufferStorage, 0)
		if err != nil {
			f.staging = old
			return fail(err)
		}
		d.dying = append(d.dying, dead{buffer: old.handle, memory: old.memory}) // no frame uses it
	}
	if size > f.staging.size/8 {
		f.small = 0
	}
	for i, n := range sizes {
		if n > 0 {
			b.Call(d.p.Memcpy(), f.staging.mapped+uint64(r.at[i]), uint64(f.blocks[i].Ptr), uint64(n))
		}
	}
	// Pipelines that are missing are made now, before the recording.
	for _, o := range df.Ops {
		if p, ok := o.(*device.Pass); ok {
			for _, w := range p.Draws {
				k := pipelineKey{w.Shader, w.Blend, p.Target.Format()}
				if d.pipelines[k] == 0 {
					q := d.p.NewBatch()
					q.Timeout = openTimeout
					_, err := d.pipeline(q, k)
					q.Free()
					if err != nil {
						return fail(d.problem(err))
					}
				}
			}
		}
	}

	bp, begin := chelper.New[commandBufferBeginInfo](b)
	*begin = commandBufferBeginInfo{SType: 42, Flags: 1} // one time only
	b.Call(d.dv.BeginCommandBuffer, f.cb, uint64(bp)).Check()
	r.uploads(df.Early)
	for i := 0; i < len(df.Ops); i++ {
		switch o := df.Ops[i].(type) {
		case device.Upload:
			run := []device.Upload{o}
			for i+1 < len(df.Ops) {
				u, ok := df.Ops[i+1].(device.Upload)
				if !ok {
					break
				}
				run = append(run, u)
				i++
			}
			r.uploads(run)
		case device.Copy:
			r.copy(o)
		case *device.Pass:
			r.pass(o)
		}
	}
	if end != nil {
		end(r)
	}
	b.Call(d.dv.EndCommandBuffer, f.cb).Check()

	fencesP, fences := chelper.New[uint64](b)
	*fences = f.fence
	b.Call(d.dv.ResetFences, d.dev, 1, uint64(fencesP)).Check()
	cbP, cbs := chelper.New[uint64](b)
	*cbs = f.cb
	sp, s := chelper.New[submitInfo](b)
	*s = submitInfo{SType: 4, CommandBufferCount: 1, PCommandBuffers: cbP}
	t := &ticket{fd: -1}
	var fd *chelper.FD
	if d.syncFiles {
		var sem *uint64
		s.SignalSemaphoreCount = 1
		s.PSignalSemaphores, sem = chelper.New[uint64](b)
		*sem = f.semaphore
	}
	b.Call(d.dv.QueueSubmit, d.queue, 1, uint64(sp), f.fence).Check()
	if d.syncFiles {
		fp, n := chelper.New[int64](b)
		*n = -1
		gp, g := chelper.New[semaphoreGetFdInfoKHR](b)
		*g = semaphoreGetFdInfoKHR{SType: 1000079001, Semaphore: f.semaphore, HandleType: syncFD}
		b.Call(d.dv.GetSemaphoreFdKHR, d.dev, uint64(gp), uint64(fp)).Check()
		fd = b.SendFD(fp)
	} else {
		b.Call(d.dv.WaitForFences, d.dev, 1, uint64(fencesP), 1, uint64(gpuTimeout)).Check()
	}
	if err := b.Run(); err != nil {
		return nil, d.fail(err)
	}
	if fd != nil {
		var err error
		if t.fd, err = fd.Take(); err != nil {
			return nil, d.fail(err)
		}
	}
	d.serial++
	f.serial, f.ticket = d.serial, t
	for _, x := range df.Textures() {
		x.(*texture).last = d.serial
	}
	d.flying = append(d.flying, f)
	return t, nil
}

const gpuTimeout = 5 * time.Second

// check finds the mistakes in a frame that would end the helper.
func (d *Device) check(f *device.Frame) error {
	for _, t := range f.Textures() {
		x, ok := t.(*texture)
		if !ok || x.d != d || x.freed {
			return errors.New("vulkan: a texture that was freed or belongs to another device")
		}
	}
	inside := func(t device.Texture, r image.Rectangle) bool {
		return !r.Empty() && r.In(image.Rectangle{Max: t.Size()})
	}
	upload := func(u device.Upload) error {
		if !inside(u.Texture, u.Rect) || u.Offset < 0 || u.Offset+u.Rect.Dx()*u.Rect.Dy()*u.Texture.Format().Size() > f.Texels.Len() {
			return fmt.Errorf("vulkan: an upload to %v of a texture of %v", u.Rect, u.Texture.Size())
		}
		return nil
	}
	for _, u := range f.Early {
		if err := upload(u); err != nil {
			return err
		}
	}
	for _, o := range f.Ops {
		switch o := o.(type) {
		case device.Upload:
			if err := upload(o); err != nil {
				return err
			}
		case device.Copy:
			to := o.Rect.Sub(o.Rect.Min).Add(o.At)
			if !inside(o.Src, o.Rect) || !inside(o.Dst, to) || o.Src.Format() != o.Dst.Format() || o.Src == o.Dst && to.Overlaps(o.Rect) {
				return fmt.Errorf("vulkan: a copy of %v to %v", o.Rect, o.At)
			}
		case *device.Pass:
			if !o.Target.(*texture).target {
				return errors.New("vulkan: a pass on a texture that is no target")
			}
			for _, w := range o.Draws {
				if w.First < 0 || w.Count < 0 || (w.First+w.Count)*device.InstanceSize > f.Instances.Len() || w.Shader >= device.NumShaders || w.Blend.Src >= device.NumFactors || w.Blend.Dst >= device.NumFactors {
					return errors.New("vulkan: a draw with a wrong number")
				}
				for _, t := range w.Textures {
					if t == o.Target {
						return errors.New("vulkan: a draw reads its own target")
					}
				}
			}
		}
	}
	return nil
}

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
		return
	}
	src := uint32(0)
	if old.write {
		src = old.access
	}
	r.barriers = append(r.barriers, imageMemoryBarrier{
		SType: 45, SrcAccessMask: src, DstAccessMask: u.access, OldLayout: old.layout, NewLayout: u.layout,
		SrcQueueFamilyIndex: familyIgnored, DstQueueFamilyIndex: familyIgnored, Image: t.image, SubresourceRange: wholeImage,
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

// uploads copies from the staging buffer, with one call for neighbours in
// the list that go to the same texture.
func (r *recorder) uploads(us []device.Upload) {
	for len(us) > 0 {
		t := us[0].Texture.(*texture)
		n := 1
		for n < len(us) && us[n].Texture == us[0].Texture {
			n++
		}
		r.want(t, useUpload)
		r.flush()
		p, s := chelper.Slice[bufferImageCopy](r.b, n)
		for i, u := range us[:n] {
			if s == nil {
				break // Run reports it
			}
			s[i] = bufferImageCopy{
				BufferOffset: uint64(r.at[2] + u.Offset), ImageSubresource: colorLayer,
				ImageOffset: [3]int32{int32(u.Rect.Min.X), int32(u.Rect.Min.Y), 0},
				ImageExtent: [3]uint32{uint32(u.Rect.Dx()), uint32(u.Rect.Dy()), 1},
			}
		}
		r.b.Call(r.d.dv.CmdCopyBufferToImage, r.f.cb, r.f.staging.handle, t.image, layoutTransferDst, uint64(n), uint64(p))
		us = us[n:]
	}
}

func (r *recorder) copy(c device.Copy) {
	src, dst := c.Src.(*texture), c.Dst.(*texture)
	from, to := uint64(layoutTransferSrc), uint64(layoutTransferDst)
	if src == dst {
		const layoutGeneral = 1
		r.want(src, use{layoutGeneral, stageTransfer, accessTransferRead | accessTransferWrite, true})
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
			if t != nil {
				r.want(t.(*texture), useSampled)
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

	w, h := target.size.X, target.size.Y
	ap, a := chelper.New[renderingAttachmentInfo](b)
	*a = renderingAttachmentInfo{
		SType: 1000044001, ImageView: target.view, ImageLayout: layoutColor,
		LoadOp: [...]uint32{device.Keep: 0, device.Clear: 1, device.Discard: 2}[p.Load], ClearValue: p.Color,
	}
	ip, info := chelper.New[renderingInfo](b)
	*info = renderingInfo{
		SType: 1000044000, RenderArea: rect2D{Width: uint32(w), Height: uint32(h)}, LayerCount: 1,
		ColorAttachmentCount: 1, PColorAttachments: ap,
	}
	b.Call(d.dv.CmdBeginRendering, cb, uint64(ip))
	vp, v := chelper.New[viewport](b)
	*v = viewport{Width: float32(w), Height: float32(h), MaxDepth: 1}
	b.Call(d.dv.CmdSetViewport, cb, 0, 1, uint64(vp))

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
		view := d.dummy.view
		if t := w.Textures[i]; t != nil {
			view = t.(*texture).view
		}
		imgs[i] = descriptorImageInfo{ImageView: view, ImageLayout: layoutShaderRead}
		writes[2+i] = writeDescriptorSet{
			SType: 35, DstBinding: uint32(2 + i), DescriptorCount: 1, DescriptorType: descriptorSampledImage,
			PImageInfo: mp + ptr(i)*ptr(unsafe.Sizeof(imgs[0])),
		}
	}
	b.Call(d.dv.CmdPushDescriptorSetKHR, r.f.cb, 0, d.layout, 0, uint64(len(writes)), uint64(wp))
}

// ticket is a [device.Ticket]: a sync_file, or nothing if the frame was
// done when Submit returned.
type ticket struct {
	mu      sync.Mutex
	fd      int // -1 if there is none
	done    bool
	waiting int // goroutines that use fd
}

func (t *ticket) Done() bool { return t.Wait(0) }

func (t *ticket) Wait(timeout time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fd < 0 || t.done {
		return true
	}
	t.waiting++
	t.mu.Unlock()
	ok := poll(t.fd, timeout)
	t.mu.Lock()
	t.waiting--
	t.done = t.done || ok
	t.tidy()
	return t.done
}

// tidy closes the descriptor when nobody needs it.
func (t *ticket) tidy() {
	if t.done && t.waiting == 0 && t.fd >= 0 {
		syscall.Close(t.fd)
		t.fd = -1
	}
}

// finish forgets the frame when the device is closed.
func (t *ticket) finish() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.done = true
	t.tidy()
}

// poll waits until a sync_file is signalled.
func poll(fd int, timeout time.Duration) bool {
	end := time.Now().Add(timeout)
	const in = 1
	for {
		p := struct {
			fd              int32
			events, revents int16
		}{fd: int32(fd), events: in}
		ts := syscall.NsecToTimespec(max(0, int64(time.Until(end))))
		n, _, e := syscall.Syscall6(syscall.SYS_PPOLL, uintptr(unsafe.Pointer(&p)), 1, uintptr(unsafe.Pointer(&ts)), 0, 0, 0)
		if e != syscall.EINTR {
			return e == 0 && n == 1
		}
	}
}

// Read copies a part of a texture.
func (d *Device) Read(t device.Texture, r image.Rectangle, pix []byte, stride int) error {
	df, err := d.NewFrame()
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	x, ok := t.(*texture)
	row := r.Dx() * t.Format().Size()
	if !ok || x.d != d || x.freed || r.Empty() || !r.In(image.Rectangle{Max: t.Size()}) || stride < row || len(pix) < stride*(r.Dy()-1)+row {
		df.Private.(*frame).recycle()
		return fmt.Errorf("vulkan: a read of %v", r)
	}
	size := row * r.Dy()
	mem, err := d.p.Alloc(size)
	if err != nil {
		df.Private.(*frame).recycle()
		return err
	}
	defer mem.Free()
	buf, err := d.newBuffer(size, bufferTransferDst, memoryHostCached)
	if err != nil {
		if d.err == nil {
			df.Private.(*frame).recycle()
		}
		return err
	}
	ticket, err := d.submit(df, func(rec *recorder) {
		rec.want(x, useCopy)
		rec.flush()
		p, s := chelper.New[bufferImageCopy](rec.b)
		*s = bufferImageCopy{
			ImageSubresource: colorLayer, ImageOffset: [3]int32{int32(r.Min.X), int32(r.Min.Y), 0},
			ImageExtent: [3]uint32{uint32(r.Dx()), uint32(r.Dy()), 1},
		}
		rec.b.Call(d.dv.CmdCopyImageToBuffer, rec.f.cb, x.image, layoutTransferSrc, buf.handle, 1, uint64(p))
		mp, m := chelper.New[memoryBarrier](rec.b)
		*m = memoryBarrier{SType: 46, SrcAccessMask: accessTransferWrite, DstAccessMask: accessHostRead}
		rec.b.Call(d.dv.CmdPipelineBarrier, rec.f.cb, stageTransfer, stageHost, 0, 1, uint64(mp), 0, 0, 0, 0)
	})
	if err != nil {
		return err
	}
	x.last = d.serial
	d.dying = append(d.dying, dead{serial: d.serial, buffer: buf.handle, memory: buf.memory})
	if !ticket.Wait(gpuTimeout) {
		return d.fail(fmt.Errorf("the card didn't draw a frame in %v", gpuTimeout))
	}
	b := d.p.NewBatch()
	defer b.Free()
	b.Call(d.p.Memcpy(), uint64(mem.Ptr), buf.mapped, uint64(size))
	if err := b.Run(); err != nil {
		return d.fail(err)
	}
	for y := range r.Dy() {
		copy(pix[y*stride:][:row], mem.Data[y*row:])
	}
	return nil
}
