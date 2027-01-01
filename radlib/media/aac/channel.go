package aac

import (
	"errors"
	"math"
)

// The kinds of blocks of a channel's packet.
const (
	longBlock  = 0
	startBlock = 1 // the falling half is that of a short block
	shortBlock = 2 // eight of them
	stopBlock  = 3 // the rising half is that of a short block
)

// Codebooks that are none.
const (
	bookZero      = 0
	bookNoise     = 13
	bookIntensity = 15 // the right channel is the left one, 14 with the other sign
)

var (
	errBands = errors.New("more bands than there are")
	errBook  = errors.New("a wrong codebook")
	errScale = errors.New("a scale factor out of range")
	errPulse = errors.New("wrong pulses")
	errGain  = errors.New("gain control, which AAC-LC does not have")
)

// info is what the two channels of a pair can share.
type info struct {
	block  int
	shape  int // of the falling half of the window
	bands  int // that are coded
	groups [8]uint8
	n      int // groups in use; the blocks of one have the same scale factors
	table  []uint16
}

// maxBands is the most bands times groups.
const maxBands = 8 * 15

// channel is one channel of the packet at hand and what the next one needs.
type channel struct {
	info
	book  [maxBands]uint8
	scale [maxBands]int16 // or the energy of noise, or the position of intensity
	coef  [1024]float32
	tns   [8]shaping
	out   [2048]float32 // 1024 without SBR

	// What the last packet leaves: the half after its middle. tail is, for
	// blocks with a long falling half, a quarter of the block before the
	// window, and for others, with done, all of it after the window.
	tail      [1024]float32
	done      bool
	lastShape int
}

// shaping is the noise shaping (TNS) of a block: filters over its values.
type shaping struct {
	n       int
	filters [3]tnsFilter
}

type tnsFilter struct {
	length, order int
	down          bool
	coef          [32]float32 // from 1 on
}

// read reads ics_info.
func (c *info) read(r *bitReader, rate *rateTables) error {
	r.skip(1)
	c.block, c.shape = r.read(2), r.read(1)
	c.n, c.groups[0] = 1, 1
	if c.block == shortBlock {
		c.table = rate.short
		c.bands = r.read(4)
		for range 7 {
			if r.bit() {
				c.groups[c.n-1]++
			} else {
				c.groups[c.n] = 1
				c.n++
			}
		}
	} else {
		c.table = rate.long
		c.bands = r.read(6)
		if r.bit() {
			return errors.New("prediction, which AAC-LC does not have")
		}
	}
	if c.bands >= len(c.table) {
		c.bands = 0
		return errBands
	}
	return nil
}

// read reads the rest of an individual_channel_stream, up to the spectrum
// before the stereo tools.
func (c *channel) read(d *decoder, r *bitReader, shared bool) error {
	gain := r.read(8)
	if !shared {
		if err := c.info.read(r, d.tables); err != nil {
			return err
		}
	}
	if err := c.readBooks(r); err != nil {
		return err
	}
	if err := c.readScales(r, gain); err != nil {
		return err
	}
	var pulses pulses
	if r.bit() {
		if c.block == shortBlock {
			return errPulse
		}
		pulses.read(r)
		if pulses.band >= len(c.table) {
			return errPulse
		}
	}
	if r.bit() {
		if err := c.readShaping(r); err != nil {
			return err
		}
	} else {
		for i := range c.tns {
			c.tns[i].n = 0
		}
	}
	if r.bit() {
		return errGain
	}
	c.readSpectrum(d, r)
	if pulses.n > 0 {
		c.addPulses(&pulses)
	}
	if r.over() {
		return errEnd
	}
	return nil
}

// readBooks reads section_data.
func (c *channel) readBooks(r *bitReader) error {
	size := 5
	if c.block == shortBlock {
		size = 3
	}
	esc := 1<<size - 1
	for g := range c.n {
		books := c.book[g*c.bands : (g+1)*c.bands]
		for at := 0; at < len(books); {
			book, n := r.read(4), 0
			for {
				k := r.read(size)
				n += k
				if k != esc || n > len(books) {
					break
				}
			}
			switch {
			case book == 12:
				return errBook
			case at+n > len(books):
				return errBands
			case r.over():
				return errEnd
			}
			for ; n > 0; n-- {
				books[at] = uint8(book)
				at++
			}
		}
	}
	return nil
}

// readScales reads scale_factor_data. All the values are differences.
func (c *channel) readScales(r *bitReader, gain int) error {
	noise, position := gain-90, 0
	first := true
	for i, book := range c.book[:c.n*c.bands] {
		switch {
		case book == bookZero:
			c.scale[i] = 0
		case book >= bookIntensity-1:
			position += r.symbol(scaleTable)
			c.scale[i] = int16(min(max(position, -155), 100))
		case book == bookNoise:
			if first {
				noise += r.read(9) - 256
				first = false
			} else {
				noise += r.symbol(scaleTable)
			}
			c.scale[i] = int16(min(max(noise, -100), 155))
		default:
			gain += r.symbol(scaleTable)
			if gain < 0 || gain > 255 {
				return errScale
			}
			c.scale[i] = int16(gain)
		}
	}
	return nil
}

// pulses are values that are added to single lines of the spectrum.
type pulses struct {
	n, band int
	step    [4]int
	size    [4]int
}

func (p *pulses) read(r *bitReader) {
	p.n, p.band = r.read(2)+1, r.read(6)
	for i := range p.n {
		p.step[i], p.size[i] = r.read(5), r.read(4)
	}
}

// addPulses works on values that are already scaled, and finds the numbers
// that were coded again, since pulses are rare.
func (c *channel) addPulses(p *pulses) {
	at, band := int(c.table[p.band]), p.band
	for i := range p.n {
		at += p.step[i]
		for band < c.bands && at >= int(c.table[band+1]) {
			band++
		}
		if band >= c.bands || c.book[band] == bookZero || c.book[band] >= bookNoise {
			continue
		}
		scale := quarter[int(c.scale[band])+scaleOffset]
		v := c.coef[at]
		n := int(math.Round(math.Pow(math.Abs(float64(v/scale)), .75))) + p.size[i]
		x := power[min(n, maxValue)] * scale
		if v <= 0 {
			x = -x
		}
		c.coef[at] = x
	}
}

// readShaping reads tns_data.
func (c *channel) readShaping(r *bitReader) error {
	blocks, nBits, lengthBits, orderBits, most := 1, 2, 6, 5, 20
	if c.block == shortBlock {
		blocks, nBits, lengthBits, orderBits, most = 8, 1, 4, 3, 7
	}
	for i := range blocks {
		t := &c.tns[i]
		t.n = r.read(nBits)
		if t.n == 0 {
			continue
		}
		bits := r.read(1) + 3
		for k := range t.n {
			f := &t.filters[k]
			f.length, f.order = r.read(lengthBits), r.read(orderBits)
			if f.order > most {
				return errors.New("a noise shaping filter is too long")
			}
			if f.order == 0 {
				continue
			}
			f.down = r.bit()
			n := bits - r.read(1)
			var reflect [32]float64
			up, dn := (float64(int(1)<<(bits-1))-.5)/(math.Pi/2), (float64(int(1)<<(bits-1))+.5)/(math.Pi/2)
			for j := range f.order {
				if v := r.read(n); v < 1<<(n-1) {
					reflect[j] = math.Sin(float64(v) / up)
				} else {
					reflect[j] = math.Sin(float64(v-1<<n) / dn)
				}
			}
			f.predictor(reflect[:f.order])
		}
	}
	return nil
}

// predictor sets coef from the reflection coefficients.
func (f *tnsFilter) predictor(reflect []float64) {
	var a, b [32]float64
	a[0] = 1
	for m, k := range reflect {
		m++
		for i := 1; i < m; i++ {
			b[i] = a[i] + k*a[m-i]
		}
		copy(a[1:m], b[1:m])
		a[m] = k
	}
	for i := range f.coef {
		f.coef[i] = float32(a[i])
	}
}

// shapeNoise runs the filters of all blocks over the spectrum.
func (c *channel) shapeNoise(rate *rateTables) {
	blocks, size, limit := 1, 1024, rate.tnsLong
	if c.block == shortBlock {
		blocks, size, limit = 8, 128, rate.tnsShort
	}
	limit = min(limit, c.bands)
	for i := range blocks {
		t := &c.tns[i]
		top := len(c.table) - 1
		for k := range t.n {
			f := &t.filters[k]
			bottom := max(top-f.length, 0)
			from, to := int(c.table[min(bottom, limit)]), int(c.table[min(top, limit)])
			top = bottom
			if f.order > 0 && from < to {
				f.run(c.coef[i*size+from:i*size+to], f.down)
			}
		}
	}
}

// run is y[i] = x[i] - sum of coef[k] y[i-k], from the end if down is set.
func (f *tnsFilter) run(x []float32, down bool) {
	step, at := 1, 0
	if down {
		step, at = -1, len(x)-1
	}
	coef := f.coef[1 : f.order+1]
	for i := range x {
		v := x[at]
		for k, a := range coef[:min(i, len(coef))] {
			v -= a * x[at-(k+1)*step]
		}
		x[at] = v
		at += step
	}
}
