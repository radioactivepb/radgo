package av1

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// With more than one thread, several frames are in work at once, in both steps.
// Reading needs only what the first step gives of the frames before, see
// readState. The second step waits for the rows of the pictures
// that it refers to, see waitRow.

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

// waitRow waits until a plane of the frame is final down to row y, or to its
// end, and returns the picture.
func (f *decoded) waitRow(y, subY int) *picture {
	// A band ends 8 luma rows before a multiple of 64.
	bands := min(((y+1)<<subY+7)>>6+1, f.lastBand)
	if !f.job.Reached(&f.bands, bands) {
		panic(decodeError{errReference})
	}
	return f.pic
}

var errReference = invalid("a reference frame could not be decoded")

// finish does what is left when all bands are filtered.
func (t *frameState) finish() {
	if t.fh.useSuperres {
		t.superres()
		t.result.pic = t.frame
		t.job.Raise(&t.result.bands, t.filters.bands)
	}
}

// end gives the memory of t back. Its result is decoded, or has failed.
func (t *frameState) end() {
	d, result := t.d, t.result
	if result.pic != t.frame {
		d.recycle(t.frame)
	}
	t.frame = nil
	result.err = t.job.Failure()
	for i := range t.refs {
		if f := t.refs[i].frame; f != nil {
			d.release(f)
		}
	}
	t.refs = [totalRefsPerFrame]reference{}
	t.result, t.queue, t.job, t.read, t.primary = nil, nil, nil, nil, nil
	give(&d.pools, &d.pools.frames, t)
	close(result.done)
	d.release(result)
}

// dropFrame gives up the current frame, if there is one that isn't complete.
func (d *Decoder) dropFrame() {
	t := d.cur
	if t == nil {
		return
	}
	d.cur, d.tiles = nil, nil
	t.job.Stop(codec.ErrStopped)
	t.end()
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
