package aac

import (
	"errors"

	"git.radon.win/radon/radgo/radlib/media/internal/pktdec"
)

// frameSize is how many samples of each channel a packet holds, before SBR
// doubles them.
const frameSize = 1024

// decoder turns packets into samples. It implements pktdec.Codec.
type decoder struct {
	config
	tables   *rateTables
	channels []channel // in the order of the output
	extra    *channel  // for elements that are only read
	bank     *filterBank
	used     [maxBands]bool
	seed     uint32
	buf      []byte

	// With SBR, one for each element of the layout. The output then has
	// twice the rate of the core.
	sbr      []sbrElement
	synth    synthesizer
	stereo   *parametric // makes two channels of one
	psRun    *psRun
	foundSBR bool                            // a packet had some
	noise0   func(e *sbrElement, ch int) int // for tests: where the noise of SBR begins

	stop int // where the last packet had its end mark

	pcm []float32 // the frames of the last packet, interleaved
}

// sbrFill are the types of a fill element with SBR, the second with a
// checksum.
const (
	sbrFill    = 13
	sbrFillCRC = 14
)

func newDecoder(c config) *decoder {
	if !highEfficiency {
		c.sbr, c.ps = 0, 0
	}
	makeTables()
	d := &decoder{config: c, tables: &byRate[c.index], bank: newFilterBank()}
	d.channels = make([]channel, c.layout.channels)
	d.pcm = make([]float32, 2*frameSize*c.layout.channels)
	if highEfficiency && c.sbr == 1 {
		d.addSBR()
		if c.ps == 1 && c.layout.channels == 1 {
			d.addStereo()
		}
	}
	d.Reset(true)
	return d
}

func (d *decoder) addSBR() { d.sbr = make([]sbrElement, len(d.layout.elements)) }

func (d *decoder) addStereo() {
	d.stereo, d.psRun = new(parametric), new(psRun)
	d.pcm = make([]float32, 2*2*frameSize)
}

// probe looks at the first packet for the parts that the setup data doesn't
// tell of.
func (d *decoder) probe(p []byte) {
	if !highEfficiency {
		return
	}
	if d.config.sbr < 0 {
		d.Decode(p)
		if d.foundSBR && d.rate <= 48000 {
			d.addSBR()
			d.config.sbr = 1
		}
	}
	if d.sbr != nil && d.stereo == nil && d.config.ps < 0 && len(d.channels) == 1 {
		d.addStereo()
		d.Reset(true)
		d.Decode(p)
		if !d.stereo.hasHeader {
			d.stereo, d.psRun = nil, nil
		}
	}
	d.Reset(true)
}

// Reset is pktdec.Codec's.
func (d *decoder) Reset(start bool) {
	for i := range d.channels {
		c := &d.channels[i]
		clear(c.tail[:])
		c.done, c.lastShape = false, 0
	}
	if !highEfficiency {
		return
	}
	for i := range d.sbr {
		d.sbr[i].reset()
	}
	if d.stereo != nil {
		d.stereo.reset(start)
	}
}

var (
	errNoSound  = errors.New("a packet without sound")
	errElements = errors.New("more elements than channels")
	errLoud     = errors.New("far too loud")
)

// Decode is pktdec.Codec's. After an error the next packet begins from
// silence.
func (d *decoder) Decode(p []byte) (int, error) {
	n, err := d.decode(p)
	if err != nil {
		d.Reset(false)
	}
	return n, err
}

func (d *decoder) decode(p []byte) (int, error) {
	r := newBitReader(p, &d.buf)
	// The noise depends on the packet alone, so that it is the same after a
	// seek.
	d.seed = hash(p)
	var seen [4]int   // elements by kind
	var filled uint32 // elements of the layout that were there
	last := -1        // the element before, if it can have SBR
	for i := range d.sbr {
		d.sbr[i].present = false
	}
	for {
		kind := r.read(3)
		if r.over() {
			return 0, errEnd
		}
		switch kind {
		case single, pair, lfe:
			at := d.find(kind, r.read(4), seen[kind])
			seen[kind]++
			if at < 0 || filled&(1<<at) != 0 {
				return 0, errElements
			}
			filled |= 1 << at
			var err error
			if e := &d.layout.elements[at]; kind == pair {
				err = d.readPair(&r, &d.channels[e.out[0]], &d.channels[e.out[1]])
			} else {
				err = d.readSingle(&r, &d.channels[e.out[0]])
			}
			if err != nil {
				return 0, err
			}
			last = at
			if kind == lfe {
				last = -1
			}
		case coupling:
			last = -1
			if err := d.readCoupling(&r); err != nil {
				return 0, err
			}
		case data:
			r.skip(4)
			align := r.bit()
			n := r.read(8)
			if n == 255 {
				n += r.read(8)
			}
			if align {
				r.pos = (r.pos + 7) &^ 7
			}
			r.skip(8 * n)
		case program:
			// The layout is settled before.
			if _, err := readProgram(&r, nil); err != nil {
				return 0, err
			}
		case fill:
			n := r.read(4)
			if n == 15 {
				n += r.read(8) - 1
			}
			end := r.pos + 8*n
			if n > 0 && last >= 0 && end <= r.end {
				if t := r.read(4); t == sbrFill || t == sbrFillCRC {
					d.readSBR(r, last, end, t == sbrFillCRC)
				}
			}
			r.pos = end
		case stop:
			d.stop = r.pos - 3
			if filled == 0 {
				return 0, errNoSound
			}
			n := d.finish(filled)
			channels := len(d.channels)
			if d.stereo != nil {
				channels = 2
			}
			// What is no number would stay in the filters of SBR and parametric
			// stereo; an error resets them.
			if pktdec.TooLoud(d.pcm[:n*channels]) {
				return 0, errLoud
			}
			return n, nil
		}
	}
}

// find returns the element of the layout that one in a packet stands for, or
// -1. nth is how many of its kind came before.
func (d *decoder) find(kind, tag, nth int) int {
	for i, e := range d.layout.elements {
		if e.kind != kind {
			continue
		}
		if e.tag == tag || e.tag < 0 && nth == 0 {
			return i
		}
		if e.tag < 0 {
			nth--
		}
	}
	return -1
}

// readSBR reads the SBR part of an element. When it is damaged the sound
// goes on without a high band.
func (d *decoder) readSBR(r bitReader, at, end int, crc bool) {
	d.foundSBR = true
	if !highEfficiency || d.sbr == nil {
		return
	}
	r.end = end
	channels := 1
	if d.layout.elements[at].kind == pair {
		channels = 2
	}
	e := &d.sbr[at]
	if err := e.read(&r, crc, channels, 2*d.rate, d.stereo); err != nil {
		e.present = false
	}
}

func (d *decoder) readSingle(r *bitReader, c *channel) error {
	if err := c.read(d, r, false); err != nil {
		return err
	}
	c.shapeNoise(d.tables)
	return nil
}

func (d *decoder) readPair(r *bitReader, a, b *channel) error {
	mask := 0
	shared := r.bit()
	if shared {
		if err := a.info.read(r, d.tables); err != nil {
			return err
		}
		b.info = a.info
		mask = r.read(2)
		for i := range d.used[:a.n*a.bands] {
			d.used[i] = mask == 2 || mask == 1 && r.bit()
		}
	}
	if err := a.read(d, r, shared); err != nil {
		return err
	}
	if err := b.read(d, r, shared); err != nil {
		return err
	}
	if shared {
		stereo(a, b, &d.used, mask != 0, mask == 1)
	}
	a.shapeNoise(d.tables)
	b.shapeNoise(d.tables)
	return nil
}

// readCoupling reads a coupling channel, which adds to others, and leaves it
// out. No encoder is known to write one.
func (d *decoder) readCoupling(r *bitReader) error {
	if d.extra == nil {
		d.extra = new(channel)
	}
	r.skip(4)
	apart := r.bit()
	gains := 1
	for range r.read(3) + 1 {
		gains++
		if isPair := r.bit(); isPair {
			r.skip(4)
			if left, right := r.bit(), r.bit(); left && right {
				gains++
			}
		} else {
			r.skip(4)
		}
	}
	gains--
	r.skip(4) // how to apply the gains
	c := d.extra
	if err := c.read(d, r, false); err != nil {
		return err
	}
	for range gains - 1 {
		if apart || r.bit() {
			r.symbol(scaleTable)
			continue
		}
		for _, book := range c.book[:c.n*c.bands] {
			if book != bookZero {
				r.symbol(scaleTable)
			}
		}
	}
	return nil
}

// finish makes pcm. filled says which elements the packet had.
func (d *decoder) finish(filled uint32) int {
	size := frameSize
	if d.sbr != nil {
		size *= 2
	}
	for i := range d.layout.elements {
		e := &d.layout.elements[i]
		out := e.out[:1]
		if e.kind == pair {
			out = e.out[:]
		}
		for j, at := range out {
			c := &d.channels[at]
			if filled&(1<<i) == 0 {
				c.quiet()
			}
			c.synthesize(d.bank)
			if !highEfficiency || d.sbr == nil {
				continue
			}
			sbr := &d.sbr[i]
			noiseAt := int(d.seed)
			if d.noise0 != nil {
				noiseAt = d.noise0(sbr, j)
			}
			s := &sbr.ch[j]
			s.process(c.out[:frameSize], sbr, noiseAt&511)
			if d.stereo != nil {
				d.stereo.process(s, d.psRun)
				d.synth.run(&c.out, s.out[:], &s.synth)
				spread(d.pcm, c.out[:size], 0, 2)
				d.synth.run(&c.out, d.stereo.right[:], &d.stereo.synth)
				spread(d.pcm, c.out[:size], 1, 2)
				return size
			}
			d.synth.run(&c.out, s.out[:], &s.synth)
		}
	}
	interleave(d.pcm, d.channels, size)
	return size
}

func interleave(pcm []float32, channels []channel, size int) {
	step := len(channels)
	if step == 2 {
		l, r := channels[0].out[:size], channels[1].out[:size]
		pcm = pcm[:2*size]
		for i := range l {
			pcm[2*i], pcm[2*i+1] = l[i], r[i]
		}
		return
	}
	for at := range channels {
		spread(pcm, channels[at].out[:size], at, step)
	}
}

func spread(pcm, x []float32, at, step int) {
	for _, v := range x {
		pcm[at] = v
		at += step
	}
}

// quiet stands for a channel that the packet leaves out.
func (c *channel) quiet() {
	clear(c.coef[:])
	c.block, c.shape = longBlock, c.lastShape
}

// hash is FNV-1a.
func hash(p []byte) uint32 {
	h := uint32(2166136261)
	for _, b := range p[:min(len(p), 64)] {
		h = (h ^ uint32(b)) * 16777619
	}
	return h
}
