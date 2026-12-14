// Package scrypt implements the scrypt key derivation function (RFC 7914).
//
// Key matches golang.org/x/crypto/scrypt.Key, OpenSSL and libsodium's
// crypto_pwhash_scryptsalsa208sha256_ll. Memory use is 128·N·r bytes
// plus 128·r·p; N = 1<<15, r = 8, p = 1 (32 MiB) is the usual interactive
// choice, and minisign keys use N = 1<<20 (1 GiB).
//
// # Quick start
//
//	// salt must be random and stored next to the derived key
//	key, err := scrypt.Key(password, salt, 1<<15, 8, 1, 32)
//	if err != nil {
//		return err
//	}
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package scrypt

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math/bits"
)

// Key derives a keyLen-byte key from password and salt. N is the CPU and
// memory cost (a power of two greater than 1), r the block size and p the
// parallelism; r·p must be below 1<<30, and parameters that need 2 GiB
// or more of memory are refused. Key allocates 128·N·r bytes at once and
// runs for time proportional to N·r·p, so bound all three before passing
// parameters that come from a file or the network.
func Key(password, salt []byte, N, r, p, keyLen int) ([]byte, error) {
	if N <= 1 || N&(N-1) != 0 {
		return nil, errors.New("scrypt: N must be a power of two greater than 1")
	}
	if r <= 0 || p <= 0 || uint64(r)*uint64(p) >= 1<<30 ||
		r > (1<<31-1)/128/p || r > (1<<31-1)/256 || N > (1<<31-1)/128/r {
		return nil, errors.New("scrypt: parameters too large")
	}
	b, err := pbkdf2.Key(sha256.New, string(password), salt, 1, p*128*r)
	if err != nil {
		return nil, err
	}
	x := make([]uint32, 32*r)
	v := make([]uint32, 32*r*N)
	tmp := make([]uint32, 16)
	for i := 0; i < p; i++ {
		smix(b[i*128*r:], r, N, v, x, tmp)
	}
	return pbkdf2.Key(sha256.New, string(password), b, 1, keyLen)
}

func smix(b []byte, r, N int, v, x, tmp []uint32) {
	n := 32 * r
	for i := range x {
		x[i] = binary.LittleEndian.Uint32(b[i*4:])
	}
	y := make([]uint32, n)
	for i := 0; i < N; i++ {
		copy(v[i*n:], x)
		blockMix(tmp, x, y, r)
		x, y = y, x
	}
	for i := 0; i < N; i++ {
		j := int(x[n-16] & uint32(N-1))
		vj := v[j*n : j*n+n]
		for k := range x {
			x[k] ^= vj[k]
		}
		blockMix(tmp, x, y, r)
		x, y = y, x
	}
	for i, w := range x {
		binary.LittleEndian.PutUint32(b[i*4:], w)
	}
}

// blockMix is scryptBlockMix: in and out are 2r 64-byte blocks.
func blockMix(t, in, out []uint32, r int) {
	copy(t, in[(2*r-1)*16:])
	for i := 0; i < 2*r; i++ {
		for k := 0; k < 16; k++ {
			t[k] ^= in[i*16+k]
		}
		salsa208(t)
		// even blocks go to the first half, odd to the second
		dst := (i/2 + (i&1)*r) * 16
		copy(out[dst:dst+16], t)
	}
}

func salsa208(b []uint32) {
	var x [16]uint32
	copy(x[:], b)
	rl := bits.RotateLeft32
	for i := 0; i < 8; i += 2 {
		x[4] ^= rl(x[0]+x[12], 7)
		x[8] ^= rl(x[4]+x[0], 9)
		x[12] ^= rl(x[8]+x[4], 13)
		x[0] ^= rl(x[12]+x[8], 18)
		x[9] ^= rl(x[5]+x[1], 7)
		x[13] ^= rl(x[9]+x[5], 9)
		x[1] ^= rl(x[13]+x[9], 13)
		x[5] ^= rl(x[1]+x[13], 18)
		x[14] ^= rl(x[10]+x[6], 7)
		x[2] ^= rl(x[14]+x[10], 9)
		x[6] ^= rl(x[2]+x[14], 13)
		x[10] ^= rl(x[6]+x[2], 18)
		x[3] ^= rl(x[15]+x[11], 7)
		x[7] ^= rl(x[3]+x[15], 9)
		x[11] ^= rl(x[7]+x[3], 13)
		x[15] ^= rl(x[11]+x[7], 18)
		x[1] ^= rl(x[0]+x[3], 7)
		x[2] ^= rl(x[1]+x[0], 9)
		x[3] ^= rl(x[2]+x[1], 13)
		x[0] ^= rl(x[3]+x[2], 18)
		x[6] ^= rl(x[5]+x[4], 7)
		x[7] ^= rl(x[6]+x[5], 9)
		x[4] ^= rl(x[7]+x[6], 13)
		x[5] ^= rl(x[4]+x[7], 18)
		x[11] ^= rl(x[10]+x[9], 7)
		x[8] ^= rl(x[11]+x[10], 9)
		x[9] ^= rl(x[8]+x[11], 13)
		x[10] ^= rl(x[9]+x[8], 18)
		x[12] ^= rl(x[15]+x[14], 7)
		x[13] ^= rl(x[12]+x[15], 9)
		x[14] ^= rl(x[13]+x[12], 13)
		x[15] ^= rl(x[14]+x[13], 18)
	}
	for i := range x {
		b[i] += x[i]
	}
}
