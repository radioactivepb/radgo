package aac

import "git.radon.win/radon/radgo/radlib/media/internal/mdct"

// filterBank turns spectra into samples.
type filterBank struct {
	long, short *mdct.MDCT
	block       [1024]float32
	row         [1152 + 128]float32 // eight short blocks
}

func newFilterBank() *filterBank {
	return &filterBank{long: mdct.New(2048), short: mdct.New(256)}
}

// overlap adds the falling half of a block to the rising half of the next.
// Both halves mirror themselves, so half of each says all: last is the first
// half of what falls and next the second half of what rises. w is the window.
func overlap(out, last, next, w []float32) {
	n := len(last)
	w = w[:2*n]
	lo, hi, up, down := out[:n], out[n:2*n], w[:n], w[n:2*n]
	last, next = last[:n], next[:n]
	for i := range lo {
		k := n - 1 - i
		p, q, a, b := last[i], next[k], up[i], down[k]
		lo[i] = p*b - q*a
		hi[k] = p*a + q*b
	}
}

// synthesize sets the 1024 samples of out from coef and the last packet.
func (c *channel) synthesize(f *filterBank) {
	out := c.out[:1024]
	last := c.lastShape
	c.lastShape = c.shape
	if c.block == shortBlock {
		c.finish(last)
		f.shorts(c.coef[:], last, c.shape)
		copy(out[:448], c.tail[:448])
		for i, v := range f.row[:576] {
			out[448+i] = c.tail[448+i] + v
		}
		copy(c.tail[:576], f.row[576:1152])
		clear(c.tail[576:])
		return
	}
	block := f.block[:]
	f.long.Inverse(block, c.coef[:])
	if c.block == stopBlock || c.done {
		c.finish(last)
		// The rising half in full.
		var rise [1024]float32
		half := block[:512]
		if c.block == stopBlock {
			w := windowShort[last&1]
			for i := range 64 {
				rise[448+i] = -half[63-i] * w[i]
				rise[575-i] = half[63-i] * w[127-i]
			}
			copy(rise[576:], half[64:])
		} else {
			w := windowLong[last&1]
			for i := range 512 {
				rise[i] = -half[511-i] * w[i]
				rise[1023-i] = half[511-i] * w[1023-i]
			}
		}
		for i, v := range rise {
			out[i] = c.tail[i] + v
		}
	} else {
		overlap(out, c.tail[:512], block[:512], windowLong[last&1])
	}
	half := block[512:]
	if c.block != startBlock {
		copy(c.tail[:512], half)
		c.done = false
		return
	}
	c.done = true
	copy(c.tail[:448], half)
	w := windowShort[c.shape&1]
	for i := range 64 {
		c.tail[448+i] = half[448+i] * w[127-i]
		c.tail[575-i] = half[448+i] * w[i]
	}
	clear(c.tail[576:])
}

// finish makes tail the half after the window. shape is that of the window.
func (c *channel) finish(shape int) {
	if c.done {
		return
	}
	c.done = true
	w := windowLong[shape&1]
	for i, v := range c.tail[:512] {
		c.tail[i] = v * w[1023-i]
		c.tail[1023-i] = v * w[i]
	}
}

// shorts sets the 1152 samples of row from eight short blocks. first is the
// shape of the first rising half.
func (f *filterBank) shorts(coef []float32, first, shape int) {
	var last [64]float32
	block := f.block[:128]
	w := windowShort[first&1]
	for i := range 8 {
		f.short.Inverse(block, coef[i*128:(i+1)*128])
		overlap(f.row[i*128:], last[:], block[:64], w)
		copy(last[:], block[64:])
		w = windowShort[shape&1]
	}
	var none [64]float32
	overlap(f.row[1024:], last[:], none[:], w)
}
