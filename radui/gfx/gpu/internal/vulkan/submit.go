//go:build linux && (amd64 || arm64)

package vulkan

import (
	"errors"
	"fmt"
	"image"
	"time"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Submit sends a frame off.
func (d *Device) Submit(df *device.Frame) (device.Ticket, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f, ok := df.Private.(*frame)
	if !ok || f.d != d || f.state != filling {
		return nil, errors.New("vulkan: the frame isn't one from NewFrame, or was submitted or dropped before")
	}
	if err := d.submit(f, nil); err != nil {
		return nil, err
	}
	return f.ticket, nil
}

// submit sends f off. end, if not nil, adds to the end of the commands.
// After an error the frame is used up.
func (d *Device) submit(f *frame, end func(r *recorder)) error {
	if err := d.Err(); err != nil {
		f.recycle()
		return err
	}
	err := f.err
	if err != nil {
		err = d.problem(err)
	}
	if err == nil {
		err = f.check()
	}
	if err == nil {
		err = d.prepare(f)
	}
	if err == nil {
		err = d.send(f, end)
	}
	if err != nil {
		f.recycle()
	}
	return err
}

// prepare makes the objects that the frame needs and that are missing.
func (d *Device) prepare(f *frame) error {
	size := 0
	for _, s := range f.streams() {
		size += aligned(s.Len())
	}
	if old := f.staging; size > old.size {
		err := d.retry(func() (err error) {
			// Pixels read tables from it, so it is best near the card.
			f.staging, err = d.newBuffer(max(size, 2*old.size, 1<<18), bufferTransferSrc|bufferUniform|bufferStorage, memoryDeviceLocal)
			return err
		})
		if err != nil {
			f.staging = old
			return err
		}
		if old.handle != 0 {
			d.dying = append(d.dying, dead{buffer: old.handle, memory: old.memory}) // no frame uses it
		}
	}
	for _, o := range f.f.Ops {
		if o.Pass == nil {
			continue
		}
		for i := range o.Pass.Draws {
			w := &o.Pass.Draws[i]
			k := pipelineKey{w.Shader, w.Blend, o.Pass.Target.Format()}
			if d.pipelines[k] != 0 {
				continue
			}
			b := d.p.NewBatch()
			_, err := d.pipeline(b, k)
			b.Free()
			if err != nil {
				return d.problem(err)
			}
		}
	}
	return nil
}

// aligned returns the room for n bytes of a stream in the staging buffer.
// 256 is the largest alignment that a device may ask for.
func aligned(n int) int { return max(256, (n+255)&^255) }

func (d *Device) send(f *frame, end func(r *recorder)) error {
	for _, t := range f.textures {
		t.old = t.use // prepare may have let others submit
	}
	b := f.b
	r := &recorder{d: d, f: f, b: b}
	at := 0
	for i, s := range f.streams() {
		n := s.Len()
		r.at[i], r.len[i] = at, aligned(n)
		if n > 0 {
			b.Call(d.p.Memcpy(), f.staging.mapped+uint64(at), uint64(f.blocks[i].Ptr), uint64(n))
		}
		at += r.len[i]
	}

	bp, begin := chelper.New[commandBufferBeginInfo](b)
	*begin = commandBufferBeginInfo{SType: 42, Flags: 1} // one time only
	b.Call(d.dv.BeginCommandBuffer, f.cb, uint64(bp)).Check()
	r.early(f.f.Early)
	for _, o := range f.f.Ops {
		switch {
		case o.Pass != nil:
			r.pass(o.Pass)
		case o.Run != nil:
			r.run(o.Run)
		case o.Copy.Dst != nil:
			r.copy(o.Copy)
		default:
			r.upload(o.Upload)
		}
	}
	if end != nil {
		end(r)
	}
	for _, t := range f.textures {
		if t.shared && !t.use.foreign {
			r.want(t, useForeign)
		}
	}
	r.flush()
	b.Call(d.dv.EndCommandBuffer, f.cb).Check()

	fencesP, fences := chelper.New[uint64](b)
	*fences = f.fence
	b.Call(d.dv.ResetFences, d.dev, 1, uint64(fencesP)).Check()
	cbP, cbs := chelper.New[uint64](b)
	*cbs = f.cb
	sp, s := chelper.New[submitInfo](b)
	*s = submitInfo{SType: 4, CommandBufferCount: 1, PCommandBuffers: cbP}
	if d.syncFiles {
		var sem *uint64
		s.SignalSemaphoreCount = 1
		s.PSignalSemaphores, sem = chelper.New[uint64](b)
		*sem = f.semaphore
	}
	b.Call(d.dv.QueueSubmit, d.queue, 1, uint64(sp), f.fence).Check()
	var fd *chelper.FD
	if d.syncFiles {
		fp, n := chelper.New[int64](b)
		*n = -1
		gp, g := chelper.New[semaphoreGetFdInfoKHR](b)
		*g = semaphoreGetFdInfoKHR{SType: 1000079001, Semaphore: f.semaphore, HandleType: syncFD}
		b.Call(d.dv.GetSemaphoreFdKHR, d.dev, uint64(gp), uint64(fp)).Check()
		fd = b.SendFD(fp)
	}
	// The bytes to copy, and textures that the card has not used yet.
	n := at
	for _, t := range f.textures {
		if t.last == 0 {
			n += t.size.X * t.size.Y * t.format.Size()
		}
	}
	if err := d.run(b, n); err != nil {
		var c *chelper.CallError
		if errors.As(err, &c) && c.Func == d.dv.GetSemaphoreFdKHR.Name {
			return d.fail(err) // the card has the frame already
		}
		// Nothing was drawn.
		f.untimed()
		for _, t := range f.textures {
			t.use = t.old
		}
		if err = d.problem(err); d.Err() == nil {
			b.Reset()
			b.Call(d.dv.ResetCommandBuffer, f.cb, 0).Check()
			if err := d.run(b, 0); err != nil {
				return d.fail(err)
			}
		}
		return err
	}
	t := &ticket{fd: -1}
	if fd != nil {
		var err error
		if t.fd, err = fd.Take(); err != nil {
			return d.fail(err)
		}
	} else if err := d.wait(b, fencesP, 1, time.Now()); err != nil {
		return err
	}
	d.serial++
	f.serial, f.ticket, f.state, f.sent = d.serial, t, flying, time.Now()
	for _, t := range f.textures {
		t.last = d.serial
	}
	d.flying = append(d.flying, f)
	d.settle()
	return nil
}

// add notes that the frame uses t.
func (f *frame) add(t device.Texture) (*texture, error) {
	x, ok := t.(*texture)
	if !ok || x.d != f.d || x.freed {
		return nil, errors.New("vulkan: a texture that is missing, freed or another device's")
	}
	if x.mark != f.d.mark {
		x.mark, x.old = f.d.mark, x.use
		f.textures = append(f.textures, x)
	}
	return x, nil
}

func (f *frame) checkUpload(u device.Upload) error {
	t, err := f.add(u.Texture)
	if err != nil {
		return err
	}
	if !inside(t, u.Rect) || u.Offset < 0 || u.Offset%max(4, t.format.Size()) != 0 || u.Offset > f.f.Texels.Len()-u.Rect.Dx()*u.Rect.Dy()*t.format.Size() {
		return fmt.Errorf("vulkan: an upload to %v of a texture of %v", u.Rect, t.size)
	}
	return nil
}

func inside(t *texture, r image.Rectangle) bool {
	return !r.Empty() && r.In(image.Rectangle{Max: t.size})
}

// check finds the mistakes in a frame, which the driver wouldn't, and
// lists the textures that the frame uses.
func (f *frame) check() error {
	f.d.mark++
	if _, err := f.add(f.d.dummy); err != nil {
		return err
	}
	for _, s := range []*device.Stream{&f.f.Instances, &f.f.Paints} {
		if s.Len() > f.d.maxStream {
			return fmt.Errorf("vulkan: %d bytes of instances or paints, the card takes %d", s.Len(), f.d.maxStream)
		}
	}
	for _, u := range f.f.Early {
		if err := f.checkUpload(u); err != nil {
			return err
		}
	}
	for _, o := range f.f.Ops {
		var err error
		switch {
		case o.Pass != nil:
			err = f.checkPass(o.Pass)
		case o.Run != nil:
			err = f.checkRun(o.Run)
		case o.Copy.Dst != nil:
			err = f.checkCopy(o.Copy)
		default:
			err = f.checkUpload(o.Upload)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (f *frame) checkCopy(c device.Copy) error {
	dst, err := f.add(c.Dst)
	if err != nil {
		return err
	}
	src, err := f.add(c.Src)
	if err != nil {
		return err
	}
	to := image.Rectangle{Min: c.At, Max: c.At.Add(c.Rect.Size())}
	if !inside(src, c.Rect) || !inside(dst, to) || src.format != dst.format || src == dst && to.Overlaps(c.Rect) {
		return fmt.Errorf("vulkan: a copy of %v to %v", c.Rect, c.At)
	}
	return nil
}

func (f *frame) checkPass(p *device.Pass) error {
	target, err := f.add(p.Target)
	if err != nil {
		return err
	}
	if !target.target || target.shared || p.Load > device.Discard {
		return errors.New("vulkan: a pass on a texture that is no target, or with a wrong Load")
	}
	n := f.f.Instances.Len() / device.InstanceSize
	for i := range p.Draws {
		w := &p.Draws[i]
		if w.First < 0 || w.Count < 0 || w.First > n || w.Count > n-w.First {
			return fmt.Errorf("vulkan: a draw of the %d instances from %d on, of %d", w.Count, w.First, n)
		}
		if w.Shader >= device.NumShaders || w.Blend.Src >= device.NumFactors || w.Blend.Dst >= device.NumFactors {
			return errors.New("vulkan: a draw with an unknown shader or blend")
		}
		for _, t := range w.Textures {
			if t == nil {
				continue
			}
			x, err := f.add(t)
			if err != nil {
				return err
			}
			if x == target {
				return errors.New("vulkan: a draw reads its own target")
			}
		}
	}
	return nil
}

// Read copies a part of a texture.
func (d *Device) Read(t device.Texture, r image.Rectangle, pix []byte, stride int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	x, ok := t.(*texture)
	if !ok || x.d != d || x.freed {
		return errors.New("vulkan: a read of a texture that is freed or another device's")
	}
	row := r.Dx() * x.format.Size()
	if !inside(x, r) || stride < row || len(pix) < row || (len(pix)-row)/stride < r.Dy()-1 {
		return fmt.Errorf("vulkan: a read of %v into %d bytes with a stride of %d", r, len(pix), stride)
	}
	f, err := d.takeFrame()
	if err != nil {
		return err
	}
	size := row * r.Dy()
	var mem *chelper.Block
	err = d.retry(func() (err error) {
		if mem, err = d.p.Alloc(size); err != nil {
			return d.problem(err)
		}
		return nil
	})
	var buf buffer
	if err == nil {
		defer mem.Free()
		err = d.retry(func() (err error) {
			buf, err = d.newBuffer(size, bufferTransferDst, memoryHostCached)
			return err
		})
	}
	if err != nil {
		f.recycle()
		return err
	}
	err = d.submit(f, func(rec *recorder) {
		f.add(x)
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
	d.dying = append(d.dying, dead{serial: d.serial, buffer: buf.handle, memory: buf.memory})
	if err != nil {
		return err
	}
	// The fence, not the ticket, makes the card's writes visible here.
	b := d.batch
	b.Reset()
	p, fence := chelper.New[uint64](b)
	*fence = f.fence
	if err := d.wait(b, p, 1, f.sent); err != nil {
		return err
	}
	b.Reset()
	b.Call(d.p.Memcpy(), uint64(mem.Ptr), buf.mapped, uint64(size))
	if err := d.run(b, size); err != nil {
		return d.fail(err)
	}
	for y := range r.Dy() {
		copy(pix[y*stride:][:row], mem.Data[y*row:])
	}
	return d.Err() // a Close meanwhile has cleared the memory
}
