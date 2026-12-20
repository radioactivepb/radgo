// Package chacha20poly1305 implements the ChaCha20 stream cipher and the
// ChaCha20-Poly1305 AEAD (RFC 8439) using only the Go standard library.
//
// # Quick start
//
//	aead, err := chacha20poly1305.New(key) // key is KeySize bytes
//	if err != nil {
//		return err
//	}
//	sealed := aead.Seal(nil, nonce, plaintext, ad) // never reuse a nonce
//	plain, err := aead.Open(nil, nonce, sealed, ad)
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package chacha20poly1305

import (
	"crypto/cipher"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"math/bits"
)

// Sizes in bytes: the key, the nonce, and the tag Seal appends.
const (
	KeySize   = 32
	NonceSize = 12
	Overhead  = 16
)

func quarter(a, b, c, d uint32) (uint32, uint32, uint32, uint32) {
	a += b
	d = bits.RotateLeft32(d^a, 16)
	c += d
	b = bits.RotateLeft32(b^c, 12)
	a += b
	d = bits.RotateLeft32(d^a, 8)
	c += d
	b = bits.RotateLeft32(b^c, 7)
	return a, b, c, d
}

// block computes one 64-byte ChaCha20 block.
func block(out *[64]byte, key *[8]uint32, counter uint32, nonce *[3]uint32) {
	s := [16]uint32{0x61707865, 0x3320646e, 0x79622d32, 0x6b206574,
		key[0], key[1], key[2], key[3], key[4], key[5], key[6], key[7],
		counter, nonce[0], nonce[1], nonce[2]}
	x := s
	for i := 0; i < 10; i++ {
		x[0], x[4], x[8], x[12] = quarter(x[0], x[4], x[8], x[12])
		x[1], x[5], x[9], x[13] = quarter(x[1], x[5], x[9], x[13])
		x[2], x[6], x[10], x[14] = quarter(x[2], x[6], x[10], x[14])
		x[3], x[7], x[11], x[15] = quarter(x[3], x[7], x[11], x[15])
		x[0], x[5], x[10], x[15] = quarter(x[0], x[5], x[10], x[15])
		x[1], x[6], x[11], x[12] = quarter(x[1], x[6], x[11], x[12])
		x[2], x[7], x[8], x[13] = quarter(x[2], x[7], x[8], x[13])
		x[3], x[4], x[9], x[14] = quarter(x[3], x[4], x[9], x[14])
	}
	for i := range x {
		binary.LittleEndian.PutUint32(out[4*i:], x[i]+s[i])
	}
}

func loadKey(key []byte) *[8]uint32 {
	var k [8]uint32
	for i := range k {
		k[i] = binary.LittleEndian.Uint32(key[4*i:])
	}
	return &k
}

func loadNonce(nonce []byte) *[3]uint32 {
	return &[3]uint32{binary.LittleEndian.Uint32(nonce), binary.LittleEndian.Uint32(nonce[4:]), binary.LittleEndian.Uint32(nonce[8:])}
}

// XORKeyStream XORs src with the ChaCha20 keystream for key, nonce and the
// initial block counter, writing to dst (which may alias src).
//
// It panics if the key or the nonce has the wrong length, and if src
// needs keystream past block 2^32-1: the block counter has 32 bits (RFC
// 8439), and going on from block 0 would use the same keystream twice.
// So counter plus the number of 64-byte blocks of src may be at most
// 2^32, as in golang.org/x/crypto/chacha20. Nothing is written then.
func XORKeyStream(dst, src, key, nonce []byte, counter uint32) {
	if len(key) != KeySize || len(nonce) != NonceSize {
		panic("chacha20: bad key or nonce length")
	}
	if blocks := (uint64(len(src)) + 63) / 64; uint64(counter)+blocks > 1<<32 {
		panic("chacha20: counter overflow")
	}
	k := loadKey(key)
	n := loadNonce(nonce)
	var buf [64]byte
	for len(src) > 0 {
		block(&buf, k, counter, n)
		counter++
		m := min(len(src), 64)
		for i := 0; i < m; i++ {
			dst[i] = src[i] ^ buf[i]
		}
		src, dst = src[m:], dst[m:]
	}
}

// ---- Poly1305 (26-bit limbs) ----

type poly1305 struct {
	r, h [5]uint32
	s    [4]uint32
}

func newPoly(key *[32]byte) *poly1305 {
	p := &poly1305{}
	p.r[0] = binary.LittleEndian.Uint32(key[0:]) & 0x3ffffff
	p.r[1] = (binary.LittleEndian.Uint32(key[3:]) >> 2) & 0x3ffff03
	p.r[2] = (binary.LittleEndian.Uint32(key[6:]) >> 4) & 0x3ffc0ff
	p.r[3] = (binary.LittleEndian.Uint32(key[9:]) >> 6) & 0x3f03fff
	p.r[4] = (binary.LittleEndian.Uint32(key[12:]) >> 8) & 0x00fffff
	for i := 0; i < 4; i++ {
		p.s[i] = binary.LittleEndian.Uint32(key[16+4*i:])
	}
	return p
}

// blocks absorbs 16-byte blocks; a final partial block must be padded by the
// caller with hibit 0 semantics handled through final.
func (p *poly1305) block(m []byte, hibit uint32) {
	r0, r1, r2, r3, r4 := uint64(p.r[0]), uint64(p.r[1]), uint64(p.r[2]), uint64(p.r[3]), uint64(p.r[4])
	s1, s2, s3, s4 := r1*5, r2*5, r3*5, r4*5
	h0, h1, h2, h3, h4 := p.h[0], p.h[1], p.h[2], p.h[3], p.h[4]
	h0 += binary.LittleEndian.Uint32(m[0:]) & 0x3ffffff
	h1 += (binary.LittleEndian.Uint32(m[3:]) >> 2) & 0x3ffffff
	h2 += (binary.LittleEndian.Uint32(m[6:]) >> 4) & 0x3ffffff
	h3 += (binary.LittleEndian.Uint32(m[9:]) >> 6) & 0x3ffffff
	h4 += (binary.LittleEndian.Uint32(m[12:]) >> 8) | hibit
	d0 := uint64(h0)*r0 + uint64(h1)*s4 + uint64(h2)*s3 + uint64(h3)*s2 + uint64(h4)*s1
	d1 := uint64(h0)*r1 + uint64(h1)*r0 + uint64(h2)*s4 + uint64(h3)*s3 + uint64(h4)*s2
	d2 := uint64(h0)*r2 + uint64(h1)*r1 + uint64(h2)*r0 + uint64(h3)*s4 + uint64(h4)*s3
	d3 := uint64(h0)*r3 + uint64(h1)*r2 + uint64(h2)*r1 + uint64(h3)*r0 + uint64(h4)*s4
	d4 := uint64(h0)*r4 + uint64(h1)*r3 + uint64(h2)*r2 + uint64(h3)*r1 + uint64(h4)*r0
	c := uint32(d0 >> 26)
	h0 = uint32(d0) & 0x3ffffff
	d1 += uint64(c)
	c = uint32(d1 >> 26)
	h1 = uint32(d1) & 0x3ffffff
	d2 += uint64(c)
	c = uint32(d2 >> 26)
	h2 = uint32(d2) & 0x3ffffff
	d3 += uint64(c)
	c = uint32(d3 >> 26)
	h3 = uint32(d3) & 0x3ffffff
	d4 += uint64(c)
	c = uint32(d4 >> 26)
	h4 = uint32(d4) & 0x3ffffff
	h0 += c * 5
	c = h0 >> 26
	h0 &= 0x3ffffff
	h1 += c
	p.h = [5]uint32{h0, h1, h2, h3, h4}
}

func (p *poly1305) write(m []byte) {
	for len(m) >= 16 {
		p.block(m[:16], 1<<24)
		m = m[16:]
	}
	if len(m) > 0 {
		var b [16]byte
		copy(b[:], m)
		b[len(m)] = 1
		p.block(b[:], 0)
	}
}

// writePadded absorbs m zero-padded to a multiple of 16 bytes (AEAD layout).
func (p *poly1305) writePadded(m []byte) {
	for len(m) >= 16 {
		p.block(m[:16], 1<<24)
		m = m[16:]
	}
	if len(m) > 0 {
		var b [16]byte
		copy(b[:], m)
		p.block(b[:], 1<<24)
	}
}

func (p *poly1305) sum(out *[16]byte) {
	h0, h1, h2, h3, h4 := p.h[0], p.h[1], p.h[2], p.h[3], p.h[4]
	c := h1 >> 26
	h1 &= 0x3ffffff
	h2 += c
	c = h2 >> 26
	h2 &= 0x3ffffff
	h3 += c
	c = h3 >> 26
	h3 &= 0x3ffffff
	h4 += c
	c = h4 >> 26
	h4 &= 0x3ffffff
	h0 += c * 5
	c = h0 >> 26
	h0 &= 0x3ffffff
	h1 += c
	// compute h - p
	g0 := h0 + 5
	c = g0 >> 26
	g0 &= 0x3ffffff
	g1 := h1 + c
	c = g1 >> 26
	g1 &= 0x3ffffff
	g2 := h2 + c
	c = g2 >> 26
	g2 &= 0x3ffffff
	g3 := h3 + c
	c = g3 >> 26
	g3 &= 0x3ffffff
	g4 := h4 + c - (1 << 26)
	mask := (g4 >> 31) - 1 // all ones if h >= p
	g0 &= mask
	g1 &= mask
	g2 &= mask
	g3 &= mask
	g4 &= mask
	mask = ^mask
	h0 = h0&mask | g0
	h1 = h1&mask | g1
	h2 = h2&mask | g2
	h3 = h3&mask | g3
	h4 = h4&mask | g4
	h0 = h0 | h1<<26
	h1 = h1>>6 | h2<<20
	h2 = h2>>12 | h3<<14
	h3 = h3>>18 | h4<<8
	f := uint64(h0) + uint64(p.s[0])
	h0 = uint32(f)
	f = uint64(h1) + uint64(p.s[1]) + f>>32
	h1 = uint32(f)
	f = uint64(h2) + uint64(p.s[2]) + f>>32
	h2 = uint32(f)
	f = uint64(h3) + uint64(p.s[3]) + f>>32
	h3 = uint32(f)
	binary.LittleEndian.PutUint32(out[0:], h0)
	binary.LittleEndian.PutUint32(out[4:], h1)
	binary.LittleEndian.PutUint32(out[8:], h2)
	binary.LittleEndian.PutUint32(out[12:], h3)
}

// Poly1305 computes the one-time authenticator of m under key.
func Poly1305(out *[16]byte, m []byte, key *[32]byte) {
	p := newPoly(key)
	p.write(m)
	p.sum(out)
}

type aead struct{ key [32]byte }

// maxPlaintext is the longest message of one nonce, in bytes: 2^32-1
// blocks, because block 0 makes the Poly1305 key (RFC 8439 section 2.8).
const maxPlaintext = 1<<38 - 64

func plaintextTooLarge(n uint64) bool  { return n > maxPlaintext }
func ciphertextTooLarge(n uint64) bool { return n > maxPlaintext+Overhead }

// New returns a ChaCha20-Poly1305 AEAD for a 32-byte key.
//
// Seal panics if the plaintext is longer than 256 GiB - 64 bytes
// (2^38-64), the most one nonce can encrypt, and Open panics if the
// ciphertext is longer than that plus the tag, as
// golang.org/x/crypto/chacha20poly1305 does. Both panic if the nonce is
// not NonceSize bytes.
func New(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, errors.New("chacha20poly1305: bad key length")
	}
	a := &aead{}
	copy(a.key[:], key)
	return a, nil
}

func (a *aead) NonceSize() int { return NonceSize }
func (a *aead) Overhead() int  { return Overhead }

func (a *aead) tag(out *[16]byte, nonce, ad, ct []byte) {
	var pk [64]byte
	block(&pk, loadKey(a.key[:]), 0, loadNonce(nonce))
	var key [32]byte
	copy(key[:], pk[:32])
	p := newPoly(&key)
	p.writePadded(ad)
	p.writePadded(ct)
	var lens [16]byte
	binary.LittleEndian.PutUint64(lens[:], uint64(len(ad)))
	binary.LittleEndian.PutUint64(lens[8:], uint64(len(ct)))
	p.block(lens[:], 1<<24)
	p.sum(out)
}

func sliceForAppend(in []byte, n int) (head, tail []byte) {
	if total := len(in) + n; cap(in) >= total {
		head = in[:total]
	} else {
		head = make([]byte, total)
		copy(head, in)
	}
	tail = head[len(in):]
	return
}

func (a *aead) Seal(dst, nonce, plaintext, ad []byte) []byte {
	if len(nonce) != NonceSize {
		panic("chacha20poly1305: bad nonce length")
	}
	if plaintextTooLarge(uint64(len(plaintext))) {
		panic("chacha20poly1305: plaintext too large")
	}
	ret, out := sliceForAppend(dst, len(plaintext)+Overhead)
	XORKeyStream(out[:len(plaintext)], plaintext, a.key[:], nonce, 1)
	var t [16]byte
	a.tag(&t, nonce, ad, out[:len(plaintext)])
	copy(out[len(plaintext):], t[:])
	return ret
}

var errOpen = errors.New("chacha20poly1305: message authentication failed")

func (a *aead) Open(dst, nonce, ciphertext, ad []byte) ([]byte, error) {
	if len(nonce) != NonceSize {
		panic("chacha20poly1305: bad nonce length")
	}
	if len(ciphertext) < Overhead {
		return nil, errOpen
	}
	if ciphertextTooLarge(uint64(len(ciphertext))) {
		panic("chacha20poly1305: ciphertext too large")
	}
	ct := ciphertext[:len(ciphertext)-Overhead]
	var t [16]byte
	a.tag(&t, nonce, ad, ct)
	if subtle.ConstantTimeCompare(t[:], ciphertext[len(ct):]) != 1 {
		return nil, errOpen
	}
	ret, out := sliceForAppend(dst, len(ct))
	XORKeyStream(out, ct, a.key[:], nonce, 1)
	return ret, nil
}
