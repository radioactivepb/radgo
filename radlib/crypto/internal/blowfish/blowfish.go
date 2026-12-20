// Package blowfish implements the parts of the Blowfish block cipher
// (Schneier, 1993) that bcrypt needs: the plain key schedule, the
// salted "expensive" key schedule from Provos and Mazieres' bcrypt paper
// (USENIX 1999) and single-block encryption.
//
// It is internal because Blowfish has a 64-bit block and should not be
// used for new encryption; crypto/bcrypt is its only user.
//
//go:generate go run gen.go
package blowfish

import "encoding/binary"

// BlockSize is the Blowfish block size in bytes.
const BlockSize = 8

// Cipher is a Blowfish key schedule. Its zero value is not usable: start
// with NewCipher or InitState. A Cipher is not safe for concurrent
// changes; Encrypt only reads it.
type Cipher struct {
	p [18]uint32
	s [4][256]uint32
}

// InitState returns a Cipher holding the initial pi-derived state,
// before any key is mixed in (EksBlowfish's InitState).
func InitState() *Cipher {
	return &Cipher{p: initP, s: initS}
}

// NewCipher returns Blowfish keyed with key, which must be 1 to 56
// bytes in standard Blowfish. Longer keys up to 72 bytes are accepted
// here, as bcrypt and most implementations do; bytes past 72 are not
// used. NewCipher panics on an empty key (a programmer error here).
func NewCipher(key []byte) *Cipher {
	if len(key) == 0 {
		panic("blowfish: empty key")
	}
	c := InitState()
	c.ExpandKey(key)
	return c
}

// streamWord returns the next 32-bit big-endian word of b taken
// cyclically from position *j.
func streamWord(b []byte, j *int) uint32 {
	var w uint32
	for i := 0; i < 4; i++ {
		if *j >= len(b) {
			*j = 0
		}
		w = w<<8 | uint32(b[*j])
		*j++
	}
	return w
}

// ExpandKey mixes key (cyclically, 1 or more bytes) into c: the standard
// Blowfish key schedule run on c's current state.
func (c *Cipher) ExpandKey(key []byte) {
	j := 0
	for i := range c.p {
		c.p[i] ^= streamWord(key, &j)
	}
	var l, r uint32
	for i := 0; i < len(c.p); i += 2 {
		l, r = c.encrypt(l, r)
		c.p[i], c.p[i+1] = l, r
	}
	for s := range c.s {
		for i := 0; i < 256; i += 2 {
			l, r = c.encrypt(l, r)
			c.s[s][i], c.s[s][i+1] = l, r
		}
	}
}

// ExpandSaltedKey is bcrypt's ExpandKey(state, salt, key): like
// ExpandKey, but before each block encryption the next 64 bits of salt
// (taken cyclically) are XORed into the block. key and salt must not be
// empty.
func (c *Cipher) ExpandSaltedKey(key, salt []byte) {
	j := 0
	for i := range c.p {
		c.p[i] ^= streamWord(key, &j)
	}
	j = 0
	var l, r uint32
	for i := 0; i < len(c.p); i += 2 {
		l ^= streamWord(salt, &j)
		r ^= streamWord(salt, &j)
		l, r = c.encrypt(l, r)
		c.p[i], c.p[i+1] = l, r
	}
	for s := range c.s {
		for i := 0; i < 256; i += 2 {
			l ^= streamWord(salt, &j)
			r ^= streamWord(salt, &j)
			l, r = c.encrypt(l, r)
			c.s[s][i], c.s[s][i+1] = l, r
		}
	}
}

// Encrypt encrypts the 8-byte block src into dst (which may overlap).
func (c *Cipher) Encrypt(dst, src []byte) {
	l, r := c.encrypt(binary.BigEndian.Uint32(src), binary.BigEndian.Uint32(src[4:]))
	binary.BigEndian.PutUint32(dst, l)
	binary.BigEndian.PutUint32(dst[4:], r)
}

// EncryptWords encrypts one block given as its two big-endian halves.
func (c *Cipher) EncryptWords(l, r uint32) (uint32, uint32) {
	return c.encrypt(l, r)
}

func (c *Cipher) f(x uint32) uint32 {
	return ((c.s[0][x>>24] + c.s[1][x>>16&0xff]) ^ c.s[2][x>>8&0xff]) + c.s[3][x&0xff]
}

func (c *Cipher) encrypt(l, r uint32) (uint32, uint32) {
	for i := 0; i < 16; i += 2 {
		l ^= c.p[i]
		r ^= c.f(l)
		r ^= c.p[i+1]
		l ^= c.f(r)
	}
	l ^= c.p[16]
	r ^= c.p[17]
	return r, l
}
