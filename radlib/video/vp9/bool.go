package vp9

import (
	"encoding/binary"
	"math/bits"
)

// boolDecoder is the specification's Boolean decoder (section 9.2).
//
// BoolValue is the top of value: BoolValue = value >> (56 - 0) taken over the
// first 8 bits, and what follows are bits of the stream read ahead, count of
// them. Past the end of the data come zeros.
type boolDecoder struct {
	value uint64 // the 8 bits of BoolValue first, then those read ahead
	rng   uint32
	count int // how many bits of value are read ahead, may be negative
	data  []byte
}

// init is init_bool over data.
func (b *boolDecoder) init(data []byte) error {
	if len(data) == 0 {
		return invalid("no data for the symbols")
	}
	*b = boolDecoder{rng: 255, count: -8, data: data}
	b.fill()
	if b.read(128) != 0 {
		return invalid("marker bit is set")
	}
	return nil
}

// fill reads ahead as many whole bytes as there is room for.
func (b *boolDecoder) fill() {
	n := (56 - 8 - b.count) >> 3 // bytes: 8+count bits are in use
	if n <= 0 {
		return
	}
	if len(b.data) >= 8 {
		w := binary.BigEndian.Uint64(b.data)
		if n < 8 {
			w = w >> (64 - 8*uint(n)) << (64 - 8*uint(n))
		}
		b.value |= w >> uint(8+b.count)
		b.data = b.data[n:]
		b.count += 8 * n
		return
	}
	for ; n > 0; n-- {
		if len(b.data) > 0 {
			b.value |= uint64(b.data[0]) << uint(48-b.count)
			b.data = b.data[1:]
		}
		b.count += 8
	}
}

// norm is by how much a range has to be shifted to have 8 bits.
var norm = func() (t [256]uint8) {
	for i := 1; i < 256; i++ {
		t[i] = uint8(bits.LeadingZeros8(uint8(i)))
	}
	return
}()

// read is read_bool(p).
func (b *boolDecoder) read(p uint8) int {
	split := 1 + ((b.rng-1)*uint32(p))>>8
	big := uint64(split) << 56
	bit := 0
	if b.value >= big {
		b.rng -= split
		b.value -= big
		bit = 1
	} else {
		b.rng = split
	}
	s := norm[uint8(b.rng)]
	b.rng <<= s & 7
	b.value <<= s & 7
	b.count -= int(s)
	if b.count < 0 {
		b.fill()
	}
	return bit
}

// literal is read_literal(n).
func (b *boolDecoder) literal(n int) int {
	x := 0
	for ; n > 0; n-- {
		x = 2*x + b.read(128)
	}
	return x
}

// tree is the tree decoding process (9.3.3) for a tree whose probability of a
// node is probs[node].
func (b *boolDecoder) tree(tree []int8, probs []uint8) int {
	n := 0
	for {
		n = int(tree[n+b.read(probs[n>>1])])
		if n <= 0 {
			return -n
		}
	}
}
