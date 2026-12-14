// Package md4 implements MD4 (RFC 1320). MD4 is broken; it exists here only
// for protocols that still require it, such as NTLM.
//
// # Quick start
//
//	sum := md4.Sum(data)           // one call
//	h := md4.New()                 // or stream data in pieces
//	h.Write(chunk)
//	digest := h.Sum(nil)
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package md4

import (
	"encoding/binary"
	"hash"
	"math/bits"
)

// Size is the digest size in bytes.
const Size = 16

// BlockSize is the block size in bytes.
const BlockSize = 64

type digest struct {
	s   [4]uint32
	x   [BlockSize]byte
	nx  int
	len uint64
}

// New returns an MD4 hash.
func New() hash.Hash {
	d := &digest{}
	d.Reset()
	return d
}

// Sum returns the MD4 digest of data.
func Sum(data []byte) [Size]byte {
	d := New()
	d.Write(data)
	var out [Size]byte
	d.Sum(out[:0])
	return out
}

func (d *digest) Reset() {
	d.s = [4]uint32{0x67452301, 0xefcdab89, 0x98badcfe, 0x10325476}
	d.nx, d.len = 0, 0
}

func (d *digest) Size() int      { return Size }
func (d *digest) BlockSize() int { return BlockSize }

func (d *digest) Write(p []byte) (int, error) {
	n := len(p)
	d.len += uint64(n)
	if d.nx > 0 {
		c := copy(d.x[d.nx:], p)
		d.nx += c
		p = p[c:]
		if d.nx < BlockSize {
			return n, nil // still buffering; p is used up
		}
		d.block(d.x[:])
		d.nx = 0
	}
	for len(p) >= BlockSize {
		d.block(p[:BlockSize])
		p = p[BlockSize:]
	}
	d.nx = copy(d.x[:], p)
	return n, nil
}

func (d *digest) Sum(in []byte) []byte {
	c := *d
	l := c.len
	var pad [72]byte
	pad[0] = 0x80
	padLen := 56 - int(l%64)
	if padLen <= 0 {
		padLen += 64
	}
	binary.LittleEndian.PutUint64(pad[padLen:], l<<3)
	c.Write(pad[:padLen+8])
	for _, v := range c.s {
		in = binary.LittleEndian.AppendUint32(in, v)
	}
	return in
}

var (
	r1 = [16]int{3, 7, 11, 19, 3, 7, 11, 19, 3, 7, 11, 19, 3, 7, 11, 19}
	r2 = [16]int{3, 5, 9, 13, 3, 5, 9, 13, 3, 5, 9, 13, 3, 5, 9, 13}
	r3 = [16]int{3, 9, 11, 15, 3, 9, 11, 15, 3, 9, 11, 15, 3, 9, 11, 15}
	x2 = [16]int{0, 4, 8, 12, 1, 5, 9, 13, 2, 6, 10, 14, 3, 7, 11, 15}
	x3 = [16]int{0, 8, 4, 12, 2, 10, 6, 14, 1, 9, 5, 13, 3, 11, 7, 15}
)

func (d *digest) block(p []byte) {
	var x [16]uint32
	for i := range x {
		x[i] = binary.LittleEndian.Uint32(p[4*i:])
	}
	a, b, c, dd := d.s[0], d.s[1], d.s[2], d.s[3]
	for i := 0; i < 16; i++ {
		f := (b & c) | (^b & dd)
		a = bits.RotateLeft32(a+f+x[i], r1[i])
		a, b, c, dd = dd, a, b, c
	}
	for i := 0; i < 16; i++ {
		g := (b & c) | (b & dd) | (c & dd)
		a = bits.RotateLeft32(a+g+x[x2[i]]+0x5a827999, r2[i])
		a, b, c, dd = dd, a, b, c
	}
	for i := 0; i < 16; i++ {
		h := b ^ c ^ dd
		a = bits.RotateLeft32(a+h+x[x3[i]]+0x6ed9eba1, r3[i])
		a, b, c, dd = dd, a, b, c
	}
	d.s[0] += a
	d.s[1] += b
	d.s[2] += c
	d.s[3] += dd
}
