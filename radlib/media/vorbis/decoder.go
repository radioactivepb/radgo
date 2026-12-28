package vorbis

import (
	"math"

	"git.radon.win/radon/radgo/radlib/media/internal/mdct"
)

// decoder turns packets into samples (section 4.3).
type decoder struct {
	id    ident
	setup *setup
	mdct  [2]*mdct.MDCT
	slope [2][]float32
	// r reads the packet at hand. It is kept here because the floors, to
	// which it is passed through an interface, would put a new one on the
	// heap for every packet.
	r bitReader

	// tail is, for each channel, the quarter of the last block after its
	// middle, before the window. last is the size of that block, 0 if there
	// is none.
	tail [][]float32
	last int

	// out holds the samples of the last packet: n for each channel.
	out [][]float32
	n   int

	first int // size of the first block

	specs   [][]float32
	block   []float32
	floors  []floorData
	silent  []bool // channels without a floor
	skip    []bool // and without a residue
	group   [][]float32
	groupNo []bool
	buf     residueBuffers
}

func newDecoder(id ident, s *setup) *decoder {
	d := &decoder{id: id, setup: s}
	for i, n := range id.blocks {
		if i == 1 && n == id.blocks[0] {
			d.mdct[1], d.slope[1] = d.mdct[0], d.slope[0]
			break
		}
		d.mdct[i], d.slope[i] = mdct.New(n), slope(n)
	}
	most := id.blocks[1] / 2
	planes := func(n int) [][]float32 {
		all := make([]float32, n*id.channels)
		p := make([][]float32, id.channels)
		for i := range p {
			p[i] = all[i*n : (i+1)*n : (i+1)*n]
		}
		return p
	}
	d.tail, d.out, d.specs = planes(most/2), planes(most), planes(most)
	d.block = make([]float32, most)
	d.floors = make([]floorData, id.channels)
	d.silent, d.skip = make([]bool, id.channels), make([]bool, id.channels)
	return d
}

// decoderWork is what newDecoder costs, in the unit of setup.work.
func decoderWork(id ident) int { return id.blocks[1] * (id.channels + 1) / 4 }

// restart makes the next packet the first one of a stream.
func (d *decoder) restart() {
	d.reset()
	d.first = 0
}

// reset makes the next packet the first one after a gap. It gives no
// samples, since each block is added to the one before.
func (d *decoder) reset() { d.last, d.n = 0, 0 }

// What a packet was.
type verdict uint8

const (
	good    verdict = iota
	ignored         // not audio
	broken          // nothing is known of it
	loud            // the values make no sense: silence in its place
)

// maxValue is the largest value in a spectrum. One of 1 stands for a full
// scale sine, so only damaged data comes near it.
const maxValue = 64

// blockSize returns the size of the block in a packet, 0 if it has none.
func (d *decoder) blockSize(p []byte) int {
	var r bitReader
	if r.reset(p); r.flag() || r.end {
		return 0
	}
	n := int(r.read(ilog(len(d.setup.modes) - 1)))
	switch {
	case r.end || n >= len(d.setup.modes):
		return 0
	case d.setup.modes[n].long:
		return d.id.blocks[1]
	}
	return d.id.blocks[0]
}

// tooLoud reports whether a value of the spectrum s is maxValue or more,
// or is no number. The bits of a float without its sign are in the order
// of the magnitudes, with what is no number above all of them.
func tooLoud(s []float32) bool {
	limit := int32(math.Float32bits(maxValue))
	over := int32(0)
	for _, x := range s {
		over |= limit - 1 - int32(math.Float32bits(x)&^(1<<31))
	}
	return over < 0
}

// decode sets out and n. A packet that is not good or loud gives no
// samples and changes nothing.
func (d *decoder) decode(p []byte) verdict {
	d.n = 0
	r := &d.r
	if r.reset(p); r.flag() || r.end {
		return ignored
	}
	number := int(r.read(ilog(len(d.setup.modes) - 1)))
	if number >= len(d.setup.modes) {
		return broken
	}
	mode := d.setup.modes[number]
	size := 0
	if mode.long {
		size = 1
		// The sizes of the blocks before and after. They say nothing that
		// those blocks do not say themselves.
		r.read(2)
	}
	if r.end {
		return broken
	}
	half := d.id.blocks[size] / 2
	for _, s := range d.specs {
		clear(s[:half])
	}
	d.spectra(r, &d.setup.mappings[mode.mapping], half)

	v := good
	for ch, s := range d.specs {
		if !d.silent[ch] && tooLoud(s[:half]) {
			v = loud
		}
	}
	for ch, s := range d.specs {
		if d.silent[ch] || v == loud {
			clear(d.block[:half])
		} else {
			d.mdct[size].Inverse(d.block[:half], s[:half])
		}
		if d.last > 0 {
			d.join(d.out[ch], d.tail[ch][:d.last/4], d.block[:half/2])
		}
		copy(d.tail[ch], d.block[half/2:half])
	}
	if d.last > 0 {
		d.n = d.last/4 + half/2
	}
	if d.first == 0 {
		d.first = 2 * half
	}
	d.last = 2 * half
	return v
}

// spectra reads floors and residues, and puts the spectrum of each channel
// that is not silent in specs.
func (d *decoder) spectra(r *bitReader, m *mapping, half int) {
	for ch := range d.specs {
		f := d.setup.floors[m.submaps[m.mux[ch]].floor]
		d.silent[ch] = !f.read(r, &d.floors[ch])
		d.skip[ch] = d.silent[ch]
	}
	if r.end {
		// Without all floors there is nothing.
		for ch := range d.silent {
			d.silent[ch] = true
		}
		return
	}
	for _, c := range m.coupling {
		if !d.skip[c.magnitude] || !d.skip[c.angle] {
			d.skip[c.magnitude], d.skip[c.angle] = false, false
		}
	}
	for i, s := range m.submaps {
		d.group, d.groupNo = d.group[:0], d.groupNo[:0]
		for ch, spec := range d.specs {
			if int(m.mux[ch]) == i {
				d.group = append(d.group, spec[:half])
				d.groupNo = append(d.groupNo, d.skip[ch])
			}
		}
		if len(d.group) > 0 {
			d.setup.residues[s.residue].decode(r, d.group, d.groupNo, &d.buf)
		}
	}
	for i := len(m.coupling) - 1; i >= 0; i-- {
		c := m.coupling[i]
		decouple(d.specs[c.magnitude][:half], d.specs[c.angle][:half])
	}
	for ch, spec := range d.specs {
		if !d.silent[ch] {
			d.setup.floors[m.submaps[m.mux[ch]].floor].apply(&d.floors[ch], spec[:half])
		}
	}
}

// decoupleBranches turns magnitude and angle into two channels. It is what
// decouple does, written plainly.
func decoupleBranches(ms, as []float32) {
	as = as[:len(ms)]
	for i, m := range ms {
		a := as[i]
		switch {
		case m > 0 && a > 0:
			as[i] = m - a
		case m > 0:
			ms[i], as[i] = m+a, m
		case a > 0:
			as[i] = m + a
		default:
			ms[i], as[i] = m-a, m
		}
	}
}

// join adds up the falling half of the last block and the rising half of
// this one, from the middle of the one to the middle of the other. tail is
// the first quarter after the middle of the last block, head the last one
// before the middle of this block; the quarters beyond them mirror them.
func (d *decoder) join(out, tail, head []float32) {
	h := min(len(tail), len(head)) // half of the length on which they overlap
	w := d.slope[0]
	if len(w) != 2*h {
		w = d.slope[1]
	}
	w = w[:2*h]
	flat := len(tail) - h
	copy(out, tail[:flat])
	mix := out[flat : flat+2*h]
	t, b := tail[flat:], head[:h]
	for i := range h {
		j := h - 1 - i
		up, down := w[i], w[2*h-1-i]
		mix[i] = t[i]*down - b[j]*up
		mix[2*h-1-i] = t[i]*up + b[j]*down
	}
	copy(out[flat+2*h:], head[h:])
}
