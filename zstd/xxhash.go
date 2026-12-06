package zstd

import (
	"encoding/binary"
	"math/bits"
)

const (
	prime1 uint64 = 11400714785074694791
	prime2 uint64 = 14029467366897019727
	prime3 uint64 = 1609587929392839161
	prime4 uint64 = 9650029242287828579
	prime5 uint64 = 2870177450012600261
)

// xxh64 is a streaming XXH64 digest with seed 0.
type xxh64 struct {
	v1, v2, v3, v4 uint64
	total          uint64
	mem            [32]byte
	n              int
}

func newXXH64() *xxh64 {
	p1, p2 := prime1, prime2 // variables: the sums wrap around
	return &xxh64{v1: p1 + p2, v2: p2, v3: 0, v4: -p1}
}

func xxRound(acc, in uint64) uint64 {
	acc += in * prime2
	acc = bits.RotateLeft64(acc, 31)
	return acc * prime1
}

func xxMerge(acc, v uint64) uint64 {
	acc ^= xxRound(0, v)
	return acc*prime1 + prime4
}

func (h *xxh64) Write(p []byte) {
	h.total += uint64(len(p))
	if h.n > 0 {
		c := copy(h.mem[h.n:], p)
		h.n += c
		p = p[c:]
		if h.n < 32 {
			return
		}
		h.block(h.mem[:])
		h.n = 0
	}
	for len(p) >= 32 {
		h.block(p[:32])
		p = p[32:]
	}
	h.n = copy(h.mem[:], p)
}

func (h *xxh64) block(b []byte) {
	h.v1 = xxRound(h.v1, binary.LittleEndian.Uint64(b))
	h.v2 = xxRound(h.v2, binary.LittleEndian.Uint64(b[8:]))
	h.v3 = xxRound(h.v3, binary.LittleEndian.Uint64(b[16:]))
	h.v4 = xxRound(h.v4, binary.LittleEndian.Uint64(b[24:]))
}

func (h *xxh64) Sum64() uint64 {
	var acc uint64
	if h.total >= 32 {
		acc = bits.RotateLeft64(h.v1, 1) + bits.RotateLeft64(h.v2, 7) + bits.RotateLeft64(h.v3, 12) + bits.RotateLeft64(h.v4, 18)
		acc = xxMerge(acc, h.v1)
		acc = xxMerge(acc, h.v2)
		acc = xxMerge(acc, h.v3)
		acc = xxMerge(acc, h.v4)
	} else {
		acc = prime5
	}
	acc += h.total
	p := h.mem[:h.n]
	for len(p) >= 8 {
		acc ^= xxRound(0, binary.LittleEndian.Uint64(p))
		acc = bits.RotateLeft64(acc, 27)*prime1 + prime4
		p = p[8:]
	}
	if len(p) >= 4 {
		acc ^= uint64(binary.LittleEndian.Uint32(p)) * prime1
		acc = bits.RotateLeft64(acc, 23)*prime2 + prime3
		p = p[4:]
	}
	for _, c := range p {
		acc ^= uint64(c) * prime5
		acc = bits.RotateLeft64(acc, 11) * prime1
	}
	acc ^= acc >> 33
	acc *= prime2
	acc ^= acc >> 29
	acc *= prime3
	acc ^= acc >> 32
	return acc
}
