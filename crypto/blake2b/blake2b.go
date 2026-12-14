// Package blake2b implements the BLAKE2b hash (RFC 7693), with optional
// keying (as a MAC) and any digest size from 1 to 64 bytes.
//
// The digests match libsodium's crypto_generichash and Python's
// hashlib.blake2b. Signature formats such as minisign and Argon2 build on
// it. New256 and New512 have the golang.org/x/crypto/blake2b signatures:
//
//	h, err := blake2b.New256(nil) // nil key: the plain hash
//	if err != nil {
//		return err
//	}
//	h.Write(data)
//	digest := h.Sum(nil)
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package blake2b

import (
	"encoding/binary"
	"errors"
	"hash"
	"math/bits"
)

// Sizes, in bytes.
const (
	Size      = 64  // BLAKE2b-512 digest
	Size384   = 48  // BLAKE2b-384 digest
	Size256   = 32  // BLAKE2b-256 digest
	BlockSize = 128 // compression function block
	MaxKey    = 64  // longest key New accepts
)

var iv = [8]uint64{
	0x6a09e667f3bcc908, 0xbb67ae8584caa73b, 0x3c6ef372fe94f82b, 0xa54ff53a5f1d36f1,
	0x510e527fade682d1, 0x9b05688c2b3e6c1f, 0x1f83d9abfb41bd6b, 0x5be0cd19137e2179,
}

var sigma = [12][16]byte{
	{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
	{14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3},
	{11, 8, 12, 0, 5, 2, 15, 13, 10, 14, 3, 6, 7, 1, 9, 4},
	{7, 9, 3, 1, 13, 12, 11, 14, 2, 6, 5, 10, 4, 0, 15, 8},
	{9, 0, 5, 7, 2, 4, 10, 15, 14, 1, 11, 12, 6, 8, 3, 13},
	{2, 12, 6, 10, 0, 11, 8, 3, 4, 13, 7, 5, 15, 14, 1, 9},
	{12, 5, 1, 15, 14, 13, 4, 10, 0, 7, 6, 3, 9, 2, 8, 11},
	{13, 11, 7, 14, 12, 1, 3, 9, 5, 0, 15, 4, 8, 6, 2, 10},
	{6, 15, 14, 9, 11, 3, 0, 8, 12, 2, 13, 7, 1, 4, 10, 5},
	{10, 2, 8, 4, 7, 6, 1, 5, 15, 11, 9, 14, 3, 12, 13, 0},
	{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
	{14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3},
}

type digest struct {
	h      [8]uint64
	t      [2]uint64
	buf    [BlockSize]byte
	n      int
	size   int
	key    [MaxKey]byte
	keyLen int
}

var errSize = errors.New("blake2b: digest size must be 1 to 64 bytes")
var errKey = errors.New("blake2b: key longer than 64 bytes")

// New returns a BLAKE2b hash with a digest of size bytes (1 to 64), keyed
// with key if it is not empty (up to MaxKey bytes). It returns an error
// if size is outside 1 to 64 or key is longer than MaxKey.
func New(size int, key []byte) (hash.Hash, error) {
	if size < 1 || size > Size {
		return nil, errSize
	}
	if len(key) > MaxKey {
		return nil, errKey
	}
	d := &digest{size: size, keyLen: len(key)}
	copy(d.key[:], key)
	d.Reset()
	return d, nil
}

// New512 returns a BLAKE2b-512 hash, keyed with key if it is not empty
// (a MAC). A nil key gives the plain hash. It returns an error only if
// key is longer than MaxKey bytes. The signature matches
// golang.org/x/crypto/blake2b.
func New512(key []byte) (hash.Hash, error) {
	return New(Size, key)
}

// New256 returns a BLAKE2b-256 hash, keyed with key if it is not empty
// (a MAC). A nil key gives the plain hash. It returns an error only if
// key is longer than MaxKey bytes. The signature matches
// golang.org/x/crypto/blake2b.
func New256(key []byte) (hash.Hash, error) {
	return New(Size256, key)
}

// New384 returns a BLAKE2b-384 hash, keyed with key if it is not empty
// (a MAC). A nil key gives the plain hash. It returns an error only if
// key is longer than MaxKey bytes. The signature matches
// golang.org/x/crypto/blake2b.
func New384(key []byte) (hash.Hash, error) {
	return New(Size384, key)
}

// Sum384 returns the BLAKE2b-384 digest of data.
func Sum384(data []byte) [Size384]byte {
	var d digest
	d.size = Size384
	d.Reset()
	d.Write(data)
	var out [Size]byte
	d.finish(out[:])
	var r [Size384]byte
	copy(r[:], out[:])
	return r
}

// Sum512 returns the BLAKE2b-512 digest of data.
func Sum512(data []byte) [Size]byte {
	var d digest
	d.size = Size
	d.Reset()
	d.Write(data)
	var out [Size]byte
	d.finish(out[:])
	return out
}

// Sum256 returns the BLAKE2b-256 digest of data. It is not a truncation
// of Sum512: the digest size is part of the parameter block.
func Sum256(data []byte) [Size256]byte {
	var d digest
	d.size = Size256
	d.Reset()
	d.Write(data)
	var out [Size]byte
	d.finish(out[:])
	var r [Size256]byte
	copy(r[:], out[:])
	return r
}

func (d *digest) Size() int      { return d.size }
func (d *digest) BlockSize() int { return BlockSize }

func (d *digest) Reset() {
	d.h = iv
	d.h[0] ^= uint64(d.size) | uint64(d.keyLen)<<8 | 1<<16 | 1<<24
	d.t = [2]uint64{}
	d.n = 0
	if d.keyLen > 0 {
		clear(d.buf[:])
		copy(d.buf[:], d.key[:d.keyLen])
		d.n = BlockSize
	}
}

func (d *digest) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		if d.n == BlockSize {
			// Only compress a full buffer once more input arrives: the
			// last block must be compressed with the final flag.
			d.incr(BlockSize)
			compress(&d.h, &d.t, &d.buf, false)
			d.n = 0
		}
		c := copy(d.buf[d.n:], p)
		d.n += c
		p = p[c:]
	}
	return n, nil
}

func (d *digest) incr(n uint64) {
	d.t[0] += n
	if d.t[0] < n {
		d.t[1]++
	}
}

func (d *digest) Sum(b []byte) []byte {
	c := *d
	var out [Size]byte
	c.finish(out[:])
	return append(b, out[:d.size]...)
}

func (d *digest) finish(out []byte) {
	d.incr(uint64(d.n))
	clear(d.buf[d.n:])
	compress(&d.h, &d.t, &d.buf, true)
	for i, v := range d.h {
		binary.LittleEndian.PutUint64(out[i*8:], v)
	}
}

func compress(h *[8]uint64, t *[2]uint64, block *[BlockSize]byte, last bool) {
	var m [16]uint64
	for i := range m {
		m[i] = binary.LittleEndian.Uint64(block[i*8:])
	}
	v := [16]uint64{
		h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7],
		iv[0], iv[1], iv[2], iv[3], iv[4] ^ t[0], iv[5] ^ t[1], iv[6], iv[7],
	}
	if last {
		v[14] = ^v[14]
	}
	g := func(a, b, c, d int, x, y uint64) {
		v[a] += v[b] + x
		v[d] = bits.RotateLeft64(v[d]^v[a], -32)
		v[c] += v[d]
		v[b] = bits.RotateLeft64(v[b]^v[c], -24)
		v[a] += v[b] + y
		v[d] = bits.RotateLeft64(v[d]^v[a], -16)
		v[c] += v[d]
		v[b] = bits.RotateLeft64(v[b]^v[c], -63)
	}
	for r := 0; r < 12; r++ {
		s := &sigma[r]
		g(0, 4, 8, 12, m[s[0]], m[s[1]])
		g(1, 5, 9, 13, m[s[2]], m[s[3]])
		g(2, 6, 10, 14, m[s[4]], m[s[5]])
		g(3, 7, 11, 15, m[s[6]], m[s[7]])
		g(0, 5, 10, 15, m[s[8]], m[s[9]])
		g(1, 6, 11, 12, m[s[10]], m[s[11]])
		g(2, 7, 8, 13, m[s[12]], m[s[13]])
		g(3, 4, 9, 14, m[s[14]], m[s[15]])
	}
	for i := range h {
		h[i] ^= v[i] ^ v[i+8]
	}
}
