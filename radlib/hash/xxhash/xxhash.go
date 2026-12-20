// Package xxhash implements the XXH32, XXH64, XXH3 (64-bit) and XXH128
// non-cryptographic hash functions (https://github.com/Cyan4973/xxHash).
// XXH32 and XXH64 are the checksums of LZ4 and Zstandard frames; XXH3 and
// XXH128 are the faster modern variants. Digests implement hash.Hash32,
// hash.Hash64 or hash.Hash, and produce big-endian Sum output like the
// standard library's hashes.
//
// # Quick start
//
//	sum := xxhash.Sum64(data, 0)
//	h := xxhash.New64(0) // hash.Hash64, for data in pieces
//	h.Write(chunk)
//	h.Sum64() == sum     // true once all the bytes are written
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package xxhash

import (
	"encoding/binary"
	"hash"
	"math/bits"
)

const (
	p32_1 uint32 = 2654435761
	p32_2 uint32 = 2246822519
	p32_3 uint32 = 3266489917
	p32_4 uint32 = 668265263
	p32_5 uint32 = 374761393

	p64_1 uint64 = 11400714785074694791
	p64_2 uint64 = 14029467366897019727
	p64_3 uint64 = 1609587929392839161
	p64_4 uint64 = 9650029242287828579
	p64_5 uint64 = 2870177450012600261
)

// Sum32 returns the XXH32 hash of b with the given seed.
func Sum32(b []byte, seed uint32) uint32 {
	n := len(b)
	var h uint32
	if n >= 16 {
		v1 := seed + p32_1 + p32_2
		v2 := seed + p32_2
		v3 := seed
		v4 := seed - p32_1
		for len(b) >= 16 {
			v1 = round32(v1, binary.LittleEndian.Uint32(b))
			v2 = round32(v2, binary.LittleEndian.Uint32(b[4:]))
			v3 = round32(v3, binary.LittleEndian.Uint32(b[8:]))
			v4 = round32(v4, binary.LittleEndian.Uint32(b[12:]))
			b = b[16:]
		}
		h = bits.RotateLeft32(v1, 1) + bits.RotateLeft32(v2, 7) + bits.RotateLeft32(v3, 12) + bits.RotateLeft32(v4, 18)
	} else {
		h = seed + p32_5
	}
	h += uint32(n)
	return finish32(h, b)
}

func round32(acc, in uint32) uint32 {
	acc += in * p32_2
	acc = bits.RotateLeft32(acc, 13)
	return acc * p32_1
}

func finish32(h uint32, b []byte) uint32 {
	for len(b) >= 4 {
		h += binary.LittleEndian.Uint32(b) * p32_3
		h = bits.RotateLeft32(h, 17) * p32_4
		b = b[4:]
	}
	for _, c := range b {
		h += uint32(c) * p32_5
		h = bits.RotateLeft32(h, 11) * p32_1
	}
	h ^= h >> 15
	h *= p32_2
	h ^= h >> 13
	h *= p32_3
	h ^= h >> 16
	return h
}

// Sum64 returns the XXH64 hash of b with the given seed.
func Sum64(b []byte, seed uint64) uint64 {
	n := len(b)
	var h uint64
	if n >= 32 {
		v1 := seed + p64_1 + p64_2
		v2 := seed + p64_2
		v3 := seed
		v4 := seed - p64_1
		for len(b) >= 32 {
			v1 = round64(v1, binary.LittleEndian.Uint64(b))
			v2 = round64(v2, binary.LittleEndian.Uint64(b[8:]))
			v3 = round64(v3, binary.LittleEndian.Uint64(b[16:]))
			v4 = round64(v4, binary.LittleEndian.Uint64(b[24:]))
			b = b[32:]
		}
		h = merge64(v1, v2, v3, v4)
	} else {
		h = seed + p64_5
	}
	h += uint64(n)
	return finish64(h, b)
}

func round64(acc, in uint64) uint64 {
	acc += in * p64_2
	acc = bits.RotateLeft64(acc, 31)
	return acc * p64_1
}

func mergeRound(acc, v uint64) uint64 {
	acc ^= round64(0, v)
	return acc*p64_1 + p64_4
}

func merge64(v1, v2, v3, v4 uint64) uint64 {
	h := bits.RotateLeft64(v1, 1) + bits.RotateLeft64(v2, 7) + bits.RotateLeft64(v3, 12) + bits.RotateLeft64(v4, 18)
	h = mergeRound(h, v1)
	h = mergeRound(h, v2)
	h = mergeRound(h, v3)
	return mergeRound(h, v4)
}

func finish64(h uint64, b []byte) uint64 {
	for len(b) >= 8 {
		h ^= round64(0, binary.LittleEndian.Uint64(b))
		h = bits.RotateLeft64(h, 27)*p64_1 + p64_4
		b = b[8:]
	}
	if len(b) >= 4 {
		h ^= uint64(binary.LittleEndian.Uint32(b)) * p64_1
		h = bits.RotateLeft64(h, 23)*p64_2 + p64_3
		b = b[4:]
	}
	for _, c := range b {
		h ^= uint64(c) * p64_5
		h = bits.RotateLeft64(h, 11) * p64_1
	}
	h ^= h >> 33
	h *= p64_2
	h ^= h >> 29
	h *= p64_3
	h ^= h >> 32
	return h
}

// Digest32 is a streaming XXH32 digest.
type Digest32 struct {
	seed           uint32
	v1, v2, v3, v4 uint32
	total          uint64
	mem            [16]byte
	n              int
}

var _ hash.Hash32 = (*Digest32)(nil)

// New32 returns a streaming XXH32 digest with the given seed.
func New32(seed uint32) *Digest32 {
	d := &Digest32{seed: seed}
	d.Reset()
	return d
}

// Reset implements hash.Hash.
func (d *Digest32) Reset() {
	s := d.seed
	d.v1, d.v2, d.v3, d.v4 = s+p32_1+p32_2, s+p32_2, s, s-p32_1
	d.total, d.n = 0, 0
}

// Size implements hash.Hash.
func (d *Digest32) Size() int { return 4 }

// BlockSize implements hash.Hash.
func (d *Digest32) BlockSize() int { return 16 }

// Write implements io.Writer. It never fails.
func (d *Digest32) Write(p []byte) (int, error) {
	n := len(p)
	d.total += uint64(n)
	if d.n > 0 {
		c := copy(d.mem[d.n:], p)
		d.n += c
		p = p[c:]
		if d.n < 16 {
			return n, nil
		}
		d.block(d.mem[:])
		d.n = 0
	}
	for len(p) >= 16 {
		d.block(p)
		p = p[16:]
	}
	d.n = copy(d.mem[:], p)
	return n, nil
}

func (d *Digest32) block(b []byte) {
	d.v1 = round32(d.v1, binary.LittleEndian.Uint32(b))
	d.v2 = round32(d.v2, binary.LittleEndian.Uint32(b[4:]))
	d.v3 = round32(d.v3, binary.LittleEndian.Uint32(b[8:]))
	d.v4 = round32(d.v4, binary.LittleEndian.Uint32(b[12:]))
}

// Sum32 returns the hash of the data written so far.
func (d *Digest32) Sum32() uint32 {
	var h uint32
	if d.total >= 16 {
		h = bits.RotateLeft32(d.v1, 1) + bits.RotateLeft32(d.v2, 7) + bits.RotateLeft32(d.v3, 12) + bits.RotateLeft32(d.v4, 18)
	} else {
		h = d.seed + p32_5
	}
	h += uint32(d.total)
	return finish32(h, d.mem[:d.n])
}

// Sum appends the big-endian hash to b.
func (d *Digest32) Sum(b []byte) []byte {
	return binary.BigEndian.AppendUint32(b, d.Sum32())
}

// Digest64 is a streaming XXH64 digest.
type Digest64 struct {
	seed           uint64
	v1, v2, v3, v4 uint64
	total          uint64
	mem            [32]byte
	n              int
}

var _ hash.Hash64 = (*Digest64)(nil)

// New64 returns a streaming XXH64 digest with the given seed.
func New64(seed uint64) *Digest64 {
	d := &Digest64{seed: seed}
	d.Reset()
	return d
}

// Reset implements hash.Hash.
func (d *Digest64) Reset() {
	s := d.seed
	d.v1, d.v2, d.v3, d.v4 = s+p64_1+p64_2, s+p64_2, s, s-p64_1
	d.total, d.n = 0, 0
}

// Size implements hash.Hash.
func (d *Digest64) Size() int { return 8 }

// BlockSize implements hash.Hash.
func (d *Digest64) BlockSize() int { return 32 }

// Write implements io.Writer. It never fails.
func (d *Digest64) Write(p []byte) (int, error) {
	n := len(p)
	d.total += uint64(n)
	if d.n > 0 {
		c := copy(d.mem[d.n:], p)
		d.n += c
		p = p[c:]
		if d.n < 32 {
			return n, nil
		}
		d.block(d.mem[:])
		d.n = 0
	}
	for len(p) >= 32 {
		d.block(p)
		p = p[32:]
	}
	d.n = copy(d.mem[:], p)
	return n, nil
}

func (d *Digest64) block(b []byte) {
	d.v1 = round64(d.v1, binary.LittleEndian.Uint64(b))
	d.v2 = round64(d.v2, binary.LittleEndian.Uint64(b[8:]))
	d.v3 = round64(d.v3, binary.LittleEndian.Uint64(b[16:]))
	d.v4 = round64(d.v4, binary.LittleEndian.Uint64(b[24:]))
}

// Sum64 returns the hash of the data written so far.
func (d *Digest64) Sum64() uint64 {
	var h uint64
	if d.total >= 32 {
		h = merge64(d.v1, d.v2, d.v3, d.v4)
	} else {
		h = d.seed + p64_5
	}
	h += d.total
	return finish64(h, d.mem[:d.n])
}

// Sum appends the big-endian hash to b.
func (d *Digest64) Sum(b []byte) []byte {
	return binary.BigEndian.AppendUint64(b, d.Sum64())
}
