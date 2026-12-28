package codec

import (
	"encoding/binary"
	"math/bits"
)

// BoolDecoder is the Boolean decoder of VP8 and VP9 (section 9.2 of the VP9
// specification, section 7 of RFC 6386).
//
// The first 8 bits of Value are BoolValue, and what follows are bits of the
// stream read ahead, Count of them. Past the end of the data come zeros.
type BoolDecoder struct {
	Value uint64 // the 8 bits of BoolValue first, then those read ahead
	Range uint32
	Count int // how many bits of Value are read ahead, may be negative
	data  []byte
}

// Init starts to read data.
func (b *BoolDecoder) Init(data []byte) {
	*b = BoolDecoder{Range: 255, Count: -8, data: data}
	b.Fill()
}

// Fill reads ahead as many whole bytes as there is room for.
func (b *BoolDecoder) Fill() {
	n := (56 - 8 - b.Count) >> 3 // bytes: 8+count bits are in use
	if n <= 0 {
		return
	}
	if len(b.data) >= 8 {
		w := binary.BigEndian.Uint64(b.data)
		if n < 8 {
			w = w >> (64 - 8*uint(n)) << (64 - 8*uint(n))
		}
		b.Value |= w >> uint(8+b.Count)
		b.data = b.data[n:]
		b.Count += 8 * n
		return
	}
	for ; n > 0; n-- {
		if len(b.data) > 0 {
			b.Value |= uint64(b.data[0]) << uint(48-b.Count)
			b.data = b.data[1:]
		}
		b.Count += 8
	}
}

// Norm is by how much a range has to be shifted to have 8 bits.
var Norm = func() (t [256]uint8) {
	for i := 1; i < 256; i++ {
		t[i] = uint8(bits.LeadingZeros8(uint8(i)))
	}
	return
}()

// Read is read_bool(p).
func (b *BoolDecoder) Read(p uint8) int {
	split := 1 + ((b.Range-1)*uint32(p))>>8
	big := uint64(split) << 56
	bit := 0
	if b.Value >= big {
		b.Range -= split
		b.Value -= big
		bit = 1
	} else {
		b.Range = split
	}
	s := Norm[uint8(b.Range)]
	b.Range <<= s & 7
	b.Value <<= s & 7
	b.Count -= int(s)
	if b.Count < 0 {
		b.Fill()
	}
	return bit
}

// Literal is read_literal(n).
func (b *BoolDecoder) Literal(n int) int {
	x := 0
	for ; n > 0; n-- {
		x = 2*x + b.Read(128)
	}
	return x
}

// Tree is the tree decoding process (9.3.3) for a tree whose probability of a
// node is probs[node].
func (b *BoolDecoder) Tree(tree []int8, probs []uint8) int {
	n := 0
	for {
		n = int(tree[n+b.Read(probs[n>>1])])
		if n <= 0 {
			return -n
		}
	}
}
