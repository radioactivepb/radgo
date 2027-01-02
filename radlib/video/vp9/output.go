package vp9

import (
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/codec"
	hdr "git.radon.win/radon/radgo/radlib/video/internal/vp9"
)

// output is a frame to output that may still be in work.
type output struct {
	done  chan struct{}
	frame *Frame
	err   any
}

// output is the output process (8.9).
func (d *Decoder) output(f *decoded, p *hdr.Picture, tag int64) {
	o := &output{done: make(chan struct{})}
	d.retain(f)
	threads := d.threads(p.Width, p.Height)
	frame := &Frame{
		Width: p.Width, Height: p.Height,
		RenderWidth: p.RenderWidth, RenderHeight: p.RenderHeight,
		BitDepth:     int(p.Color.BitDepth),
		SubsamplingX: int(p.Color.SubsamplingX),
		SubsamplingY: int(p.Color.SubsamplingY),
		Color:        colorInfo(&p.Color),
		Tag:          tag,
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

// colorInfo translates color_space to the code points of ITU-T H.273.
func colorInfo(c *hdr.ColorConfig) media.ColorInfo {
	i := media.ColorInfo{FullRange: c.ColorRange, BitDepth: int(c.BitDepth)}
	switch c.ColorSpace {
	case 1: // BT.601
		i.Primaries, i.Transfer, i.Matrix = 5, 6, 5
	case 2: // BT.709
		i.Primaries, i.Transfer, i.Matrix = 1, 1, 1
	case 3: // SMPTE 170
		i.Primaries, i.Transfer, i.Matrix = 6, 6, 6
	case 4: // SMPTE 240
		i.Primaries, i.Transfer, i.Matrix = 7, 7, 7
	case 5: // BT.2020
		i.Primaries, i.Matrix = 9, 9
		i.Transfer = 14
		if c.BitDepth == 12 {
			i.Transfer = 15
		}
	case 7: // sRGB: G, B and R
		i.Primaries, i.Transfer = 1, 13
		i.FullRange = true
	}
	return i
}

// fill gives a frame its samples: those of pic.
func (d *Decoder) fill(f *Frame, pic *picture, threads int) {
	sample := 1
	if pic.bitDepth > 8 {
		sample = 2
	}
	n := 0
	for i := range pic.planes {
		n += pic.planes[i].w * pic.planes[i].h
	}
	all := codec.AsBytes(f.memory(d, (n*sample+1)/2))
	for i := range pic.planes {
		p := &pic.planes[i]
		n := p.w * p.h * sample
		f.Planes[i], all = all[:n:n], all[n:]
		f.Strides[i] = p.w * sample
	}
	const rows = 32 // luma rows at a time
	none := func() struct{} { return struct{}{} }
	codec.Parallel(threads, (pic.planes[0].h+rows-1)/rows, none, func(struct{}) {}, func(i int, _ struct{}) {
		for plane := range pic.planes {
			p := &pic.planes[plane]
			sy := 0
			if plane > 0 {
				sy = pic.subY
			}
			for y := i * rows >> sy; y < min((i+1)*rows>>sy, p.h); y++ {
				src, dst := p.pix[y*p.stride:][:p.w], f.Planes[plane][y*f.Strides[plane]:][:p.w*sample]
				switch {
				case sample == 1:
					codec.PackBytes(dst, src)
				case codec.BigEndian:
					for x, v := range src {
						dst[2*x], dst[2*x+1] = byte(v), byte(v>>8)
					}
				default:
					copy(dst, codec.AsBytes(src))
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
