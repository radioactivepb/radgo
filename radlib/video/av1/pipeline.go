package av1

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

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
	xScale, yScale                         int  // see refDims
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
			frame:  s.frame,
			xScale: refScale(s.upscaledWidth, h.frameWidth), yScale: refScale(s.frameHeight, h.frameHeight),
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
	t.filterFrame()
	t.result.pic = t.frame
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
		if result.err = t.job.Failure(); result.err == nil {
			result.err = codec.ErrStopped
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
	t.job.Stop(codec.ErrStopped)
	close(t.queue)
	<-done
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
	d.work, d.frames = d.work[:0], d.frames[:0]
	return failure
}
