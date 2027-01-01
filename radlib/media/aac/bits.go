package aac

import (
	"encoding/binary"
	"errors"
)

// padding is how many bytes behind a packet bitReader may load.
const padding = 8

var errEnd = errors.New("the packet ends too early")

// bitReader reads a packet, most significant bit first. The slice has padding
// bytes of zeros behind the packet. Reading goes on past the end, with
// zeros; over tells.
type bitReader struct {
	b   []byte
	pos int // in bits
	end int // of the packet, in bits
}

// newBitReader returns a reader for p, copied into buf, which grows if it has
// to.
func newBitReader(p []byte, buf *[]byte) bitReader {
	*buf = append(append((*buf)[:0], p...), make([]byte, padding)...)
	return bitReader{b: *buf, end: 8 * len(p)}
}

// word returns the next bits at the top of a word, at least 57 of them.
func (r *bitReader) word() uint64 {
	if i := r.pos >> 3; i <= len(r.b)-8 {
		return binary.BigEndian.Uint64(r.b[i:]) << (r.pos & 7)
	}
	return 0
}

// read returns the next n bits, 0 to 32.
func (r *bitReader) read(n int) int {
	v := int(r.word() >> 1 >> (63 - n))
	r.pos += n
	return v
}

// bit returns the next bit.
func (r *bitReader) bit() bool { return r.read(1) != 0 }

func (r *bitReader) skip(n int) { r.pos += n }

func (r *bitReader) over() bool { return r.pos > r.end }

func (r *bitReader) left() int { return r.end - r.pos }

// codes is a codebook as codebooks.go has it.
type codes struct {
	symbols []int16
	lengths []uint8
}

// rootBits is how many bits of a code the first table looks at.
const rootBits = 9

// table finds the code at the start of a word. An entry holds the length of
// the code in its low 7 bits and the value from bit 8 on. With bit 7 set the
// code is longer than rootBits: the low bits are the size of the table to go
// on with and the upper ones its place.
type table []uint32

const further = 1 << 7

// newTable builds the table of a codebook whose symbols stand for value.
func newTable(c codes, value func(symbol int) uint32) table {
	t := make(table, 1<<rootBits)
	code := uint64(0) // from the top of a word
	for i := 0; i < len(c.lengths); {
		n := int(c.lengths[i])
		if n <= rootBits {
			at := code >> (64 - rootBits)
			for j := range uint64(1) << (rootBits - n) {
				t[at+j] = value(int(c.symbols[i]))<<8 | uint32(n)
			}
			code += 1 << (64 - n)
			i++
			continue
		}
		// All the codes with the same first bits.
		root, most, end := code>>(64-rootBits), 0, i
		for next := code; end < len(c.lengths) && next>>(64-rootBits) == root; end++ {
			most = max(most, int(c.lengths[end]))
			next += 1 << (64 - c.lengths[end])
			if next == 0 {
				end++
				break
			}
		}
		at := len(t)
		t[root] = uint32(at)<<8 | further | uint32(most-rootBits)
		t = append(t, make([]uint32, 1<<(most-rootBits))...)
		for ; i < end; i++ {
			n := int(c.lengths[i])
			for range 1 << (most - n) {
				t[at] = value(int(c.symbols[i]))<<8 | uint32(n)
				at++
			}
			code += 1 << (64 - n)
		}
	}
	return t
}

// find returns the entry of the code at the start of w.
func (t table) find(w uint64) uint32 {
	e := t[w>>(64-rootBits)]
	if e&further != 0 {
		e = t[uint64(e>>8)+w<<rootBits>>(64-e&(further-1))]
	}
	return e
}

// symbol reads a code whose value is the symbol plus 128.
func (r *bitReader) symbol(t table) int {
	e := t.find(r.word())
	r.pos += int(e & (further - 1))
	return int(e>>8) - 128
}

func symbolTable(c codes, zero int) table {
	return newTable(c, func(s int) uint32 { return uint32(s - zero + 128) })
}
