package theora

import (
	"sync"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// With more than one thread a packet is read on a goroutine of its own, and then
// the samples are made on others, one for each plane. They need rows of the
// frames before, which may still be in work themselves, and wait for those.

// picture is the memory of a frame: Y, U and V in whole macroblocks.
type picture struct {
	planes [3]plane
	format info
}

type plane struct {
	pix                   []byte
	stride, width, height int
}

// decoded is a frame that may still be in work: one that others refer to, or
// one to output.
type decoded struct {
	done  chan struct{} // closed when the frame is ready or has failed
	job   *codec.Job
	rows  [3]codec.Progress // rows of samples, from the bottom, that won't change any more
	pic   *picture
	frame Frame // all but the memory
	users int   // see retain
}

type output struct {
	*decoded
	tag    int64
	repeat bool
}

// work is a frame to make the samples of.
type work struct {
	d      *Decoder
	out    *decoded
	packet *packet
	refs   [4]*decoded // by the reference of a block
}

func (d *Decoder) decode(data []byte, tag int64) error {
	if len(data) > 0 && data[0]&0x80 != 0 {
		return d.header(data)
	}
	if d.setup == nil {
		return invalid("no headers before this frame")
	}
	if len(data) == 0 {
		if d.last == nil {
			return invalid("no key frame before this frame")
		}
		d.output(d.last, tag, true)
		return nil
	}
	if d.layout == nil {
		d.layout = newLayout(&d.info)
	}
	p := d.newPacket()
	if err := p.begin(data, d.golden != nil); err != nil {
		d.putPacket(p)
		return err
	}
	out := &decoded{done: make(chan struct{}), job: codec.NewJob(), users: 1, pic: d.newPicture()}
	in := &d.info
	out.frame = Frame{Width: in.width, Height: in.height, Color: in.color(), Key: p.key}
	out.frame.RenderWidth, out.frame.RenderHeight = in.renderSize()
	out.frame.SubsamplingX, out.frame.SubsamplingY = in.subsampling()
	w := &work{d: d, out: out, packet: p}
	if !p.key {
		w.refs[refLast], w.refs[refGolden] = d.last, d.golden
		d.retain(d.last)
		d.retain(d.golden)
	}
	d.output(out, tag, false)
	if p.key {
		d.setRef(&d.golden, out)
	}
	d.setRef(&d.last, out)
	d.launch(w)
	return nil
}

func (d *Decoder) output(f *decoded, tag int64, repeat bool) {
	d.retain(f)
	d.outputs = append(d.outputs, output{f, tag, repeat})
}

// launch makes the samples of a frame.
func (d *Decoder) launch(w *work) {
	threads := d.threads()
	if threads == 1 {
		w.read()
		for i := range 3 {
			w.out.job.Run(func() { w.plane(i) })
		}
		w.finish()
		return
	}
	// Most of the goroutines wait for others, so there can be one frame for
	// each processor.
	if most := min(threads, d.atOnce()); len(d.work) >= most {
		<-d.work[0]
		d.work = append(d.work[:0], d.work[1:]...)
	}
	d.work = append(d.work, w.out.done)
	go func() {
		w.read()
		var planes sync.WaitGroup
		for i := range 3 {
			planes.Add(1)
			go func() {
				defer planes.Done()
				w.out.job.Run(func() { w.plane(i) })
			}()
		}
		planes.Wait()
		w.finish()
	}()
}

// read reads the packet, which says whether the frame is damaged.
func (w *work) read() {
	w.out.job.Run(func() {
		w.packet.read()
		w.out.frame.Damaged = w.packet.damaged
	})
}

func (w *work) finish() {
	close(w.out.done)
	for _, r := range w.refs {
		if r != nil {
			w.d.release(r)
		}
	}
	w.d.putPacket(w.packet)
	w.d.release(w.out)
}

// pools keeps memory that frames need again and again.
type pools struct {
	mu       sync.Mutex
	pictures []*picture
	keep     int // at most so many
	packets  []*packet
}

// maxAtOnce bounds the samples of luma of the frames that are in work at once.
// A frame can take a few bytes of the stream and 100 MB of memory.
const maxAtOnce = 1 << 27

// atOnce is how many frames may be in work at once.
func (d *Decoder) atOnce() int {
	return max(1, min(8, maxAtOnce/(d.info.codedWidth*d.info.codedHeight)))
}

// maxPictures bounds the pictures that are kept for later frames: those in
// work, two that they refer to, and two that are shown.
const maxPictures = 12

func (d *Decoder) newPicture() *picture {
	in := &d.info
	d.pools.mu.Lock()
	d.pools.keep = min(maxPictures, d.atOnce()+4)
	free := d.pools.pictures
	if n := len(free); n > 0 {
		p := free[n-1]
		free[n-1] = nil
		d.pools.pictures = free[:n-1]
		if p.format == *in {
			d.pools.mu.Unlock()
			return p
		}
		clear(free) // of other sizes
		d.pools.pictures = free[:0]
	}
	d.pools.mu.Unlock()
	p := &picture{format: *in}
	subX, subY := in.subsampling()
	for i := range p.planes {
		w, h := in.codedWidth, in.codedHeight
		if i > 0 {
			w, h = w>>subX, h>>subY
		}
		p.planes[i] = plane{make([]byte, w*h), w, w, h}
	}
	return p
}

func (d *Decoder) newPacket() *packet {
	d.pools.mu.Lock()
	var p *packet
	for n := len(d.pools.packets); n > 0 && p == nil; n-- {
		p = d.pools.packets[n-1]
		d.pools.packets[n-1] = nil
		d.pools.packets = d.pools.packets[:n-1]
		if p.layout != d.layout {
			p = nil
		}
	}
	d.pools.mu.Unlock()
	if p == nil {
		p = newPacket(d.layout)
	}
	p.setup = d.setup
	return p
}

// maxKept is how many bytes of a packet stay for the next. That is enough for
// all the coefficients of a frame of 1920x1080.
const maxKept = 16 << 20

func (d *Decoder) putPacket(p *packet) {
	// A large one would take its memory as long as the decoder is there.
	if 4*cap(p.tokens)+cap(p.data) > maxKept {
		p.tokens, p.data = nil, nil
	}
	d.pools.mu.Lock()
	d.pools.packets = append(d.pools.packets, p)
	d.pools.mu.Unlock()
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
	if f.users--; f.users == 0 && len(d.pools.pictures) < d.pools.keep {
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

// ready returns the frames to output that are ready, up to the first that
// isn't, or all that were pushed.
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
		failure := o.job.Failure()
		if failure != nil && len(frames) > 0 {
			break // the error comes with the next call
		}
		copy(d.outputs, d.outputs[1:])
		d.outputs[len(d.outputs)-1] = output{}
		d.outputs = d.outputs[:len(d.outputs)-1]
		if failure != nil {
			d.release(o.decoded)
			return nil, asError(failure)
		}
		frames = append(frames, d.show(o))
	}
	return frames, nil
}

// show returns the part of the frame that is to be seen.
func (d *Decoder) show(o output) *Frame {
	f := new(Frame)
	*f = o.frame
	f.Tag = o.tag
	if o.repeat {
		f.Key = false
	}
	in := &o.pic.format
	top := in.codedHeight - in.y - in.height
	for i := range f.Planes {
		p := &o.pic.planes[i]
		x, y, w, h := in.x, top, in.width, in.height
		if i > 0 {
			x, y = x>>f.SubsamplingX, y>>f.SubsamplingY
			w, h = (w+f.SubsamplingX)>>f.SubsamplingX, (h+f.SubsamplingY)>>f.SubsamplingY
		}
		from := y*p.stride + x
		to := from + (h-1)*p.stride + w
		f.Planes[i], f.Strides[i] = p.pix[from:to:to], p.stride
	}
	f.decoder, f.source = d, o.decoded
	return f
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
