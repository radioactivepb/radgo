//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"errors"
	"fmt"
	"image"
	"sync"
	"time"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic"
)

// Decoder decodes one track. Its methods are for one goroutine at a time; the
// frames can be used and released in any.
type Decoder struct {
	mu sync.Mutex // locked by the methods, and by frames that want their samples

	o     Options
	track media.Track
	codec codec

	p    *chelper.Process
	b    *chelper.Batch
	pool *pool
	lim  limits
	ld   loaderAPI
	vk   instanceAPI
	dv   deviceAPI
	gpu  *gpu

	instance, dev uint64
	memory        physicalDeviceMemoryProperties
	imports       bool // the card can write into the shared memory
	keep          bool // the card can lend pictures to other programs
	plain         int  // how many of the next frames go to ordinary memory even so
	copier        int  // the queue family that copies the pictures out
	// queues has the one that decodes and, if that can't copy, another.
	queues [2]struct {
		handle    uint64
		semaphore uint64 // counts the jobs that are done
		buffers   [maxFlying]uint64
	}

	// loader copies pictures that were kept on the card.
	loader struct{ buffer, semaphore, count uint64 }

	s      *session
	dying  []dead
	jobs   uint64 // sent
	done   uint64 // of them, done
	flying []*job // oldest first
	frames map[uint64]*frame
	queue  []shown // in the order to be shown
	// trouble is what the card said about pictures that it couldn't decode.
	trouble error
	err     error // why the decoder is lost
}

// job is what is sent to the card at once: the decoding of a frame, or of one
// or two fields of it, and its copy to memory that the app can read.
type job struct {
	n       uint64
	px      *pixels
	queries uint64
	first   int // query
	count   int // of queries
}

// frame is a frame that was sent off and may be shown.
type frame struct {
	px     *pixels
	look   *hwpic.Look
	packet media.Packet // without its data
	job    uint64       // the last one that writes to it
	fields uint8        // that it has, if it came in fields
	scan   scan
	output int // which of the session's outputs it is in, or -1
	s      *session
}

// shown is a frame on its way to the caller.
type shown struct {
	*frame
	at *media.Packet
}

// Open returns a decoder for a track of H.264, H.265, VP9 or AV1.
func Open(t media.Track, o Options) (*Decoder, error) {
	c, op, err := newCodec(t)
	if err != nil {
		return nil, err
	}
	d := &Decoder{o: o, track: t, codec: c, frames: map[uint64]*frame{}}
	if err := d.open(op); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

func (d *Decoder) open(op uint32) error {
	if err := d.start(); err != nil {
		return err
	}
	var known *stream
	if s, ok := d.codec.stream(); ok {
		known = &s
	}
	var err error
	// VP9 gets its actual session parameters from the first packet.
	// Check the track against each card now, before committing to one
	// whose minimum size is too large for the clip.
	probe := known
	if op == opVP9 {
		probe = vp9Probe(d.track)
	}
	if d.gpu, err = d.chooseGPU(op, probe); err != nil {
		return err
	}
	d.copier = d.copies(d.gpu)
	if err := d.createDevice(op); err != nil {
		return err
	}
	if known != nil {
		// Whatever the driver may refuse, it should do now.
		if err := d.newSession(known); err != nil {
			return err
		}
	}
	d.lim = cardLimits
	return nil
}

// Name returns the name of the card.
func (d *Decoder) Name() string { return d.gpu.name }

// lost reports whether err means that the helper or the card is gone.
func (d *Decoder) lost(err error) bool {
	const deviceLost = -4
	var c *chelper.CallError
	if errors.As(err, &c) {
		return c.Result == deviceLost
	}
	return errors.Is(err, chelper.ErrEnded)
}

// fail makes the decoder lost.
func (d *Decoder) fail(err error) error {
	if d.err == nil {
		d.err = fmt.Errorf("%w: %w", ErrLost, err)
	}
	return d.err
}

// Decode takes a packet and returns the frames that are ready. It waits only
// if the card has more to do than it should.
func (d *Decoder) Decode(p media.Packet) ([]*video.Frame, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return nil, d.err
	}
	steps, err := d.codec.next(p)
	p.Data = nil
	if e := d.carryOut(steps, p); e != nil && (err == nil || d.err != nil) {
		err = e
	}
	return d.collect(err)
}

// Drain returns all frames that are left.
func (d *Decoder) Drain() ([]*video.Frame, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return nil, d.err
	}
	err := d.carryOut(d.codec.drain(), media.Packet{})
	if err == nil {
		err = d.wait(d.jobs)
	}
	frames, err := d.collect(err)
	d.forget()
	return frames, err
}

// Reset throws away what is left.
func (d *Decoder) Reset() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return d.err
	}
	d.codec.reset()
	d.forget()
	return nil
}

// forget lets go of all frames and of what the session refers to.
func (d *Decoder) forget() {
	for _, q := range d.queue {
		q.px.release()
	}
	d.queue = nil
	for id := range d.frames {
		d.drop(id)
	}
	d.trouble = nil
	if d.s != nil {
		d.s.fresh = true
		clear(d.s.active[:])
	}
}

func (d *Decoder) drop(id uint64) {
	if f := d.frames[id]; f != nil {
		f.px.release()
		delete(d.frames, id)
	}
}

// Close ends the decoder. Its frames stay as they are.
func (d *Decoder) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.p == nil {
		return
	}
	d.loadLent()
	d.fail(errors.New("it is closed"))
	d.forget()
	d.pool.close() // the helper is gone after it, and with it all that the driver holds
	for _, j := range d.flying {
		j.px.release()
	}
	d.flying = nil
	d.b.Free()
	d.p = nil
}

// carryOut does the steps of a packet and returns the first error.
func (d *Decoder) carryOut(steps []step, p media.Packet) (first error) {
	for i := 0; i < len(steps); i++ {
		var pics [2]*picture
		n := 0
		if pics[0] = steps[i].Pic; pics[0] != nil {
			n = 1
			// Both fields of a frame go in one job, and one copy.
			if pics[0].more && i+1 < len(steps) && len(steps[i].Events) == 0 && steps[i+1].Pic != nil && steps[i+1].Pic.frame == pics[0].frame {
				i++
				pics[1], n = steps[i].Pic, 2
			}
		}
		if n > 0 {
			if err := d.send(pics[:n], p); err != nil {
				if d.err != nil {
					return err
				}
				if first == nil {
					first = err
				}
			}
		}
		for _, e := range steps[i].Events {
			f := d.frames[e.Frame] // nil if it couldn't be decoded
			if f == nil {
				continue
			}
			at := e.At
			if at == nil {
				at = &f.packet
			}
			if e.Show && !at.Discard {
				f.px.retain()
				d.queue = append(d.queue, shown{f, at})
			}
			if e.Last {
				d.drop(e.Frame)
			}
		}
	}
	return first
}

// collect returns the frames that are ready, with err or what else went wrong.
func (d *Decoder) collect(err error) ([]*video.Frame, error) {
	if d.err != nil {
		return nil, d.err
	}
	for _, q := range d.queue {
		if q.job > d.done {
			break
		}
		if q.px.planes != nil && q.lone() {
			// Its lines have to be shown twice, which is done in memory.
			if err := d.load(q.px); err != nil {
				return nil, d.fail(err)
			}
		}
	}
	n, size := 0, 0
	d.b.Reset()
	for n < len(d.queue) && d.queue[n].job <= d.done {
		if x := d.queue[n].px; !x.fetched && x.planes == nil {
			d.b.Call(d.p.Memcpy(), uint64(x.block.Ptr), x.buf.mapped, uint64(x.size))
			x.fetched = true
			size += x.size
		}
		n++
	}
	if size > 0 {
		if e := d.run(size); e != nil {
			return nil, d.fail(e)
		}
	}
	var out []*video.Frame
	for _, q := range d.queue[:n] {
		out = append(out, d.newFrame(q))
		q.px.release()
	}
	d.queue = d.queue[:copy(d.queue, d.queue[n:])]
	if err == nil {
		err = d.trouble
	}
	d.trouble = nil
	return out, err
}

func (d *Decoder) newFrame(q shown) *video.Frame {
	l, s := q.look, q.s
	f := &video.Frame{
		Width: l.Crop.Dx(), Height: l.Crop.Dy(), RenderWidth: l.Render.X, RenderHeight: l.Render.Y,
		Color: l.Color, Chroma: l.Chroma, Key: q.at.Key,
	}
	if q.scan.interlaced && !q.lone() {
		f.Interlaced, f.TopFirst = true, q.scan.topFirst
	}
	if d.track.Timescale > 0 {
		f.Time, f.Duration = media.ToDuration(q.at.PTS, d.track.Timescale), media.ToDuration(q.at.Duration, d.track.Timescale)
	}
	sample := 1
	switch {
	case s.bits == 8 && l.Gray:
		f.Format = video.Gray
	case s.bits == 8:
		f.Format = video.NV12
	default: // there is no gray format with the bits at the top
		f.Format, sample = video.P010, 2
	}
	stride, chromaAt, size, crop := s.stride, s.chromaAt, s.size, l.Crop
	fill := func(f *video.Frame, data []byte) {
		top := crop.Min.Y*stride + crop.Min.X*sample
		f.Planes[0], f.Stride[0] = data[top:chromaAt:chromaAt], stride
		if f.Format.Planes() == 2 {
			top = chromaAt + crop.Min.Y/2*stride + crop.Min.X/2*2*sample
			f.Planes[1], f.Stride[1] = data[top:size:size], stride
		}
	}
	x := q.px
	if x.planes != nil && !q.lone() {
		d.lend(f, x, crop, func(f *video.Frame) { fill(f, x.block.Data) })
		x.give(f)
		return f
	}
	data := x.block.Data
	if s.bits > 8 && l.Gray {
		// Drivers leave the chroma of monochrome video as it was.
		fillGray(data[s.chromaAt:s.size])
	}
	if q.lone() {
		// The other field never came: show each line twice.
		from := int(q.fields - 1)
		for y := from; y < s.size/s.stride; y += 2 {
			if to := y ^ 1; to < s.size/s.stride {
				copy(data[to*s.stride:][:s.stride], data[y*s.stride:][:s.stride])
			}
		}
	}
	fill(f, data)
	x.give(f)
	return f
}

// lone reports whether f is a field whose other half never came.
func (f *frame) lone() bool { return f.fields == 1 || f.fields == 2 }

func fillGray(b []byte) {
	for i := range b {
		b[i] = byte(i&1) << 7 // 0x8000, the low byte first
	}
}

// wait waits until job n is done.
func (d *Decoder) wait(n uint64) error {
	end := time.Now().Add(d.lim.picture)
	for d.done < n {
		b := d.b
		b.Reset()
		sp, sem := chelper.New[uint64](b)
		*sem = d.last()
		vp, v := chelper.New[uint64](b)
		*v = n
		wp, w := chelper.New[semaphoreWaitInfo](b)
		*w = semaphoreWaitInfo{SType: 1000207004, SemaphoreCount: 1, PSemaphores: sp, PValues: vp}
		b.Call(d.dv.WaitSemaphores, d.dev, uint64(wp), uint64(waitTurn)).Check()
		before, read := d.done, d.poll()
		if err := d.run(0); err != nil {
			return d.fail(err)
		}
		if read(); d.done > before {
			end = time.Now().Add(d.lim.picture)
		} else if d.done < n && time.Now().After(end) {
			return d.fail(fmt.Errorf("the card has not decoded a picture in %v", d.lim.picture))
		}
	}
	return nil
}

// last returns the semaphore that is raised when a job is all done.
func (d *Decoder) last() uint64 {
	if d.copier != d.gpu.decode {
		return d.queues[1].semaphore
	}
	return d.queues[0].semaphore
}

// poll adds the calls that ask the card how far it is. The function it returns
// is for after the batch and takes note of the answers.
func (d *Decoder) poll() func() {
	b := d.b
	vp, value := chelper.New[uint64](b)
	b.Call(d.dv.GetSemaphoreCounterValue, d.dev, d.last(), uint64(vp)).Check()
	status := make([][]int32, len(d.flying))
	for i, j := range d.flying {
		if j.queries == 0 {
			continue
		}
		var sp ptr
		sp, status[i] = chelper.Slice[int32](b, j.count)
		b.Call(d.dv.GetQueryPoolResults, d.dev, j.queries, uint64(j.first), uint64(j.count), uint64(4*j.count), uint64(sp), 4, withStatus).Check()
	}
	return func() {
		done := min(*value, d.jobs)
		for i, st := range status {
			j := d.flying[0]
			if j.n > done {
				break
			}
			d.done = j.n
			for _, x := range st {
				if x < 0 && d.trouble == nil {
					d.trouble = fmt.Errorf("%w: the card couldn't decode a picture (status %d)", ErrData, x)
				}
			}
			status[i] = nil
			j.px.release()
			d.flying = d.flying[1:]
		}
	}
}

// send sends the pictures of one frame to the card. An error is about these
// pictures alone unless the decoder is lost.
func (d *Decoder) send(pics []*picture, packet media.Packet) error {
	p := pics[0]
	if d.s == nil || !d.s.covers(&p.stream) {
		if err := d.newSession(&p.stream); err != nil {
			return d.problem(err)
		}
	}
	s := d.s
	if p.slot >= len(s.slots) {
		return fmt.Errorf("%w: a picture buffer of %d, the driver has room for %d", ErrUnsupported, s.stream.slots, len(s.slots))
	}
	if len(d.flying) == maxFlying {
		if err := d.wait(d.flying[0].n); err != nil {
			return err
		}
	}
	d.b.Reset()
	d.bury()

	r := recorder{d: d, s: s, b: d.b, job: int(d.jobs % maxFlying)}
	var missing error
	sent := false
	defer func() {
		if !sent {
			s.active[p.slot] = false
		}
	}()
	for i, p := range pics {
		p.grain = p.grain && s.caps.grain
		if p.coded.X < s.caps.min.X || p.coded.Y < s.caps.min.Y {
			return fmt.Errorf("%w: a picture of %d x %d, the driver decodes from %d x %d", ErrUnsupported, p.coded.X, p.coded.Y, s.caps.min.X, s.caps.min.Y)
		}
		refs, err := s.present(p)
		if err != nil {
			if missing = err; s.grows {
				// These name each picture that a block refers to, so there is
				// no decoding without one.
				return err
			}
		}
		if err := d.setParams(p); err != nil {
			return d.problem(err)
		}
		r.pics[i], r.refs[i], r.params[i] = p, refs, s.params
		s.active[p.slot] = p.ref
		s.slots[p.slot].coded = p.coded
	}
	r.n = len(pics)
	if err := r.placeData(); err != nil {
		return d.problem(err)
	}
	px, err := d.take(s, s.keep && d.plain == 0 && !p.look.Gray)
	if err != nil {
		return d.problem(err)
	}

	f := d.frames[p.frame]
	switch {
	case f == nil:
		f = &frame{output: -1, look: p.look, packet: packet, scan: p.scan}
		d.frames[p.frame] = f
		if !s.caps.coincide || p.grain {
			f.output = s.next
			s.next = (s.next + 1) % len(s.outputs)
			s.outputs[f.output].layout = layoutUndefined
		}
	case f.s != s:
		px.release()
		return fmt.Errorf("%w: two fields that don't match", ErrData)
	default: // the second field came in a packet of its own
		r.second = true
		f.px.release()
	}
	f.px, f.s, f.job = px, s, d.jobs+1
	for _, p := range pics {
		f.fields |= p.fields
	}
	sent = true
	d.plain = max(d.plain-1, 0)
	r.record(f)
	d.jobs++
	px.retain()
	j := &job{n: d.jobs, px: px, queries: s.queries, first: 2 * r.job, count: r.n}
	d.flying = append(d.flying, j)
	read := d.poll()
	if err := d.run(r.total + s.size); err != nil {
		return d.fail(err)
	}
	read()
	s.fresh = false
	return missing
}

// problem makes err, from the setup for a picture, one of this package's.
func (d *Decoder) problem(err error) error {
	switch {
	case d.lost(err):
		return d.fail(err)
	case errors.Is(err, ErrUnsupported), errors.Is(err, ErrData), errors.Is(err, ErrLost), errors.Is(err, ErrTooLarge):
		return err
	}
	return fmt.Errorf("%w: %w", ErrUnsupported, err)
}

// present returns the references of p that the session has, and an error if
// one is missing.
func (s *session) present(p *picture) (refs []reference, err error) {
	n := 0
	for _, r := range p.refs {
		if r.slot >= len(s.slots) || !s.active[r.slot] {
			if !r.optional {
				err = fmt.Errorf("%w: a picture refers to one that is missing", ErrData)
			}
			continue
		}
		if n += r.n; n > min(s.stream.refs, s.caps.refs) {
			return refs, fmt.Errorf("%w: more references than the driver takes", ErrUnsupported)
		}
		refs = append(refs, r)
	}
	return refs, err
}

func (p *picture) extent() extent2D { return toExtent(p.coded) }

func toExtent(p image.Point) extent2D { return extent2D{uint32(p.X), uint32(p.Y)} }
