package vorbis

import (
	"cmp"
	"math"
	"math/bits"
	"slices"
)

// Limits on the codebooks of a stream together. A few bytes of a setup
// header can declare 2^24 entries, and vectors of 65,535 values for each.
// The books of libvorbis and FFmpeg have some ten thousand entries.
const (
	maxEntries = 1 << 20
	maxVectors = 1 << 22 // values unpacked in advance; other vectors are when they are used
)

// limits is the budget for the setup of a file.
var limits = budget{maxEntries, maxVectors}

// budget is what is left of the limits.
type budget struct{ entries, vectors int }

// codebook is a Huffman code, and for most books a vector for each entry
// (section 3).
type codebook struct {
	dims    int
	entries int

	// fast gives entry<<6 | length for the next fastBits bits, and 0 for
	// longer codewords, which long has in ascending order.
	fast     []uint32
	fastMask uint64
	long     []codeword

	lookup  uint32 // 0: no vectors
	mult    []uint16
	values  int // of lookup type 1: how many there are for a dimension
	low     float64
	delta   float64
	sum     bool      // each value of a vector is added to the one before
	vectors []float32 // all of them, or nil
}

// codeword has its bits at the top of code, the first one highest.
type codeword struct {
	code   uint32
	length uint32
	entry  uint32
}

const fastBits = 10

// unpackFloat is float32_unpack of section 9.2.2.
func unpackFloat(x uint32) float64 {
	v := math.Ldexp(float64(x&0x1fffff), int(x>>21&0x3ff)-788)
	if x>>31 != 0 {
		return -v
	}
	return v
}

// lookupValues is lookup1_values of section 9.2.3: the largest n for which
// n to the power of dims is not above entries.
func lookupValues(entries, dims int) int {
	fits := func(n int) bool {
		p := 1
		for range dims {
			if p > entries/n {
				return false
			}
			if p *= n; n == 1 {
				break
			}
		}
		return p <= entries
	}
	lo, hi := 0, entries+1 // lo fits, hi does not
	for hi-lo > 1 {
		if mid := lo + (hi-lo)/2; fits(mid) {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo
}

func readCodebook(r *bitReader, left *budget) (*codebook, error) {
	if r.read(24) != 0x564342 {
		return nil, badSetup("no codebook where one should begin")
	}
	c := &codebook{dims: int(r.read(16)), entries: int(r.read(24))}
	if left.entries -= c.entries; left.entries < 0 {
		return nil, errBooks
	}
	lengths := make([]uint8, c.entries)
	if r.flag() { // ordered
		length := r.read(5) + 1
		for at := 0; at < c.entries; length++ {
			n := int(r.read(ilog(c.entries - at)))
			if r.end || n > c.entries-at || length > 32 {
				return nil, badSetup("wrong codeword lengths")
			}
			for i := range lengths[at : at+n] {
				lengths[at+i] = uint8(length)
			}
			at += n
		}
	} else {
		sparse := r.flag()
		for i := range lengths {
			if !sparse || r.flag() {
				lengths[i] = uint8(r.read(5) + 1)
			}
			if r.end {
				return nil, errSetupEnd
			}
		}
	}
	if err := c.assign(lengths); err != nil {
		return nil, err
	}

	c.lookup = r.read(4)
	if c.lookup == 0 || r.end {
		return c, nil
	}
	if c.lookup > 2 {
		return nil, badSetup("unknown kind of codebook")
	}
	c.low, c.delta = unpackFloat(r.read(32)), unpackFloat(r.read(32))
	width := uint(r.read(4) + 1)
	c.sum = r.flag()
	n := int64(c.entries) * int64(c.dims)
	all := n
	if c.lookup == 1 {
		c.values = lookupValues(c.entries, c.dims)
		n = int64(c.values)
	}
	if n*int64(width) > int64(len(r.b))*8+int64(r.n) {
		return nil, errSetupEnd
	}
	c.mult = make([]uint16, n)
	for i := range c.mult {
		c.mult[i] = uint16(r.read(width))
	}
	if all <= int64(left.vectors) && all > 0 {
		left.vectors -= int(all)
		c.vectors = make([]float32, all)
		for e := range c.entries {
			if lengths[e] > 0 {
				c.unpack(c.vectors[e*c.dims:(e+1)*c.dims], e)
			}
		}
	}
	return c, nil
}

// unpack sets v to the first values of the vector of an entry.
func (c *codebook) unpack(v []float32, entry int) {
	last := 0.0
	at := entry
	if c.lookup == 2 {
		at *= c.dims
	}
	for i := range v {
		m := at
		if c.lookup == 1 {
			m = at % c.values
			at /= c.values
		} else {
			at++
		}
		x := float64(c.mult[m])*c.delta + c.low + last
		if c.sum {
			last = x
		}
		v[i] = float32(x)
	}
}

// vector returns the first n values of the vector of an entry, or all if
// there are fewer. buf has room for n.
func (c *codebook) vector(entry, n int, buf []float32) []float32 {
	n = min(n, c.dims)
	if c.vectors != nil {
		return c.vectors[entry*c.dims:][:n]
	}
	c.unpack(buf[:n], entry)
	return buf[:n]
}

// assign gives each entry with a length the lowest codeword that is free,
// and builds the tables. A code that leaves some bits without a meaning,
// or that needs more codewords than there are, is refused.
func (c *codebook) assign(lengths []uint8) error {
	used, last, longest := 0, 0, uint8(0)
	for e, l := range lengths {
		if l > 0 {
			used, last = used+1, e
			longest = max(longest, l)
		}
	}
	width := min(int(longest), fastBits)
	c.fastMask = 1<<width - 1
	c.fast = make([]uint32, 1<<width)
	switch {
	case used == 0:
		c.fast = nil // reads of it fail
		return nil
	case used == 1:
		// One entry cannot fill a code: by the erratum of 2015 it has one
		// bit, of either value.
		if longest != 1 {
			return badSetup("codebook of one entry with a long codeword")
		}
		c.fast[0], c.fast[1] = uint32(last)<<6|1, uint32(last)<<6|1
		return nil
	}
	// free holds the free subtree of each depth, if open says that there is
	// one. There is never a second: a codeword is taken from the deepest one
	// that is not too deep, and what it leaves lies deeper than that.
	var free [33]uint32
	open := uint64(1) // the whole tree, at depth 0
	for e, l := range lengths {
		if l == 0 {
			continue
		}
		above := open & (1<<(l+1) - 1)
		if above == 0 {
			return badSetup("codebook with too many codewords")
		}
		depth := uint8(bits.Len64(above) - 1)
		code := free[depth]
		open &^= 1 << depth
		for d := depth + 1; d <= l; d++ {
			free[d] = code | 1<<(32-d)
			open |= 1 << d
		}
		if int(l) > width {
			c.long = append(c.long, codeword{code, uint32(l), uint32(e)})
			continue
		}
		for i := bits.Reverse32(code); i < 1<<width; i += 1 << l {
			c.fast[i] = uint32(e)<<6 | uint32(l)
		}
	}
	if open != 0 {
		return badSetup("codebook with codewords missing")
	}
	slices.SortFunc(c.long, func(a, b codeword) int { return cmp.Compare(a.code, b.code) })
	return nil
}

// decode reads a codeword and returns its entry, or -1 at the end of the
// packet.
func (c *codebook) decode(r *bitReader) int {
	if r.n < 32 {
		r.fill()
	}
	if c.fast == nil {
		r.past()
		return -1
	}
	x := c.fast[r.buf&c.fastMask]
	entry, length := int(x>>6), uint(x&63)
	if x == 0 {
		code := bits.Reverse32(uint32(r.buf))
		lo, hi := 0, len(c.long)
		for hi-lo > 1 {
			if mid := int(uint(lo+hi) >> 1); c.long[mid].code <= code {
				lo = mid
			} else {
				hi = mid
			}
		}
		entry, length = int(c.long[lo].entry), uint(c.long[lo].length)
	}
	if length > r.n {
		r.past()
		return -1
	}
	r.skip(length)
	return entry
}
