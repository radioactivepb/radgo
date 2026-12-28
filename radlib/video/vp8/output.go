package vp8

import (
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// output is a frame to output that may still be in work.
type output struct {
	done  chan struct{}
	frame *Frame
	err   any
}

// output makes a frame for the caller of f.
func (d *Decoder) output(f *decoded, tag int64) {
	o := &output{done: make(chan struct{})}
	d.retain(f)
	s := &d.stream
	threads := d.threads(s.width, s.height)
	frame := &Frame{
		Width: s.width, Height: s.height,
		RenderWidth: scaled(s.width, s.scaleX), RenderHeight: scaled(s.height, s.scaleY),
		Color: media.ColorInfo{Matrix: 5, BitDepth: 8}, // BT.601, all that there is
		Tag:   tag,
	}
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
			d.fill(frame, pic, threads)
			o.frame = frame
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

// scaled is a size after the scaling that a key frame asks for (section 9.1).
func scaled(size int, scale uint8) int {
	switch scale {
	case 1:
		return size * 5 / 4
	case 2:
		return size * 5 / 3
	case 3:
		return size * 2
	}
	return size
}

// fill gives a frame its samples: those of pic.
func (d *Decoder) fill(f *Frame, pic *picture, threads int) {
	uvW, uvH := (f.Width+1)/2, (f.Height+1)/2
	f.Strides = [3]int{f.Width, uvW, uvW}
	sizes := [3]int{f.Width * f.Height, uvW * uvH, uvW * uvH}
	all := f.memory(d, sizes[0]+sizes[1]+sizes[2])
	for i, n := range sizes {
		f.Planes[i], all = all[:n:n], all[n:]
	}
	const rows = 32 // luma rows at a time
	none := func() struct{} { return struct{}{} }
	codec.Parallel(threads, (f.Height+rows-1)/rows, none, func(struct{}) {}, func(i int, _ struct{}) {
		for plane := range pic.planes {
			p, from, to, end := &pic.planes[plane], i*rows, (i+1)*rows, f.Height
			if plane > 0 {
				from, to, end = from/2, to/2, uvH
			}
			w := f.Strides[plane]
			for y := from; y < min(to, end); y++ {
				codec.PackBytes(f.Planes[plane][y*w:][:w], p.pix[p.at(0, y):][:w])
			}
		}
	})
}

// memory returns n bytes that Release gives back.
func (f *Frame) memory(d *Decoder, n int) []byte {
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
		f.mem = make([]byte, n)
	}
	f.decoder = d
	return f.mem
}

// Release gives the memory of the frame back to the decoder, for a later
// frame. The frame must not be used any more. Without it the garbage
// collector takes the memory. It may be called from any goroutine.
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

// ready returns the frames to output that are ready, up to the first that
// isn't, or all.
func (d *Decoder) ready(all bool) ([]*Frame, error) {
	var frames []*Frame
	for len(d.outputs) > 0 {
		o := d.outputs[0]
		if !all {
			select {
			case <-o.done:
			default:
				return frames, nil
			}
		}
		<-o.done
		if o.err != nil && len(frames) > 0 {
			return frames, nil // the error comes with the next call
		}
		d.outputs = append(d.outputs[:0], d.outputs[1:]...)
		if o.err != nil {
			return nil, asError(o.err)
		}
		frames = append(frames, o.frame)
	}
	return frames, nil
}
