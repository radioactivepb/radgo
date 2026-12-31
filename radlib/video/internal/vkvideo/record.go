//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"git.radon.win/radon/radgo/internal/chelper"
)

// recorder writes the commands of a job.
type recorder struct {
	d      *Decoder
	s      *session
	b      *chelper.Batch
	job    int // which command buffer, bitstream buffer and queries
	n      int // of pictures
	pics   [2]*picture
	refs   [2][]reference
	params [2]uint64
	second bool // the frame was in an earlier job too

	offsets [2][]uint32 // of the pieces of data, from the start of the picture
	start   [2]int      // of the pictures in the bitstream buffer
	length  [2]int
	total   int
}

var startCode = []byte{0, 0, 1}

// layoutData computes the range of each picture and its piece offsets.
func (r *recorder) layoutData() int {
	d, c := r.d, &r.s.caps
	round := func(x, to int) int { return (x + to - 1) / to * to }
	at := 0
	for i, p := range r.pics[:r.n] {
		at = round(at, c.offsetAlign)
		r.start[i] = at
		// NVIDIA 620.85.02 can corrupt chroma when AV1 tiles start
		// near the beginning of the buffer (#800). Leave one zeroed
		// 256-byte block before the OBU, inside the submitted range.
		if p.stream.op == opAV1 && d.gpu.driver == driverNVIDIA {
			at += 256
		}
		for _, piece := range p.data {
			r.offsets[i] = append(r.offsets[i], uint32(at-r.start[i]))
			if p.startCodes {
				at += len(startCode)
			}
			at += len(piece)
		}
		at = r.start[i] + round(at-r.start[i], c.sizeAlign)
		r.length[i] = at - r.start[i]
	}
	return at
}

// placeData copies the bitstream to where the card reads it.
func (r *recorder) placeData() error {
	d, c := r.d, &r.s.caps
	at := r.layoutData()
	r.total = at
	buf := &r.s.streams[r.job] // of a job that is done
	if at > buf.size {
		d.dying = append(d.dying, dead{buffer: buf.handle, memory: buf.memory})
		*buf = buffer{}
		var err error
		if *buf, err = d.newBuffer(max(at+at/2, 256<<10), bufferDecodeSrc, r.s.writeProfileList(r.b, c.grain), false); err != nil {
			return err
		}
	}
	mp, mem := chelper.Slice[byte](r.b, at)
	if mem == nil {
		return d.run(0) // says why
	}
	for i, p := range r.pics[:r.n] {
		for k, piece := range p.data {
			to := mem[r.start[i]+int(r.offsets[i][k]):]
			if p.startCodes {
				to = to[copy(to, startCode):]
			}
			copy(to, piece)
		}
	}
	r.b.Call(d.p.Memcpy(), buf.mapped, uint64(mp), uint64(at))
	return nil
}

// record records and submits the job that decodes to f.
func (r *recorder) record(f *frame) {
	d, s, b := r.d, r.s, r.b
	q := &d.queues[0]
	cb := q.buffers[r.job]
	r.begin(cb)
	if s.queries != 0 {
		b.Call(d.dv.CmdResetQueryPool, cb, s.queries, uint64(2*r.job), uint64(r.n))
	}
	slot := &s.slots[r.pics[0].slot]
	out := slot
	if f.output >= 0 {
		out = &s.outputs[f.output]
	}
	var bars []imageMemoryBarrier2
	if s.fresh {
		for i := range s.slots {
			bars = s.slots[i].to(bars, layoutDecodeDPB)
		}
	}
	if f.output >= 0 {
		bars = out.to(bars, layoutDecodeDst)
	}
	r.barrier(cb, bars)
	for i, p := range r.pics[:r.n] {
		if i > 0 {
			r.barrier(cb, nil)
		}
		r.decode(cb, i, p, out)
	}

	own := d.copier != d.gpu.decode
	if own {
		b.Call(d.dv.EndCommandBuffer, cb).Check()
		// A picture that is copied can't be referred to at the same time: it
		// is in another layout then. So the next decode waits for the copy,
		// unless the copy is from an output of its own.
		var wait uint64
		if n := d.jobs; n > d.done && (s.caps.coincide || r.second) {
			wait = n
		}
		r.submit(q.handle, cb, d.queues[1].semaphore, wait, q.semaphore, d.jobs+1)
		q = &d.queues[1]
		cb = q.buffers[r.job]
		r.begin(cb)
	}
	r.barrier(cb, out.to(nil, layoutTransferSrc))
	if f.px.planes != nil {
		r.copyPlanes(cb, out, f.px.planes)
	} else {
		r.copy(cb, out, f.px)
	}
	if f.output < 0 {
		bars = out.to(nil, layoutDecodeDPB)
	} else {
		bars = nil
	}
	r.barrier(cb, bars)
	b.Call(d.dv.EndCommandBuffer, cb).Check()
	if own {
		r.submit(q.handle, cb, d.queues[0].semaphore, d.jobs+1, q.semaphore, d.jobs+1)
	} else {
		r.submit(q.handle, cb, 0, 0, q.semaphore, d.jobs+1)
	}
}

func (r *recorder) begin(cb uint64) {
	bp, begin := chelper.New[commandBufferBeginInfo](r.b)
	*begin = commandBufferBeginInfo{SType: 42, Flags: 1} // one time only
	r.b.Call(r.d.dv.BeginCommandBuffer, cb, uint64(bp)).Check()
}

// to adds the barrier that brings t into a layout.
func (t *texture) to(bars []imageMemoryBarrier2, layout uint32) []imageMemoryBarrier2 {
	if t.layout == layout {
		return bars
	}
	bars = append(bars, imageMemoryBarrier2{
		SType: 1000314002, SrcStageMask: stageAll, SrcAccessMask: accessWrite, DstStageMask: stageAll, DstAccessMask: accessRead | accessWrite,
		OldLayout: t.layout, NewLayout: layout, SrcQueueFamilyIndex: familyIgnored, DstQueueFamilyIndex: familyIgnored,
		Image: t.image, SubresourceRange: imageSubresourceRange{AspectMask: aspectColor, LevelCount: 1, BaseArrayLayer: t.layer, LayerCount: 1},
	})
	t.layout = layout
	return bars
}

// barrier makes everything after it wait for everything before it, and shows
// the app what was copied. Finer ones would gain nothing: a video queue does
// one thing after the other anyway.
func (r *recorder) barrier(cb uint64, bars []imageMemoryBarrier2) {
	mp, m := chelper.New[memoryBarrier2](r.b)
	*m = memoryBarrier2{
		SType: 1000314000, SrcStageMask: stageAll, SrcAccessMask: accessWrite,
		DstStageMask: stageAll | stageHost, DstAccessMask: accessRead | accessWrite | accessHostRead,
	}
	ip, list := chelper.Slice[imageMemoryBarrier2](r.b, len(bars))
	copy(list, bars)
	dp, dep := chelper.New[dependencyInfo](r.b)
	*dep = dependencyInfo{SType: 1000314003, MemoryBarrierCount: 1, PMemoryBarriers: mp, ImageMemoryBarrierCount: uint32(len(bars)), PImageMemoryBarriers: ip}
	r.b.Call(r.d.dv.CmdPipelineBarrier2, cb, uint64(dp))
}

// submit sends a command buffer off, once wait has reached value; a value of 0
// is nothing to wait for. When it is done signal goes up to n.
func (r *recorder) submit(queue, cb, wait, value, signal, n uint64) {
	b := r.b
	cp, c := chelper.New[commandBufferSubmitInfo](b)
	*c = commandBufferSubmitInfo{SType: 1000314006, CommandBuffer: cb}
	gp, g := chelper.New[semaphoreSubmitInfo](b)
	*g = semaphoreSubmitInfo{SType: 1000314005, Semaphore: signal, Value: n, StageMask: stageAll}
	sp, s := chelper.New[submitInfo2](b)
	*s = submitInfo2{SType: 1000314004, CommandBufferInfoCount: 1, PCommandBufferInfos: cp, SignalSemaphoreInfoCount: 1, PSignalSemaphoreInfos: gp}
	if value > 0 {
		wp, w := chelper.New[semaphoreSubmitInfo](b)
		*w = semaphoreSubmitInfo{SType: 1000314005, Semaphore: wait, Value: value, StageMask: stageAll}
		s.WaitSemaphoreInfoCount, s.PWaitSemaphoreInfos = 1, wp
	}
	b.Call(r.d.dv.QueueSubmit2, queue, 1, uint64(sp), 0).Check()
}

// resource writes what Vulkan needs to find a picture.
func (r *recorder) resource(t *texture, size extent2D) videoPictureResourceInfo {
	return videoPictureResourceInfo{SType: 1000023002, CodedExtent: size, BaseArrayLayer: t.layer, ImageViewBinding: t.view}
}

// decode records the decoding of picture i to out.
func (r *recorder) decode(cb uint64, i int, p *picture, out *texture) {
	d, s, b := r.d, r.s, r.b
	refs := r.refs[i]
	// The slots that are bound: those that p refers to, and at the end its
	// own unless it is among them, as with the second field of a frame.
	sp, slots := chelper.Slice[videoReferenceSlotInfo](b, len(refs)+1)
	pp, places := chelper.Slice[videoPictureResourceInfo](b, len(refs)+1)
	mine := false
	for k, f := range refs {
		t := &s.slots[f.slot]
		places[k] = r.resource(t, toExtent(t.coded))
		slots[k] = videoReferenceSlotInfo{SType: 1000023011, PNext: f.info(b), SlotIndex: int32(f.slot), PPictureResource: at(pp, places, k)}
		mine = mine || f.slot == p.slot
	}
	last := len(refs)
	places[last] = r.resource(&s.slots[p.slot], p.extent())
	setup := p.setup(b)
	slots[last] = videoReferenceSlotInfo{SType: 1000023011, PNext: setup, SlotIndex: -1, PPictureResource: at(pp, places, last)}
	bound := len(slots)
	if mine {
		bound--
	}
	bp, begin := chelper.New[videoBeginCodingInfo](b)
	*begin = videoBeginCodingInfo{SType: 1000023008, VideoSession: s.handle, VideoSessionParameters: r.params[i], ReferenceSlotCount: uint32(bound), PReferenceSlots: sp}
	b.Call(d.dv.CmdBeginVideoCodingKHR, cb, uint64(bp))
	if s.fresh && i == 0 {
		cp, c := chelper.New[videoCodingControlInfo](b)
		*c = videoCodingControlInfo{SType: 1000023010, Flags: codingReset}
		b.Call(d.dv.CmdControlVideoCodingKHR, cb, uint64(cp))
	}
	if s.queries != 0 {
		b.Call(d.dv.CmdBeginQuery, cb, s.queries, uint64(2*r.job+i), 0)
	}
	tp, to := chelper.New[videoReferenceSlotInfo](b)
	*to = slots[last]
	to.SlotIndex = int32(p.slot)
	ip, info := chelper.New[videoDecodeInfo](b)
	*info = videoDecodeInfo{
		SType: 1000024000, SrcBuffer: s.streams[r.job].handle, SrcBufferOffset: uint64(r.start[i]), SrcBufferRange: uint64(r.length[i]),
		DstPictureResource: r.resource(out, p.extent()), PSetupReferenceSlot: tp, ReferenceSlotCount: uint32(len(refs)), PReferenceSlots: sp,
	}
	info.PNext = p.info(b, r.offsets[i], func(slot int) bool {
		for _, f := range refs {
			if f.slot == slot {
				return true
			}
		}
		return false
	})
	b.Call(d.dv.CmdDecodeVideoKHR, cb, uint64(ip))
	if s.queries != 0 {
		b.Call(d.dv.CmdEndQuery, cb, s.queries, uint64(2*r.job+i))
	}
	ep, end := chelper.New[videoEndCodingInfo](b)
	*end = videoEndCodingInfo{SType: 1000023009}
	b.Call(d.dv.CmdEndVideoCodingKHR, cb, uint64(ep))
}

// copy copies the whole image: queues can have a coarse grid for parts of one.
func (r *recorder) copy(cb uint64, t *texture, to *pixels) {
	s := r.s
	sample := 1
	if s.bits > 8 {
		sample = 2
	}
	w, h := uint32(s.extent.X), uint32(s.extent.Y)
	rp, regions := chelper.Slice[bufferImageCopy](r.b, 2)
	regions[0] = bufferImageCopy{
		BufferRowLength: uint32(s.stride / sample), BufferImageHeight: h,
		ImageSubresource: imageSubresourceLayers{AspectMask: aspectPlane0, BaseArrayLayer: t.layer, LayerCount: 1},
		ImageExtent:      extent3D{w, h, 1},
	}
	regions[1] = bufferImageCopy{
		BufferOffset: uint64(s.chromaAt), BufferRowLength: uint32(s.stride / sample / 2), BufferImageHeight: (h + 1) / 2,
		ImageSubresource: imageSubresourceLayers{AspectMask: aspectPlane1, BaseArrayLayer: t.layer, LayerCount: 1},
		ImageExtent:      extent3D{(w + 1) / 2, (h + 1) / 2, 1},
	}
	r.b.Call(r.d.dv.CmdCopyImageToBuffer, cb, t.image, layoutTransferSrc, to.buf.handle, 2, uint64(rp))
}
