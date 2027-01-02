package av1

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// output is a frame to output that may still be in work.
type output struct {
	done  chan struct{}
	frame *Frame
	err   any

	hidden *decoded // instead of frame, a frame that isn't shown
}

// output is the output process (7.18).
func (d *Decoder) output(f *decoded, w, h, rw, rh, frameType int, existing bool, grain filmGrainParams) {
	limit := maxShownArea
	if !d.bytes {
		if limit = d.MaxPixels; limit == 0 {
			limit = DefaultMaxPixels
		}
	}
	if existing || d.bytes {
		d.shown++
		d.area += uint64(w) * uint64(h)
	}
	if d.MaxPixels >= 0 && d.shown > maxShown && d.area > uint64(limit) {
		panic(decodeError{fmt.Errorf("%w: %d frames of %dx%d shown at once", ErrTooLarge, d.shown, w, h)})
	}
	o := &output{done: make(chan struct{})}
	d.retain(f)
	seq, bytes, tag, threads := d.seq, d.bytes, d.tag, d.threads()
	run := func() {
		defer close(o.done)
		defer d.release(f)
		pic := f.wait()
		if pic == nil {
			o.err = f.err
			return
		}
		job := codec.NewJob()
		job.Run(func() {
			f := newFrame(seq, pic, w, h, rw, rh, frameType, existing)
			d.fill(f, pic, seq, &grain, bytes, threads)
			f.Tag = tag
			o.frame = f
		})
		o.err = job.Failure()
	}
	if threads == 1 {
		run()
	} else {
		go run()
	}
	d.outputs = append(d.outputs, o)
	d.working(o.done)
}

// newFrame makes the frame to output (7.18) of a picture.
func newFrame(s *SequenceHeader, pic *picture, w, h, rw, rh, frameType int, existing bool) *Frame {
	return &Frame{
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
}

// fill gives a frame its samples: those of pic, with film grain.
func (d *Decoder) fill(f *Frame, pic *picture, seq *SequenceHeader, g *filmGrainParams, bytes bool, threads int) {
	var w, h [3]int
	var grain *grainState
	if seq.FilmGrainPresent && g.applyGrain {
		grain = newGrain(d, threads, f.Width, f.Height, pic, g, seq)
	}
	w[0], h[0] = f.Width, f.Height
	for i := 1; i < pic.nplanes; i++ {
		w[i], h[i] = (w[0]+pic.subX)>>pic.subX, (h[0]+pic.subY)>>pic.subY
	}
	narrow := bytes && pic.bitDepth == 8
	var out [3][]uint16 // the planes, unless they are narrow
	if narrow {
		mem := f.memory(d, (w[0]*h[0]+w[1]*h[1]+w[2]*h[2]+1)/2)
		all := codec.AsBytes(mem)
		for i := 0; i < pic.nplanes; i++ {
			n := w[i] * h[i]
			f.Planes[i], all = all[:n:n], all[n:]
			f.Strides[i] = w[i]
		}
	} else {
		var mem []uint16
		if bytes {
			mem = f.memory(d, w[0]*h[0]+w[1]*h[1]+w[2]*h[2])
		}
		for i := 0; i < pic.nplanes; i++ {
			n := w[i] * h[i]
			if bytes {
				out[i], mem = mem[:n:n], mem[n:]
				f.Planes[i], f.Strides[i] = codec.AsBytes(out[i]), 2*w[i]
			} else {
				out[i] = make([]uint16, n)
			}
		}
		if !bytes {
			f.Y, f.U, f.V = out[0], out[1], out[2]
			f.YStride, f.CStride = w[0], w[1]
		}
	}
	const n = 32 // luma rows at a time, those of a stripe of grain
	d.parallel(threads, (h[0]+n-1)/n, func(i int, s *filterScratch) {
		var rows [3][]uint16
		var count [3]int
		for p := 0; p < pic.nplanes; p++ {
			sy := 0
			if p > 0 {
				sy = pic.subY
			}
			y := i * n >> sy
			count[p] = min(n>>sy, h[p]-y)
			src := &pic.planes[p]
			from := src.pix[y*src.stride:]
			if narrow && grain == nil {
				for r := 0; r < count[p]; r++ {
					codec.PackBytes(f.Planes[p][(y+r)*w[p]:][:w[p]], from[r*src.stride:][:w[p]])
				}
				continue
			}
			if narrow {
				s.out[p] = grow(s.out[p], n*w[p])
				rows[p] = s.out[p]
			} else {
				rows[p] = out[p][y*w[p]:]
			}
			for r := 0; r < count[p]; r++ {
				copy(rows[p][r*w[p]:][:w[p]], from[r*src.stride:])
			}
		}
		if grain != nil {
			grain.addNoise(i, rows, w, w, count)
			for p := 0; narrow && p < pic.nplanes; p++ {
				k := count[p] * w[p]
				at := i * n * w[p]
				if p > 0 {
					at >>= pic.subY
				}
				codec.PackBytes(f.Planes[p][at:][:k], rows[p][:k])
			}
		}
		if bytes && !narrow && codec.BigEndian {
			for p := range rows {
				for j, v := range rows[p][:count[p]*w[p]] {
					rows[p][j] = v<<8 | v>>8
				}
			}
		}
	})
}

// memory returns n samples that Release gives back.
func (f *Frame) memory(d *Decoder, n int) []uint16 {
	d.pools.mu.Lock()
	defer d.pools.mu.Unlock()
	free := d.pools.outputs
	for i := len(free) - 1; i >= 0; i-- {
		if len(free[i]) == n {
			f.mem = free[i]
			d.pools.outputs = append(free[:i], free[i+1:]...)
			break
		}
	}
	if f.mem == nil {
		d.pools.outputs = nil // of other sizes
		f.mem = make([]uint16, n)
	}
	f.decoder = d
	return f.mem
}

// Release gives the memory of a frame that Push or Drain returned back to the
// decoder, for a later frame. The frame must not be used any more. Without it
// the garbage collector takes the memory. It may be called from any
// goroutine.
//
// Experimental: new in 1.3.
func (f *Frame) Release() {
	d, mem := f.decoder, f.mem
	f.decoder, f.mem, f.Planes = nil, nil, [3][]byte{}
	if d == nil {
		return
	}
	d.pools.mu.Lock()
	defer d.pools.mu.Unlock()
	if len(d.pools.outputs) < maxPictures {
		d.pools.outputs = append(d.pools.outputs, mem)
	}
}

// Push decodes a temporal unit as Decode does, but for playback: it doesn't
// wait for its frames. While they are still in work, on other goroutines, it
// returns those of earlier calls that are ready, in the order they are shown.
// Call Drain at the end.
//
// The frames have Planes instead of Y, U and V. Release them when they were
// shown. Their Tag is the tag of the call they came with, such as a time
// stamp.
//
// An error may be about data of an earlier call, and frames may come with it.
// The decoder can go on after it with the next key frame.
//
// Experimental: new in 1.3.
func (d *Decoder) Push(data []byte, tag int64) ([]*Frame, error) {
	d.bytes, d.tag = true, tag
	defer func() { d.bytes = false }()
	err := d.decode(data)
	clear(d.frames)
	d.frames = d.frames[:0]
	frames, earlier := d.ready(false)
	if err == nil {
		err = earlier
	}
	return frames, err
}

// Drain waits for the frames that are still in work and returns them, with the
// first error if some failed.
//
// Experimental: new in 1.3.
func (d *Decoder) Drain() ([]*Frame, error) { return d.ready(true) }

// ready returns the frames to output that are ready, up to the first that
// isn't, or all, and what the first that failed did so with. None that is done
// stays: each may be a picture of many megabytes, for a few bytes of a stream.
func (d *Decoder) ready(all bool) (frames []*Frame, err error) {
	for len(d.outputs) > 0 {
		o := d.outputs[0]
		if !all {
			select {
			case <-o.done:
			default:
				return frames, err
			}
		}
		<-o.done
		if o.hidden != nil {
			o.err = o.hidden.err
		}
		copy(d.outputs, d.outputs[1:])
		d.outputs[len(d.outputs)-1] = nil
		d.outputs = d.outputs[:len(d.outputs)-1]
		if o.err != nil && err == nil {
			err = asError(o.err)
		}
		if o.frame != nil {
			frames = append(frames, o.frame)
		}
	}
	return frames, err
}
