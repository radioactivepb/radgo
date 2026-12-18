package argon2

import (
	"encoding/binary"
	"hash"
	"math"
	"math/bits"
	"sync"

	"git.radon.win/radon/radlib-go/v2/crypto/blake2b"
)

// Version is the Argon2 version this package implements (1.3, RFC 9106).
const Version = 0x13

// Argon2 types (the "y" parameter of RFC 9106).
const (
	argon2d  = 0
	argon2i  = 1
	argon2id = 2
)

const (
	blockWords = 128 // 64-bit words in a 1 KiB block
	syncPoints = 4   // slices per pass
)

type block [blockWords]uint64

// Key derives a keyLen-byte key from password and salt with Argon2i
// (data-independent memory access). time is the number of passes,
// memory the memory size in KiB and threads the parallelism (lanes).
//
// The signature and output match golang.org/x/crypto/argon2.Key. Prefer
// IDKey for password hashing. Key allocates memory KiB at once (memory
// is raised to 8 KiB per thread if lower) and runs threads goroutines,
// so bound the parameters before passing ones from a file or the
// network; Verify does that for encoded hashes.
//
// Key panics if time or threads is 0, or if memory does not fit in the
// address space (more than 2 GiB on 32-bit platforms). keyLen 0 gives an
// empty key; RFC 9106 asks for at least 4 bytes.
func Key(password, salt []byte, time, memory uint32, threads uint8, keyLen uint32) []byte {
	return deriveKey(argon2i, password, salt, nil, nil, time, memory, uint32(threads), keyLen)
}

// IDKey derives a keyLen-byte key from password and salt with Argon2id,
// the variant RFC 9106 recommends for password hashing. The parameters,
// panics and costs are as for Key, and the output matches
// golang.org/x/crypto/argon2.IDKey.
//
// RFC 9106's first recommended option is time 1, memory 2 GiB
// (2*1024*1024), threads 4; its second, for less memory, is time 3,
// memory 64 MiB (64*1024), threads 4 (the DefaultTime, DefaultMemory and
// DefaultThreads of Hash). Use a random salt of 16 bytes or more and
// keyLen 32.
func IDKey(password, salt []byte, time, memory uint32, threads uint8, keyLen uint32) []byte {
	return deriveKey(argon2id, password, salt, nil, nil, time, memory, uint32(threads), keyLen)
}

// deriveKey is Argon2 (RFC 9106 section 3) with an optional secret and
// associated data. threads is 1 to 255 here.
func deriveKey(mode int, password, salt, secret, data []byte, time, memory, threads, keyLen uint32) []byte {
	if time < 1 {
		panic("argon2: number of rounds too small")
	}
	if threads < 1 {
		panic("argon2: parallelism degree too low")
	}
	h0 := initHash(password, salt, secret, data, time, memory, threads, keyLen, mode)

	// m' = 4p * floor(m / 4p), at least 8p blocks.
	memory = memory / (syncPoints * threads) * (syncPoints * threads)
	if memory < 2*syncPoints*threads {
		memory = 2 * syncPoints * threads
	}
	if uint64(memory) > uint64(math.MaxInt)/(blockWords*8) {
		panic("argon2: memory too large for this platform")
	}
	B := make([]block, memory)
	laneLen := memory / threads

	initBlocks(B, &h0, laneLen, threads)
	processBlocks(B, time, memory, threads, laneLen, mode)
	return finalize(B, laneLen, threads, keyLen)
}

func le32(h hash.Hash, v uint32) {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	h.Write(b[:])
}

// initHash is H0, with 8 spare bytes for the block counter and lane.
func initHash(password, salt, secret, data []byte, time, memory, threads, keyLen uint32, mode int) [blake2b.Size + 8]byte {
	h, _ := blake2b.New512(nil)
	le32(h, threads)
	le32(h, keyLen)
	le32(h, memory)
	le32(h, time)
	le32(h, Version)
	le32(h, uint32(mode))
	for _, b := range [][]byte{password, salt, secret, data} {
		le32(h, uint32(len(b)))
		h.Write(b)
	}
	var h0 [blake2b.Size + 8]byte
	h.Sum(h0[:0])
	return h0
}

// hashPrime is H' (RFC 9106 section 3.3): a variable-length hash writing
// len(out) bytes.
func hashPrime(out, in []byte) {
	n := uint32(len(out))
	if n == 0 {
		return
	}
	if n <= blake2b.Size {
		h, _ := blake2b.New(len(out), nil)
		le32(h, n)
		h.Write(in)
		h.Sum(out[:0])
		return
	}
	h, _ := blake2b.New512(nil)
	le32(h, n)
	h.Write(in)
	var v [blake2b.Size]byte
	h.Sum(v[:0])
	copy(out, v[:32])
	out = out[32:]
	for len(out) > blake2b.Size {
		h.Reset()
		h.Write(v[:])
		h.Sum(v[:0])
		copy(out, v[:32])
		out = out[32:]
	}
	h, _ = blake2b.New(len(out), nil)
	h.Write(v[:])
	h.Sum(out[:0])
}

func initBlocks(B []block, h0 *[blake2b.Size + 8]byte, laneLen, threads uint32) {
	var buf [1024]byte
	for lane := uint32(0); lane < threads; lane++ {
		j := lane * laneLen
		binary.LittleEndian.PutUint32(h0[blake2b.Size+4:], lane)
		for i := uint32(0); i < 2; i++ {
			binary.LittleEndian.PutUint32(h0[blake2b.Size:], i)
			hashPrime(buf[:], h0[:])
			for k := range B[j+i] {
				B[j+i][k] = binary.LittleEndian.Uint64(buf[k*8:])
			}
		}
	}
}

func processBlocks(B []block, time, memory, threads, laneLen uint32, mode int) {
	segLen := laneLen / syncPoints
	var wg sync.WaitGroup
	for pass := uint32(0); pass < time; pass++ {
		for slice := uint32(0); slice < syncPoints; slice++ {
			wg.Add(int(threads))
			for lane := uint32(0); lane < threads; lane++ {
				go func(lane uint32) {
					defer wg.Done()
					fillSegment(B, pass, slice, lane, time, memory, threads, laneLen, segLen, mode)
				}(lane)
			}
			wg.Wait()
		}
	}
}

func fillSegment(B []block, pass, slice, lane, time, memory, threads, laneLen, segLen uint32, mode int) {
	var addresses, in, zero block
	independent := mode == argon2i || (mode == argon2id && pass == 0 && slice < syncPoints/2)
	if independent {
		in[0] = uint64(pass)
		in[1] = uint64(lane)
		in[2] = uint64(slice)
		in[3] = uint64(memory)
		in[4] = uint64(time)
		in[5] = uint64(mode)
	}
	index := uint32(0)
	if pass == 0 && slice == 0 {
		index = 2 // the first two blocks of each lane come from H0
		if independent {
			nextAddresses(&addresses, &in, &zero)
		}
	}
	offset := lane*laneLen + slice*segLen + index
	for ; index < segLen; index, offset = index+1, offset+1 {
		prev := offset - 1
		if index == 0 && slice == 0 {
			prev += laneLen // wrap to the end of the lane
		}
		var rand uint64
		if independent {
			if index%blockWords == 0 {
				nextAddresses(&addresses, &in, &zero)
			}
			rand = addresses[index%blockWords]
		} else {
			rand = B[prev][0]
		}
		refLane := uint32(rand>>32) % threads
		if pass == 0 && slice == 0 {
			refLane = lane
		}
		refIndex := indexAlpha(rand, pass, slice, index, laneLen, segLen, refLane == lane)
		ref := refLane*laneLen + refIndex
		if pass == 0 {
			compress(&B[offset], &B[prev], &B[ref], false)
		} else {
			compress(&B[offset], &B[prev], &B[ref], true)
		}
	}
}

// nextAddresses computes the next block of pseudo-random addresses:
// G(0, G(0, input)) with the input's counter incremented first.
func nextAddresses(addresses, in, zero *block) {
	in[6]++
	compress(addresses, zero, in, false)
	compress(addresses, zero, addresses, false)
}

// indexAlpha maps the pseudo-random value to a block index in the lane
// (RFC 9106 section 3.4.1.2).
func indexAlpha(rand uint64, pass, slice, index, laneLen, segLen uint32, sameLane bool) uint32 {
	var area uint32
	switch {
	case pass == 0 && slice == 0:
		area = index - 1
	case pass == 0:
		area = slice * segLen
		if sameLane {
			area += index - 1
		} else if index == 0 {
			area--
		}
	default:
		area = laneLen - segLen
		if sameLane {
			area += index - 1
		} else if index == 0 {
			area--
		}
	}
	j1 := rand & 0xffffffff
	x := j1 * j1 >> 32
	y := uint64(area) * x >> 32
	rel := uint64(area) - 1 - y
	start := uint64(0)
	if pass != 0 && slice != syncPoints-1 {
		start = uint64(slice+1) * uint64(segLen)
	}
	return uint32((start + rel) % uint64(laneLen))
}

func finalize(B []block, laneLen, threads, keyLen uint32) []byte {
	var c block
	for lane := uint32(0); lane < threads; lane++ {
		last := &B[lane*laneLen+laneLen-1]
		for i := range c {
			c[i] ^= last[i]
		}
	}
	var buf [1024]byte
	for i, w := range c {
		binary.LittleEndian.PutUint64(buf[i*8:], w)
	}
	out := make([]byte, keyLen)
	hashPrime(out, buf[:])
	return out
}

// compress is G (RFC 9106 section 3.5): out = P(x ^ y) ^ (x ^ y), XORed
// into out's old value when xor is set (passes after the first).
func compress(out, x, y *block, xor bool) {
	var r, q block
	for i := range r {
		r[i] = x[i] ^ y[i]
	}
	q = r
	var v [16]uint64
	// Rows: eight runs of P over 16 consecutive words.
	for i := 0; i < blockWords; i += 16 {
		copy(v[:], q[i:i+16])
		permute(&v)
		copy(q[i:i+16], v[:])
	}
	// Columns: eight runs of P over the word pairs 2i, 2i+1 of each row.
	for i := 0; i < 16; i += 2 {
		for k := 0; k < 8; k++ {
			v[2*k] = q[16*k+i]
			v[2*k+1] = q[16*k+i+1]
		}
		permute(&v)
		for k := 0; k < 8; k++ {
			q[16*k+i] = v[2*k]
			q[16*k+i+1] = v[2*k+1]
		}
	}
	if xor {
		for i := range out {
			out[i] ^= q[i] ^ r[i]
		}
	} else {
		for i := range out {
			out[i] = q[i] ^ r[i]
		}
	}
}

// permute is the permutation P: BLAKE2b's round on 16 words, with
// BlaMka's multiplications (GB, RFC 9106 section 3.6), written out so the
// words stay in registers.
func permute(v *[16]uint64) {
	v0, v1, v2, v3, v4, v5, v6, v7, v8, v9, v10, v11, v12, v13, v14, v15 := v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7], v[8], v[9], v[10], v[11], v[12], v[13], v[14], v[15]
	v0 += v4 + 2*(v0&0xffffffff)*(v4&0xffffffff)
	v12 = bits.RotateLeft64(v12^v0, -32)
	v8 += v12 + 2*(v8&0xffffffff)*(v12&0xffffffff)
	v4 = bits.RotateLeft64(v4^v8, -24)
	v0 += v4 + 2*(v0&0xffffffff)*(v4&0xffffffff)
	v12 = bits.RotateLeft64(v12^v0, -16)
	v8 += v12 + 2*(v8&0xffffffff)*(v12&0xffffffff)
	v4 = bits.RotateLeft64(v4^v8, -63)
	v1 += v5 + 2*(v1&0xffffffff)*(v5&0xffffffff)
	v13 = bits.RotateLeft64(v13^v1, -32)
	v9 += v13 + 2*(v9&0xffffffff)*(v13&0xffffffff)
	v5 = bits.RotateLeft64(v5^v9, -24)
	v1 += v5 + 2*(v1&0xffffffff)*(v5&0xffffffff)
	v13 = bits.RotateLeft64(v13^v1, -16)
	v9 += v13 + 2*(v9&0xffffffff)*(v13&0xffffffff)
	v5 = bits.RotateLeft64(v5^v9, -63)
	v2 += v6 + 2*(v2&0xffffffff)*(v6&0xffffffff)
	v14 = bits.RotateLeft64(v14^v2, -32)
	v10 += v14 + 2*(v10&0xffffffff)*(v14&0xffffffff)
	v6 = bits.RotateLeft64(v6^v10, -24)
	v2 += v6 + 2*(v2&0xffffffff)*(v6&0xffffffff)
	v14 = bits.RotateLeft64(v14^v2, -16)
	v10 += v14 + 2*(v10&0xffffffff)*(v14&0xffffffff)
	v6 = bits.RotateLeft64(v6^v10, -63)
	v3 += v7 + 2*(v3&0xffffffff)*(v7&0xffffffff)
	v15 = bits.RotateLeft64(v15^v3, -32)
	v11 += v15 + 2*(v11&0xffffffff)*(v15&0xffffffff)
	v7 = bits.RotateLeft64(v7^v11, -24)
	v3 += v7 + 2*(v3&0xffffffff)*(v7&0xffffffff)
	v15 = bits.RotateLeft64(v15^v3, -16)
	v11 += v15 + 2*(v11&0xffffffff)*(v15&0xffffffff)
	v7 = bits.RotateLeft64(v7^v11, -63)
	v0 += v5 + 2*(v0&0xffffffff)*(v5&0xffffffff)
	v15 = bits.RotateLeft64(v15^v0, -32)
	v10 += v15 + 2*(v10&0xffffffff)*(v15&0xffffffff)
	v5 = bits.RotateLeft64(v5^v10, -24)
	v0 += v5 + 2*(v0&0xffffffff)*(v5&0xffffffff)
	v15 = bits.RotateLeft64(v15^v0, -16)
	v10 += v15 + 2*(v10&0xffffffff)*(v15&0xffffffff)
	v5 = bits.RotateLeft64(v5^v10, -63)
	v1 += v6 + 2*(v1&0xffffffff)*(v6&0xffffffff)
	v12 = bits.RotateLeft64(v12^v1, -32)
	v11 += v12 + 2*(v11&0xffffffff)*(v12&0xffffffff)
	v6 = bits.RotateLeft64(v6^v11, -24)
	v1 += v6 + 2*(v1&0xffffffff)*(v6&0xffffffff)
	v12 = bits.RotateLeft64(v12^v1, -16)
	v11 += v12 + 2*(v11&0xffffffff)*(v12&0xffffffff)
	v6 = bits.RotateLeft64(v6^v11, -63)
	v2 += v7 + 2*(v2&0xffffffff)*(v7&0xffffffff)
	v13 = bits.RotateLeft64(v13^v2, -32)
	v8 += v13 + 2*(v8&0xffffffff)*(v13&0xffffffff)
	v7 = bits.RotateLeft64(v7^v8, -24)
	v2 += v7 + 2*(v2&0xffffffff)*(v7&0xffffffff)
	v13 = bits.RotateLeft64(v13^v2, -16)
	v8 += v13 + 2*(v8&0xffffffff)*(v13&0xffffffff)
	v7 = bits.RotateLeft64(v7^v8, -63)
	v3 += v4 + 2*(v3&0xffffffff)*(v4&0xffffffff)
	v14 = bits.RotateLeft64(v14^v3, -32)
	v9 += v14 + 2*(v9&0xffffffff)*(v14&0xffffffff)
	v4 = bits.RotateLeft64(v4^v9, -24)
	v3 += v4 + 2*(v3&0xffffffff)*(v4&0xffffffff)
	v14 = bits.RotateLeft64(v14^v3, -16)
	v9 += v14 + 2*(v9&0xffffffff)*(v14&0xffffffff)
	v4 = bits.RotateLeft64(v4^v9, -63)
	v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7], v[8], v[9], v[10], v[11], v[12], v[13], v[14], v[15] = v0, v1, v2, v3, v4, v5, v6, v7, v8, v9, v10, v11, v12, v13, v14, v15
}
