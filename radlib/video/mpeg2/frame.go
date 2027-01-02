package mpeg2

import (
	"sync"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// The headers are read by the call that brings a packet. With more than one
// thread the rest is done on other goroutines: slices don't depend on each
// other, only on the frames that they refer to.

// picture is the memory of a frame: Y, U and V in whole macroblocks.
type picture struct {
	planes        [3][]byte
	strides       [3]int
	width, height int
	chroma        int
}

// decoded is a frame that may still be in work: one that others refer to, or
// one to output.
type decoded struct {
	done    chan struct{} // closed when the rest is set
	pic     *picture
	frame   Frame // all but the memory
	damaged bool
	err     any // what decoding failed with
	users   int // see retain
}

// work is a frame to decode: one picture, or two fields.
type work struct {
	d      *Decoder
	out    *decoded
	refs   [2]*decoded // forward and backward; may be nil
	fields []*coded
}

func (w *work) complete() bool {
	return len(w.fields) == 2 || w.fields[0].structure == wholeFrame
}

// startPicture prepares for the slices of the picture whose headers were
// read. d.current stays nil if it isn't to be decoded.
func (d *Decoder) startPicture(tag int64) error {
	p := &d.parser
	h := &p.pic
	if err := p.check(); err != nil {
		d.launch()
		return err
	}
	if w := d.current; w != nil {
		first := w.fields[0]
		if !w.complete() && !p.seqNew && h.structure == wholeFrame^first.structure &&
			(h.typ == pictureB) == (first.typ == pictureB) && h.temporal == first.temporal {
			w.fields = append(w.fields, d.newCoded(w.out.pic))
			return nil
		}
		d.launch()
	}
	if p.seqNew {
		if s := &p.seq; !s.sameFrames(&p.active) {
			d.show()
			d.setRef(&d.before, nil)
			d.setRef(&d.last, nil)
			if err := d.checkSize(s.width, s.height); err != nil {
				p.seqSet = false
				return err
			}
		}
		p.active, p.seqNew = p.seq, false
	}
	return d.startFrame(tag)
}

// maxStarted is the number of frames that a packet may have whatever their size,
// and maxStartedArea the area of all if there are more. Each takes its memory
// until the call returns, however few bytes it has. Usually it is one.
const (
	maxStarted     = 4
	maxStartedArea = 1 << 26
)

func (d *Decoder) startFrame(tag int64) error {
	p := &d.parser
	h := &p.pic
	s := &p.active
	w := &work{d: d}
	switch h.typ {
	case pictureP:
		// Some television streams have no I pictures at all, but P pictures
		// that renew a part of the frame each.
		if d.last == nil && !p.seqPacket {
			return invalid("no key frame before this frame")
		}
		w.refs[0] = d.last
	case pictureB:
		if d.last == nil {
			return invalid("no key frame before this frame")
		}
		w.refs = [2]*decoded{d.before, d.last}
		if d.broken > 0 || d.before == nil && !p.closed {
			return nil
		}
		if d.before == nil {
			w.refs[0] = d.last
		}
	default:
		w.refs[0] = d.last // for what is damaged
	}
	d.started++
	if d.started > maxStarted && int64(d.started)*int64(s.width)*int64(s.height) > maxStartedArea {
		return invalid("%d frames in a packet", d.started)
	}
	for _, r := range w.refs {
		if r != nil {
			d.retain(r)
		}
	}
	out := &decoded{done: make(chan struct{}), users: 1, pic: d.newPicture(s)}
	out.frame = s.frame(h)
	out.frame.Tag = tag
	w.out = out
	w.fields = append(w.fields, d.newCoded(out.pic))
	d.current = w
	if h.typ == pictureB {
		d.output(out)
		return nil
	}
	d.show()
	d.setRef(&d.before, d.last)
	d.setRef(&d.last, out)
	d.setRef(&d.held, out)
	if s.lowDelay {
		d.show()
	}
	// After a broken link the B pictures between the next two frames refer
	// to one that was cut off.
	d.broken = max(0, d.broken-1)
	return nil
}

// show outputs the reference frame that waits for the B pictures before it.
func (d *Decoder) show() {
	if d.held != nil {
		d.output(d.held)
		d.setRef(&d.held, nil)
	}
}

func (d *Decoder) output(f *decoded) {
	d.retain(f)
	d.outputs = append(d.outputs, f)
}

// frame returns what the headers say of a frame.
func (s *sequence) frame(h *pictureHeader) Frame {
	f := Frame{Width: s.width, Height: s.height, Color: s.color, Fields: 2}
	if s.chroma < 3 {
		f.SubsamplingX = 1
	}
	if s.chroma < 2 {
		f.SubsamplingY = 1
	}
	f.RenderWidth, f.RenderHeight = s.renderSize()
	switch {
	case s.progressive:
		if h.repeatFirst {
			f.Fields = 4
			if h.topFirst {
				f.Fields = 6
			}
		}
	case h.structure != wholeFrame:
		f.Interlaced, f.TopFirst = true, h.structure == topField
	default:
		f.Interlaced, f.TopFirst = !h.progressive, h.topFirst
		if h.repeatFirst && h.progressive {
			f.Fields = 3
		}
	}
	return f
}

// pelHeights are the heights of a pixel by its width, in MPEG-1 (2.4.3.2).
var pelHeights = [16]float64{
	2: 0.6735, 3: 0.7031, 4: 0.7615, 5: 0.8055, 6: 0.8437, 7: 0.8935, 8: 0.9157,
	9: 0.9815, 10: 1.0255, 11: 1.0695, 12: 1.0950, 13: 1.1575, 14: 1.2015,
}

func (s *sequence) renderSize() (w, h int) {
	pixel := 1.0 // its width by its height
	if s.mpeg1 {
		if v := pelHeights[s.aspect]; v != 0 {
			pixel = 1 / v
		}
	} else if s.aspect >= 2 && s.aspect <= 4 {
		// The ratio is that of the screen. It may show only a part of the
		// frame, but many streams have a wrong size for that part: believe
		// it if the whole frame then has a usual shape.
		screen := [...]float64{4. / 3, 16. / 9, 2.21}[s.aspect-2]
		width, height := float64(s.width), float64(s.height)
		pixel = screen * height / width
		if s.displayWidth > 0 && s.displayHeight > 0 {
			q := screen * float64(s.displayHeight) / float64(s.displayWidth)
			for _, usual := range []float64{4. / 3, 16. / 9} {
				if r := q * width / height / usual; r > 0.999 && r < 1.001 {
					pixel = q
				}
			}
		}
	}
	return max(1, int(float64(s.width)*pixel+0.5)), s.height
}

// pools keeps memory that frames need again and again.
type pools struct {
	mu       sync.Mutex
	slices   []*slice
	pictures []*picture
}

// maxPictures bounds the pictures that are kept for later frames.
const maxPictures = 12

func (d *Decoder) newPicture(s *sequence) *picture {
	w := (s.width + 15) &^ 15
	h := (s.height + 15) &^ 15
	if !s.progressive {
		h = (s.height + 31) &^ 31
	}
	d.pools.mu.Lock()
	free := d.pools.pictures
	if n := len(free); n > 0 {
		p := free[n-1]
		free[n-1] = nil
		d.pools.pictures = free[:n-1]
		if p.width == w && p.height == h && p.chroma == s.chroma {
			d.pools.mu.Unlock()
			return p
		}
		clear(free) // of other sizes
		d.pools.pictures = free[:0]
	}
	d.pools.mu.Unlock()
	p := &picture{width: w, height: h, chroma: s.chroma}
	for i := range p.planes {
		pw, ph := w, h
		if i > 0 && s.chroma < 3 {
			pw /= 2
		}
		if i > 0 && s.chroma < 2 {
			ph /= 2
		}
		p.planes[i], p.strides[i] = make([]byte, pw*ph), pw
	}
	return p
}

// retain keeps the frame's memory until one more release.
func (d *Decoder) retain(f *decoded) {
	d.pools.mu.Lock()
	f.users++
	d.pools.mu.Unlock()
}

func (d *Decoder) release(f *decoded) {
	d.pools.mu.Lock()
	defer d.pools.mu.Unlock()
	if f.users--; f.users == 0 && len(d.pools.pictures) < maxPictures {
		d.pools.pictures = append(d.pools.pictures, f.pic)
	}
}

func (d *Decoder) setRef(at **decoded, f *decoded) {
	if f != nil {
		d.retain(f)
	}
	old := *at
	*at = f
	if old != nil {
		d.release(old)
	}
}

// maxWork is the number of frames in work at once.
const maxWork = 6

// launch starts decoding the frame whose pictures were collected.
func (d *Decoder) launch() {
	w := d.current
	if w == nil {
		return
	}
	d.current = nil
	s := &d.parser.active
	threads := d.threads(s.width, s.height)
	if threads == 1 {
		w.run(1)
		return
	}
	if len(d.work) == maxWork {
		<-d.work[0]
		copy(d.work, d.work[1:])
		d.work = d.work[:maxWork-1]
	}
	d.work = append(d.work, w.out.done)
	go w.run(threads)
}

// run decodes the frame.
func (w *work) run(threads int) {
	d, out := w.d, w.out
	job := codec.NewJob()
	job.Run(func() {
		var refs [2]*picture
		for i, r := range w.refs {
			if r != nil {
				<-r.done
				refs[i] = r.pic
			}
		}
		for i, c := range w.fields {
			c.refs = refs
			c.second = i == 1
			slices := c.order()
			codec.Parallel(threads, len(slices), d.getSlice, d.putSlice, func(i int, s *slice) {
				s.decode(c, slices[i])
			})
			if c.conceal() {
				out.damaged = true
			}
		}
		if !w.complete() {
			// The other field is missing: show this one twice.
			out.damaged = true
			for i, p := range out.pic.planes {
				stride := out.pic.strides[i]
				for y := (w.fields[0].structure - 1) * stride; y < len(p); y += 2 * stride {
					copy(p[(y/stride^1)*stride:][:stride], p[y:])
				}
			}
		}
	})
	out.err = job.Failure()
	close(out.done)
	for _, r := range w.refs {
		if r != nil {
			d.release(r)
		}
	}
	d.release(out)
}

func (d *Decoder) getSlice() *slice {
	d.pools.mu.Lock()
	defer d.pools.mu.Unlock()
	free := d.pools.slices
	n := len(free)
	if n == 0 {
		return &slice{tables: getTables()}
	}
	s := free[n-1]
	d.pools.slices = free[:n-1]
	return s
}

func (d *Decoder) putSlice(s *slice) {
	s.coded = nil
	d.pools.mu.Lock()
	d.pools.slices = append(d.pools.slices, s)
	d.pools.mu.Unlock()
}

// ready returns the frames to output that are ready, up to the first that
// isn't, or all that were pushed. It adds the first failure of them to err,
// unless that is one already. None that is done stays: each may be a picture of
// many megabytes, for a few bytes of a stream.
func (d *Decoder) ready(all bool, err error) ([]*Frame, error) {
	var frames []*Frame
	for len(d.outputs) > 0 {
		o := d.outputs[0]
		if d.current != nil && d.current.out == o {
			break // its second field is still to come
		}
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
		if o.err != nil {
			d.release(o)
			if err == nil {
				err = asError(o.err)
			}
			continue
		}
		f := new(Frame)
		*f = o.frame
		f.Damaged = o.damaged
		f.Planes, f.Strides = o.pic.planes, o.pic.strides
		for i := range f.Planes {
			rows := f.Height
			if i > 0 {
				rows = (rows + f.SubsamplingY) >> f.SubsamplingY
			}
			n := rows * f.Strides[i]
			f.Planes[i] = f.Planes[i][:n:n]
		}
		f.decoder, f.source = d, o
		frames = append(frames, f)
	}
	return frames, err
}

// Release gives the memory of the frame back to the decoder, for a later
// frame. The frame must not be used any more. Without it the garbage
// collector takes the memory. It may be called from any goroutine.
func (f *Frame) Release() {
	d, source := f.decoder, f.source
	f.decoder, f.source, f.Planes = nil, nil, [3][]byte{}
	if d != nil {
		d.release(source)
	}
}
