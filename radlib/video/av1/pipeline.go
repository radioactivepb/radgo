package av1

import "git.radon.win/radon/radgo/radlib/media"

// With more than one thread, several frames are in work at once: while one
// is rebuilt and filtered, the next is read. Reading needs only what the
// first step gives of the frames before; the second step waits for the
// pictures it refers to.

// maxWork is the number of frames and outputs in work at once.
const maxWork = 6

// working adds something that is in work, and waits for the oldest if it is
// too much.
func (d *Decoder) working(done <-chan struct{}) {
	if len(d.work) == maxWork {
		<-d.work[0]
		copy(d.work, d.work[1:])
		d.work = d.work[:maxWork-1]
	}
	d.work = append(d.work, done)
}

// reference is a reference frame of a frame in work.
type reference struct {
	upscaledWidth, frameWidth, frameHeight int
	usable                                 bool // by blocks
	frame                                  *decoded
	pic                                    *picture // of frame, once it is decoded
}

// findReferences sets the reference frames of the new frame t.
func (d *Decoder) findReferences(t *frameState) {
	t.refs = [totalRefsPerFrame]reference{}
	h := t.fh
	if h.frameIsIntra {
		return
	}
	for i, slot := range h.refFrameIdx {
		s := &d.ref[slot]
		if s.frame == nil {
			continue
		}
		d.retain(s.frame)
		t.refs[lastFrame+i] = reference{
			upscaledWidth: s.upscaledWidth, frameWidth: s.frameWidth, frameHeight: s.frameHeight,
			usable: 2*h.frameWidth >= s.upscaledWidth && 2*h.frameHeight >= s.frameHeight &&
				h.frameWidth <= 16*s.upscaledWidth && h.frameHeight <= 16*s.frameHeight,
			frame: s.frame,
		}
	}
}

// waitReferences waits until the reference frames are decoded.
func (t *frameState) waitReferences() {
	for i := range t.refs {
		r := &t.refs[i]
		if r.frame == nil || r.pic != nil {
			continue
		}
		if r.pic = r.frame.wait(); r.pic == nil {
			t.d.failf("a reference frame could not be decoded")
		}
	}
}

// finish runs the filters over the rebuilt frame.
func (t *frameState) finish() {
	if t.fh.loopFilterLevel[0] != 0 || t.fh.loopFilterLevel[1] != 0 {
		t.loopFilterFrame()
	}
	t.result.pic = t.postFilter()
	t.frame = nil
}

// end gives the memory of t back. Its result is decoded, or has failed.
func (t *frameState) end() {
	d, result := t.d, t.result
	if t.frame != nil {
		d.recycle(t.frame)
		t.frame = nil
	}
	if result.pic == nil {
		if result.err = t.job.failure; result.err == nil {
			result.err = errStopped
		}
	}
	for i := range t.refs {
		if f := t.refs[i].frame; f != nil {
			d.release(f)
		}
	}
	t.refs = [totalRefsPerFrame]reference{}
	t.result, t.queue, t.job = nil, nil, nil
	give(&d.pools, &d.pools.frames, t)
	close(result.done)
	d.release(result)
}

// dropFrame gives up the current frame, if there is one.
func (d *Decoder) dropFrame() {
	t := d.cur
	if t == nil {
		return
	}
	d.cur = nil
	if !t.started {
		t.end()
		return
	}
	done := t.result.done
	t.job.stop(errStopped)
	close(t.queue)
	<-done
}

// output is a frame to output that may still be in work.
type output struct {
	done  chan struct{}
	frame *Frame
	err   any
}

// output is the output process (7.18).
func (d *Decoder) output(f *decoded, w, h, rw, rh, frameType int, existing bool, grain filmGrainParams) {
	o := &output{done: make(chan struct{})}
	d.retain(f)
	seq := d.seq
	run := func() {
		defer close(o.done)
		defer d.release(f)
		pic := f.wait()
		if pic == nil {
			o.err = f.err
			return
		}
		job := newFrameJob()
		job.run(func() { o.frame = newFrame(seq, pic, w, h, rw, rh, frameType, existing, &grain) })
		o.err = job.failure
	}
	if d.threads() == 1 {
		run()
	} else {
		go run()
	}
	d.outputs = append(d.outputs, o)
	d.working(o.done)
}

// collect waits for the frames to output.
func (d *Decoder) collect() []*Frame {
	var frames []*Frame
	for _, o := range d.outputs {
		<-o.done
		if o.err != nil {
			panic(o.err)
		}
		frames = append(frames, o.frame)
	}
	return frames
}

// settle waits for everything that is in work and returns what the first
// frame that failed did so with.
func (d *Decoder) settle() (failure any) {
	for _, done := range d.work {
		<-done
	}
	for _, f := range d.frames {
		if f.err != nil && failure == nil {
			failure = f.err
		}
	}
	clear(d.work)
	clear(d.frames)
	clear(d.outputs)
	d.work, d.frames, d.outputs = d.work[:0], d.frames[:0], d.outputs[:0]
	return failure
}

// newFrame makes the frame to output (7.18) of a picture.
func newFrame(s *SequenceHeader, pic *picture, w, h, rw, rh, frameType int, existing bool, grain *filmGrainParams) *Frame {
	f := &Frame{
		Width: w, Height: h, RenderWidth: rw, RenderHeight: rh,
		BitDepth:                pic.bitDepth,
		SubsamplingX:            pic.subX,
		SubsamplingY:            pic.subY,
		Monochrome:              pic.nplanes == 1,
		ColorPrimaries:          s.ColorPrimaries,
		TransferCharacteristics: s.TransferCharacteristics,
		MatrixCoefficients:      s.MatrixCoefficients,
		FullRange:               s.FullRange,
		ChromaSamplePosition:    s.ChromaSamplePosition,
		FrameType:               frameType,
		Existing:                existing,
		Color: media.ColorInfo{
			Primaries: unspecifiedZero(s.ColorPrimaries),
			Transfer:  unspecifiedZero(s.TransferCharacteristics),
			Matrix:    unspecifiedZero(s.MatrixCoefficients),
			FullRange: s.FullRange,
			BitDepth:  pic.bitDepth,
		},
	}
	f.YStride = w
	f.Y = copyPlane(&pic.planes[0], w, h)
	if pic.nplanes > 1 {
		cw := (w + pic.subX) >> pic.subX
		ch := (h + pic.subY) >> pic.subY
		f.CStride = cw
		f.U = copyPlane(&pic.planes[1], cw, ch)
		f.V = copyPlane(&pic.planes[2], cw, ch)
	}
	if s.FilmGrainPresent && grain.applyGrain {
		filmGrain(f, grain, s)
	}
	return f
}
