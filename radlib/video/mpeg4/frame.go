package mpeg4

import (
	"slices"
	"sync"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// The headers are read by the call that brings a packet. Each picture is then
// decoded by one goroutine, as its macroblocks depend on those before them.
// With more than one thread several pictures are in work at once: one waits
// for the rows of the other that it refers to.

// picture is the memory of a frame: Y, U and V in whole macroblocks, and what
// B pictures need to know of them.
type picture struct {
	planes        [3][]byte
	strides       [3]int
	width, height int
	blocks        []blockInfo
}

// decoded is a frame that may still be in work: one that others refer to, or
// one to output.
type decoded struct {
	done    chan struct{} // closed when the rest is set
	job     *codec.Job
	rows    codec.Progress // of macroblocks that are ready
	pic     *picture
	frame   Frame // all but the memory
	damaged bool
	err     any // what decoding failed with
	users   int // see retain
}

// coded is a picture to decode.
type coded struct {
	pictureHeader
	*layer
	encoder encoder
	bits    bitReader // after the header
	data    []byte    // from the header on
	out     *decoded
	pic     *picture
	refs    [2]*decoded // forward and backward; may be nil
	warp    warp

	trueEdges bool // see encoder

	// Of a B picture: the time since the reference before it, and the time
	// between the two; the same in fields.
	since, between           int64
	sinceFields, allOfFields int64
}

// picture starts to decode a picture. more says that it isn't the first of its
// packet.
func (d *Decoder) picture(data []byte, tag int64, more bool) error {
	p := &d.parser
	if p.layer == nil {
		return invalid("no layer header before the picture")
	}
	c := &coded{layer: p.layer, encoder: p.encoder, data: data, trueEdges: p.encoder.trueEdges()}
	h, err := p.readPicture(data, &c.bits)
	if err != nil {
		return err
	}
	c.pictureHeader = h
	ticks := int64(p.layer.ticks)
	var time int64
	if h.typ == pictureB {
		time = (p.older+int64(h.seconds))*ticks + int64(h.tick)
	} else {
		p.older = p.base
		p.base += int64(h.seconds)
		time = p.base*ticks + int64(h.tick)
	}
	if !h.coded && h.typ != pictureB && d.last != nil && (time == d.timeLast || d.owed > 0 && !more && len(data) < placeholder) {
		// It stands for a picture that came before its turn.
		if d.owed > 0 && !more {
			d.owed--
			d.addTag(tag)
		}
		return nil
	}
	if more {
		// It took the place of a picture that follows without one.
		d.owed = min(d.owed+1, maxPicturesInPacket)
	}
	return d.start(c, time, tag, more)
}

// start starts to decode a picture, unless it can't be.
func (d *Decoder) start(c *coded, time, tag int64, more bool) error {
	l := c.layer
	if !c.coded && d.last == nil {
		return nil // there is nothing to show again
	}
	switch c.typ {
	case pictureP, pictureS:
		if d.last == nil {
			return invalid("no key frame before this frame")
		}
		c.refs[0] = d.last
	case pictureB:
		if d.last == nil {
			return invalid("no key frame before this frame")
		}
		if d.before == nil || d.broken > 0 {
			d.leaveOut(tag, more)
			return nil
		}
		c.refs = [2]*decoded{d.before, d.last}
		if !d.times(c, time) {
			d.leaveOut(tag, more)
			return nil
		}
		d.reordered = true
	default:
		c.refs[0] = d.last // for what is damaged
	}
	if c.typ == pictureS {
		c.warp.init(c)
	}
	for _, r := range c.refs {
		if r != nil {
			d.retain(r)
		}
	}
	out := &decoded{done: make(chan struct{}), job: codec.NewJob(), users: 1, pic: d.newPicture(l)}
	out.frame = Frame{
		Width: l.width, Height: l.height,
		RenderWidth: max(1, (l.width*l.pixelW*2+l.pixelH)/(2*l.pixelH)), RenderHeight: l.height,
		Color: l.color, Interlaced: l.interlaced, TopFirst: l.interlaced && c.topFirst,
		Key: c.typ == pictureI && c.coded, Tag: tag,
	}
	c.out, c.pic = out, out.pic
	if !more {
		d.addTag(tag)
	}
	if c.typ == pictureB {
		d.output(out)
	} else {
		d.show()
		d.setRef(&d.before, d.last)
		d.setRef(&d.last, out)
		d.setRef(&d.held, out)
		d.timeBefore, d.timeLast = d.timeLast, time
		if l.lowDelay && !d.reordered {
			d.show()
		}
		// After a broken link the B pictures between the next two frames
		// refer to one that was cut off.
		d.broken = max(0, d.broken-1)
	}
	d.launch(c)
	return nil
}

// times sets the times of a B picture. It returns false if it isn't between
// its references.
func (d *Decoder) times(c *coded, time int64) bool {
	c.since, c.between = time-d.timeBefore, d.timeLast-d.timeBefore
	if c.since <= 0 || c.since >= c.between {
		return false
	}
	if d.frameTicks == 0 {
		d.frameTicks = c.since
	}
	frames := func(t int64) int64 { return (t + d.frameTicks/2) / d.frameTicks }
	first := frames(d.timeBefore)
	c.sinceFields, c.allOfFields = 2*(frames(time)-first), 2*(frames(d.timeLast)-first)
	if c.sinceFields <= 1 || c.sinceFields >= c.allOfFields {
		c.sinceFields, c.allOfFields = 2, 4
	}
	return true
}

// show outputs the reference frame that waits for the B pictures before it.
func (d *Decoder) show() {
	if d.held != nil {
		d.output(d.held)
		d.setRef(&d.held, nil)
	}
}

func (d *Decoder) output(f *decoded) {
	if len(d.tags) > 0 {
		f.frame.Tag = d.tags[0]
		d.tags = slices.Delete(d.tags, 0, 1)
	}
	d.retain(f)
	d.outputs = append(d.outputs, f)
}

// addTag adds the tag of a packet to those for the frames to come.
func (d *Decoder) addTag(tag int64) {
	i, _ := slices.BinarySearch(d.tags, tag)
	d.tags = slices.Insert(d.tags, i, tag)
}

// leaveOut takes away the tag that a B picture would have had, so that the
// frames after it keep theirs.
func (d *Decoder) leaveOut(tag int64, more bool) {
	if !more {
		d.addTag(tag)
	}
	if len(d.tags) > 0 {
		d.tags = slices.Delete(d.tags, 0, 1)
	}
}

// pools keeps memory that frames need again and again.
type pools struct {
	mu       sync.Mutex
	states   []*state
	pictures []*picture
}

// maxPictures bounds the pictures that are kept for later frames.
const maxPictures = 12

func (d *Decoder) newPicture(l *layer) *picture {
	w, h := 16*l.mbW, 16*l.mbH
	d.pools.mu.Lock()
	free := d.pools.pictures
	if n := len(free); n > 0 {
		p := free[n-1]
		free[n-1] = nil
		d.pools.pictures = free[:n-1]
		if p.width == w && p.height == h {
			d.pools.mu.Unlock()
			return p
		}
		clear(free) // of other sizes
		d.pools.pictures = free[:0]
	}
	d.pools.mu.Unlock()
	p := &picture{width: w, height: h, strides: [3]int{w, w / 2, w / 2}, blocks: make([]blockInfo, l.mbW*l.mbH)}
	for i := range p.planes {
		n := w * h
		if i > 0 {
			n /= 4
		}
		p.planes[i] = make([]byte, n)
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

// launch decodes a picture, on a goroutine if there may be several.
func (d *Decoder) launch(c *coded) {
	threads := d.threads(c.width, c.height)
	if threads == 1 {
		d.run(c)
		return
	}
	for len(d.work) >= threads {
		<-d.work[0]
		d.work = slices.Delete(d.work, 0, 1)
	}
	d.work = append(d.work, c.out.done)
	go d.run(c)
}

func (d *Decoder) run(c *coded) {
	out := c.out
	s := d.getState()
	out.job.Run(func() { s.decode(c) })
	out.err = out.job.Failure()
	d.putState(s)
	// Others that wait go on with what is there.
	out.job.Done(&out.rows, c.mbH)
	close(out.done)
	for _, r := range c.refs {
		if r != nil {
			d.release(r)
		}
	}
	d.release(out)
}

func (d *Decoder) getState() *state {
	d.pools.mu.Lock()
	defer d.pools.mu.Unlock()
	free := d.pools.states
	n := len(free)
	if n == 0 {
		return &state{tables: getTables()}
	}
	s := free[n-1]
	d.pools.states = free[:n-1]
	return s
}

func (d *Decoder) putState(s *state) {
	s.coded = nil
	d.pools.mu.Lock()
	d.pools.states = append(d.pools.states, s)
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
		if !all {
			select {
			case <-o.done:
			default:
				return frames, err
			}
		}
		<-o.done
		d.outputs = slices.Delete(d.outputs, 0, 1)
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
				rows = (rows + 1) / 2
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
