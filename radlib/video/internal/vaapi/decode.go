//go:build linux && (amd64 || arm64)

package vaapi

import (
	"errors"
	"fmt"
	"image"
	"sync"
	"time"
	"weak"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic"
)

const (
	// maxFlying is how many pictures the card has at once: enough for it to be
	// busy all the time.
	maxFlying = 4
	// maxRefused is how many pictures in a row the driver may refuse. After
	// that it isn't the video.
	maxRefused = 16
)

// plainFrames is how many frames are copied at once after the samples of one
// were asked for: bringing each one later takes longer. Then it is tried again.
var plainFrames = 30 // tests change it

// Decoder decodes one track. Its methods are for one goroutine at a time; the
// frames can be used and released in any.
type Decoder struct {
	mu sync.Mutex // locked by the methods, and by frames that want their samples

	o     Options
	track media.Track
	codec codec
	name  string
	node  uint64 // the number of the card's device

	p       *chelper.Process
	b       *chelper.Batch
	pool    *pool
	lim     limits
	va      api
	display uint64

	s       *session
	slots   [hwpic.MaxSlots + 1]*surface
	jobs    uint64 // sent
	done    uint64 // of them, done
	flying  []job  // oldest first
	frames  map[uint64]*frame
	queue   []shown // in the order to be shown
	plain   int     // how many of the next frames are copied though they could stay
	refused int     // pictures in a row
	// trouble is what the card said about pictures that it couldn't decode.
	trouble error
	err     error // why the decoder is lost
}

// job is the decoding of a frame or a field.
type job struct {
	n        uint64
	surfaces [2]*surface // the picture, and that with film grain or nil
}

// frame is a frame that was sent off and may be shown.
type frame struct {
	x      *surface
	look   *hwpic.Look
	packet media.Packet // without its data
	job    uint64       // the last one that writes to it
	fields uint8        // that it has, if it came in fields
	scan   scan
}

// shown is a frame on its way to the caller.
type shown struct {
	*frame
	at *media.Packet
}

// Name returns the name of the card.
func (d *Decoder) Name() string { return d.name }

// fail makes the decoder lost.
func (d *Decoder) fail(err error) error {
	if d.err == nil {
		d.err = fmt.Errorf("%w: %w", ErrLost, err)
	}
	return d.err
}

// Decode takes a packet and returns the frames that are ready. It waits only if
// the card has more to do than it should.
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

// forget lets go of all frames and references.
func (d *Decoder) forget() {
	for _, q := range d.queue {
		q.x.release()
	}
	d.queue = nil
	for id := range d.frames {
		d.drop(id)
	}
	for i := range d.slots {
		d.put(i, nil)
	}
	d.trouble = nil
}

func (d *Decoder) drop(id uint64) {
	if f := d.frames[id]; f != nil {
		f.x.release()
		delete(d.frames, id)
	}
}

// put puts a surface into a slot in place of the one there.
func (d *Decoder) put(slot int, x *surface) {
	if x != nil {
		x.retain()
	}
	if old := d.slots[slot]; old != nil {
		old.release()
	}
	d.slots[slot] = x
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
	for _, j := range d.flying {
		j.release()
	}
	d.flying = nil
	if d.s != nil && d.s.blank != nil {
		d.s.blank.release()
		d.s.blank = nil
	}
	d.pool.close()
	d.b.Free()
	d.p = nil
}

func (j *job) release() {
	for _, x := range j.surfaces {
		if x != nil {
			x.release()
		}
	}
}

// carryOut does the steps of a packet and returns the first error.
func (d *Decoder) carryOut(steps []step, p media.Packet) (first error) {
	for _, s := range steps {
		if s.Pic != nil {
			if err := d.send(s.Pic, p); err != nil {
				if d.err != nil {
					return err
				}
				if first == nil {
					first = err
				}
			}
		}
		for _, e := range s.Events {
			f := d.frames[e.Frame] // nil if it couldn't be decoded
			if f == nil {
				continue
			}
			at := e.At
			if at == nil {
				at = &f.packet
			}
			if e.Show && !at.Discard {
				f.x.retain()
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
	var out []*video.Frame
	n := 0
	for n < len(d.queue) && d.queue[n].job <= d.done {
		q := d.queue[n]
		f, e := d.newFrame(q)
		if e != nil {
			d.fail(e)
			break
		}
		out = append(out, f)
		q.x.release()
		n++
	}
	d.queue = d.queue[:copy(d.queue, d.queue[n:])]
	if d.err != nil {
		for _, f := range out {
			f.Release()
		}
		return nil, d.err
	}
	if err == nil {
		err = d.trouble
	}
	d.trouble = nil
	return out, err
}

// newFrame makes a frame of a picture that is done.
func (d *Decoder) newFrame(q shown) (*video.Frame, error) {
	l, s, x := q.look, q.x.s, q.x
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
	crop := l.Crop
	fill := func(f *video.Frame, x *pixels) {
		for i := range f.Format.Planes() {
			p := x.planes[i]
			at := crop.Min.Y>>i*p.stride + crop.Min.X*sample // pairs of chroma are two samples wide
			data := x.block.Data[p.offset:][:p.stride*p.rows]
			f.Planes[i], f.Stride[i] = data[at:len(data):len(data)], p.stride
		}
	}

	if d.plain > 0 {
		d.plain--
	} else if s.keep && !l.Gray && !q.lone() && d.pool.lent.Load() < maxLent {
		ok, err := d.export(x)
		if err != nil {
			return nil, err
		}
		if ok {
			d.lend(f, x, crop, fill)
			return f, nil
		}
		s.keep = false
	}
	if err := d.load(x); err != nil {
		return nil, err
	}
	m := x.mem
	if s.bits > 8 && l.Gray {
		// Drivers leave the chroma of monochrome video as it was.
		p := m.planes[1]
		fillGray(m.block.Data[p.offset:][:p.stride*p.rows])
	}
	if q.lone() {
		// The other field never came: show each line twice.
		for _, p := range m.planes {
			data := m.block.Data[p.offset:]
			for y := int(q.fields - 1); y < p.rows; y += 2 {
				if to := y ^ 1; to < p.rows {
					copy(data[to*p.stride:][:p.stride], data[y*p.stride:][:p.stride])
				}
			}
		}
	}
	fill(f, m)
	give(f, m)
	return f, nil
}

// lend makes f one whose samples stay on the card until somebody asks for them.
// fill gives it its planes then.
func (d *Decoder) lend(f *video.Frame, x *surface, crop image.Rectangle, fill func(*video.Frame, *pixels)) {
	s := *x.shared
	s.At = crop.Min
	lent.Store(weak.Make(f), &lending{x, s})
	d.pool.lent.Add(1)
	f.OnLoad = func(f *video.Frame) error {
		d.mu.Lock()
		defer d.mu.Unlock()
		if err := d.load(x); err != nil {
			return err
		}
		// Who asks once will ask for the next ones too.
		d.plain = plainFrames
		fill(f, x.mem)
		return nil
	}
	give(f, x)
}

// lone reports whether f is a field whose other half never came.
func (f *frame) lone() bool { return f.fields == 1 || f.fields == 2 }

func fillGray(b []byte) {
	for i := range b {
		b[i] = byte(i&1) << 7 // 0x8000, the low byte first
	}
}

// settle takes note of the first n pictures on their way, which are done, and of
// what the driver says about them.
func (d *Decoder) settle(n int) error {
	if n == 0 {
		return nil
	}
	b := d.b
	b.Reset()
	q := calls{b: b}
	for _, j := range d.flying[:n] {
		for _, x := range j.surfaces {
			if x != nil {
				q.call(d.va.SyncSurface, d.display, uint64(x.id))
			}
		}
	}
	b.Timeout = d.lim.batch + time.Duration(n)*d.lim.picture
	if err := b.Run(); err != nil {
		return d.fail(err)
	}
	if err := q.err(); err != nil && d.trouble == nil {
		d.trouble = fmt.Errorf("%w: the card couldn't decode a picture: %w", ErrData, err)
	}
	for i := range d.flying[:n] {
		d.done = d.flying[i].n
		d.flying[i].release()
	}
	d.flying = d.flying[:copy(d.flying, d.flying[n:])]
	return nil
}

// wait waits until job n is done.
func (d *Decoder) wait(n uint64) error {
	k := 0
	for k < len(d.flying) && d.flying[k].n <= n {
		k++
	}
	return d.settle(k)
}

// poll adds the calls that ask the driver how far it is. The function it returns
// is for after the batch and says how many pictures are done.
func (d *Decoder) poll() func() int {
	type answer struct {
		r      chelper.Result
		status *uint32
	}
	answers := make([][]answer, len(d.flying))
	for i, j := range d.flying {
		for _, x := range j.surfaces {
			if x == nil {
				continue
			}
			p, v := chelper.New[uint32](d.b)
			answers[i] = append(answers[i], answer{d.b.Call(d.va.QuerySurfaceStatus, d.display, uint64(x.id), uint64(p)), v})
		}
	}
	return func() int {
		for i, as := range answers {
			for _, a := range as {
				// One that can't say is asked with vaSyncSurface when it
				// has to be done.
				if a.r.Int32() != statusSuccess || *a.status&surfaceReady == 0 {
					return i
				}
			}
		}
		return len(answers)
	}
}

// send sends a picture to the card. An error is about this picture alone unless
// the decoder is lost.
func (d *Decoder) send(p *picture, packet media.Packet) error {
	f := d.frames[p.frame]
	second := f != nil
	if !second {
		d.put(p.slot, nil) // whatever happens, the old one is gone
	}
	if d.s == nil || !d.s.covers(&p.stream) {
		if err := d.newSession(&p.stream); err != nil {
			return d.problem(err)
		}
	}
	s := d.s
	if second && (p.fields == 0 || f.x.s != s) {
		return fmt.Errorf("%w: two fields that don't match", ErrData)
	}
	var missing error
	for _, r := range p.refs {
		if d.slots[r.slot] == nil && !r.optional {
			if missing = fmt.Errorf("%w: a picture refers to one that is missing", ErrData); s.grows {
				// These name each picture that a block refers to, so there is
				// no decoding without one.
				return missing
			}
		}
	}
	if len(d.flying) >= maxFlying {
		if err := d.wait(d.flying[0].n); err != nil {
			return err
		}
	}
	d.bury()

	// The slot keeps the picture that others refer to, and the frame what is
	// shown.
	j := job{n: d.jobs + 1}
	if second {
		j.surfaces[0] = f.x
		f.x.retain()
	} else {
		for i := range 2 {
			if i == 1 && !p.grain {
				break
			}
			x, err := d.take(s)
			if err != nil {
				j.release()
				return d.problem(err)
			}
			j.surfaces[i] = x
		}
	}
	current, show := j.surfaces[0], j.surfaces[0]
	if p.grain && !second {
		show = j.surfaces[1]
	}

	d.b.Reset()
	w := &writer{
		b: d.b, current: current.id, shown: show.id,
		surface: func(slot int) uint32 {
			if x := d.slots[slot]; x != nil {
				return x.id
			}
			return invalidID
		},
		spare: func() uint32 { return s.blank.id },
	}
	p.write(w)
	if w.err != nil {
		j.release()
		return w.err
	}
	q := calls{b: d.b}
	size := w.emit(d, &q, current.id)
	read := d.poll()
	if err := d.run(size); err != nil {
		j.release()
		return d.fail(err)
	}
	ready := read()
	if err := q.err(); err != nil {
		j.release()
		if d.refused++; d.refused >= maxRefused {
			return d.fail(fmt.Errorf("the driver refused %d pictures in a row: %w", d.refused, err))
		}
		return fmt.Errorf("%w: the driver refused a picture: %w", ErrData, err)
	}
	d.refused = 0
	if !second {
		d.put(p.slot, current)
		show.retain()
		f = &frame{x: show, look: p.look, packet: packet, scan: p.scan}
		d.frames[p.frame] = f
	}
	d.jobs++
	f.job, f.fields = d.jobs, f.fields|p.fields
	d.flying = append(d.flying, j)
	if err := d.settle(ready); err != nil {
		return err
	}
	return missing
}

// emit adds the calls that decode a picture, and returns how many bytes they
// copy.
func (w *writer) emit(d *Decoder, q *calls, target uint32) (size int) {
	all := append(w.params[:len(w.params):len(w.params)], w.slices...)
	ids, list := chelper.Slice[uint32](w.b, len(all)+1) // Load reads two at a time
	id := func(i int) ptr { return ids + ptr(4*i) }
	for i := range list {
		list[i] = invalidID
	}
	for i, x := range all {
		q.call(d.va.CreateBuffer, d.display, uint64(d.s.context), uint64(x.kind), uint64(x.size), 1, uint64(x.data), uint64(id(i)))
		size += x.size
	}
	q.call(d.va.BeginPicture, d.display, uint64(d.s.context), uint64(target))
	q.call(d.va.RenderPicture, d.display, uint64(d.s.context), uint64(ids), uint64(len(w.params)))
	q.call(d.va.RenderPicture, d.display, uint64(d.s.context), uint64(id(len(w.params))), uint64(len(w.slices)))
	q.call(d.va.EndPicture, d.display, uint64(d.s.context))
	for i := range all {
		w.b.Call(d.va.DestroyBuffer, d.display, 0).Load(1, id(i))
	}
	return size
}

// problem makes err, from the setup for a picture, one of this package's.
func (d *Decoder) problem(err error) error {
	var s *statusError
	switch {
	case errors.Is(err, ErrUnsupported), errors.Is(err, ErrData), errors.Is(err, ErrLost), errors.Is(err, ErrTooLarge):
		return err
	case errors.As(err, &s), errors.Is(err, chelper.ErrNoRoom):
		return fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	return d.fail(err)
}
