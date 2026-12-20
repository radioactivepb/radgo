package zstd

import (
	"encoding/binary"
	"math/bits"
)

// bitReader reads a backward bit stream (Huffman and sequence streams)
// the way libzstd's BIT_DStream does: value holds 64 bits of input, of
// which the top consumed bits have been read.
type bitReader struct {
	in       []byte
	off      int // in[:off] has not been loaded into value yet
	value    uint64
	consumed uint
}

func (b *bitReader) init(in []byte) error {
	if len(in) == 0 || in[len(in)-1] == 0 {
		return ErrCorrupt
	}
	b.in = in
	last := in[len(in)-1]
	if len(in) >= 8 {
		b.off = len(in) - 8
		b.value = binary.LittleEndian.Uint64(in[b.off:])
		b.consumed = 9 - uint(bits.Len8(last))
		return nil
	}
	b.off = 0
	var v uint64
	for i, c := range in {
		v |= uint64(c) << (8 * i)
	}
	b.value = v
	b.consumed = 9 - uint(bits.Len8(last)) + uint(8-len(in))*8
	return nil
}

// get reads n bits, 0 to 56.
func (b *bitReader) get(n uint8) uint64 {
	v := (b.value << b.consumed) >> 1 >> (63 - n)
	b.consumed += uint(n)
	return v
}

// reload refills value so that at least 57 bits are available, unless the
// stream is nearly exhausted.
func (b *bitReader) reload() {
	if b.consumed > 64 {
		return // overread; finished reports it
	}
	if b.off >= 8 {
		b.off -= int(b.consumed >> 3)
		b.consumed &= 7
		b.value = binary.LittleEndian.Uint64(b.in[b.off:])
		return
	}
	if b.off == 0 {
		return
	}
	nb := min(int(b.consumed>>3), b.off)
	b.off -= nb
	b.consumed -= uint(nb) * 8
	b.value = binary.LittleEndian.Uint64(b.in[b.off:])
}

// finished reports whether exactly every bit was read.
func (b *bitReader) finished() bool { return b.off == 0 && b.consumed == 64 }

// huffDecode decodes one Huffman stream filling dst.
func huffDecode(dst, src []byte, t *huffTable) error {
	var br bitReader
	if err := br.init(src); err != nil {
		return err
	}
	shift := 64 - t.log
	tab := t.entries
	i := 0
	// Fast path: a full reload leaves at least 57 bits, enough for four
	// symbols of at most 11 bits.
	for ; i+4 <= len(dst) && br.off >= 8; i += 4 {
		br.off -= int(br.consumed >> 3)
		br.consumed &= 7
		br.value = binary.LittleEndian.Uint64(br.in[br.off:])
		v, c := br.value, br.consumed
		e := tab[(v<<c)>>shift]
		c += uint(e.nbBits)
		dst[i] = e.sym
		e = tab[(v<<c)>>shift]
		c += uint(e.nbBits)
		dst[i+1] = e.sym
		e = tab[(v<<c)>>shift]
		c += uint(e.nbBits)
		dst[i+2] = e.sym
		e = tab[(v<<c)>>shift]
		c += uint(e.nbBits)
		dst[i+3] = e.sym
		br.consumed = c
	}
	for ; i < len(dst); i++ {
		br.reload()
		if br.consumed > 64 {
			return ErrCorrupt
		}
		e := tab[(br.value<<br.consumed)>>shift]
		br.consumed += uint(e.nbBits)
		dst[i] = e.sym
	}
	if !br.finished() {
		return ErrCorrupt
	}
	return nil
}
