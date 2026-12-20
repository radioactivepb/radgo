package xxhash

// XXH3 (64-bit) and XXH128, ported from the reference xxhash.h (BSD
// 2-clause, Yann Collet). Only the scalar code path is ported; the vector
// paths in the C library compute the same values.

import (
	"encoding/binary"
	"hash"
	"math/bits"
)

var kSecret = [192]byte{
	0xb8, 0xfe, 0x6c, 0x39, 0x23, 0xa4, 0x4b, 0xbe, 0x7c, 0x01, 0x81, 0x2c, 0xf7, 0x21, 0xad, 0x1c,
	0xde, 0xd4, 0x6d, 0xe9, 0x83, 0x90, 0x97, 0xdb, 0x72, 0x40, 0xa4, 0xa4, 0xb7, 0xb3, 0x67, 0x1f,
	0xcb, 0x79, 0xe6, 0x4e, 0xcc, 0xc0, 0xe5, 0x78, 0x82, 0x5a, 0xd0, 0x7d, 0xcc, 0xff, 0x72, 0x21,
	0xb8, 0x08, 0x46, 0x74, 0xf7, 0x43, 0x24, 0x8e, 0xe0, 0x35, 0x90, 0xe6, 0x81, 0x3a, 0x26, 0x4c,
	0x3c, 0x28, 0x52, 0xbb, 0x91, 0xc3, 0x00, 0xcb, 0x88, 0xd0, 0x65, 0x8b, 0x1b, 0x53, 0x2e, 0xa3,
	0x71, 0x64, 0x48, 0x97, 0xa2, 0x0d, 0xf9, 0x4e, 0x38, 0x19, 0xef, 0x46, 0xa9, 0xde, 0xac, 0xd8,
	0xa8, 0xfa, 0x76, 0x3f, 0xe3, 0x9c, 0x34, 0x3f, 0xf9, 0xdc, 0xbb, 0xc7, 0xc7, 0x0b, 0x4f, 0x1d,
	0x8a, 0x51, 0xe0, 0x4b, 0xcd, 0xb4, 0x59, 0x31, 0xc8, 0x9f, 0x7e, 0xc9, 0xd9, 0x78, 0x73, 0x64,
	0xea, 0xc5, 0xac, 0x83, 0x34, 0xd3, 0xeb, 0xc3, 0xc5, 0x81, 0xa0, 0xff, 0xfa, 0x13, 0x63, 0xeb,
	0x17, 0x0d, 0xdd, 0x51, 0xb7, 0xf0, 0xda, 0x49, 0xd3, 0x16, 0x55, 0x26, 0x29, 0xd4, 0x68, 0x9e,
	0x2b, 0x16, 0xbe, 0x58, 0x7d, 0x47, 0xa1, 0xfc, 0x8f, 0xf8, 0xb8, 0xd1, 0x7a, 0xd0, 0x31, 0xce,
	0x45, 0xcb, 0x3a, 0x8f, 0x95, 0x16, 0x04, 0x28, 0xaf, 0xd7, 0xfb, 0xca, 0xbb, 0x4b, 0x40, 0x7e,
}

const (
	primeMX1 = 0x165667919E3779F9
	primeMX2 = 0x9FB21C651E98DF25

	stripeLen          = 64
	secretConsumeRate  = 8
	secretLastAccStart = 7
	secretMergeStart   = 11
	secretSizeMin      = 136
	midSizeMax         = 240
	midStartOffset     = 3
	midLastOffset      = 17
	bufSize3           = 256
)

func le64(b []byte) uint64 { return binary.LittleEndian.Uint64(b) }
func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

func mulFold64(a, b uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	return hi ^ lo
}

func xxh64Avalanche(h uint64) uint64 {
	h ^= h >> 33
	h *= p64_2
	h ^= h >> 29
	h *= p64_3
	h ^= h >> 32
	return h
}

func avalanche3(h uint64) uint64 {
	h ^= h >> 37
	h *= primeMX1
	h ^= h >> 32
	return h
}

func rrmxmx(h, n uint64) uint64 {
	h ^= bits.RotateLeft64(h, 49) ^ bits.RotateLeft64(h, 24)
	h *= primeMX2
	h ^= (h >> 35) + n
	h *= primeMX2
	return h ^ h>>28
}

func mix16B(in, sec []byte, seed uint64) uint64 {
	return mulFold64(le64(in)^(le64(sec)+seed), le64(in[8:])^(le64(sec[8:])-seed))
}

// ---------- long inputs ----------

func initAcc() [8]uint64 {
	return [8]uint64{uint64(p32_3), p64_1, p64_2, p64_3, p64_4, uint64(p32_2), p64_5, uint64(p32_1)}
}

func accumulate512(acc *[8]uint64, in, sec []byte) {
	in = in[:64:64]
	sec = sec[:64:64]
	v0 := binary.LittleEndian.Uint64(in[0:8])
	k0 := v0 ^ binary.LittleEndian.Uint64(sec[0:8])
	v1 := binary.LittleEndian.Uint64(in[8:16])
	k1 := v1 ^ binary.LittleEndian.Uint64(sec[8:16])
	v2 := binary.LittleEndian.Uint64(in[16:24])
	k2 := v2 ^ binary.LittleEndian.Uint64(sec[16:24])
	v3 := binary.LittleEndian.Uint64(in[24:32])
	k3 := v3 ^ binary.LittleEndian.Uint64(sec[24:32])
	v4 := binary.LittleEndian.Uint64(in[32:40])
	k4 := v4 ^ binary.LittleEndian.Uint64(sec[32:40])
	v5 := binary.LittleEndian.Uint64(in[40:48])
	k5 := v5 ^ binary.LittleEndian.Uint64(sec[40:48])
	v6 := binary.LittleEndian.Uint64(in[48:56])
	k6 := v6 ^ binary.LittleEndian.Uint64(sec[48:56])
	v7 := binary.LittleEndian.Uint64(in[56:64])
	k7 := v7 ^ binary.LittleEndian.Uint64(sec[56:64])
	acc[0] += v1 + uint64(uint32(k0))*(k0>>32)
	acc[1] += v0 + uint64(uint32(k1))*(k1>>32)
	acc[2] += v3 + uint64(uint32(k2))*(k2>>32)
	acc[3] += v2 + uint64(uint32(k3))*(k3>>32)
	acc[4] += v5 + uint64(uint32(k4))*(k4>>32)
	acc[5] += v4 + uint64(uint32(k5))*(k5>>32)
	acc[6] += v7 + uint64(uint32(k6))*(k6>>32)
	acc[7] += v6 + uint64(uint32(k7))*(k7>>32)
}

func accumulate(acc *[8]uint64, in, sec []byte, nbStripes int) {
	for n := 0; n < nbStripes; n++ {
		accumulate512(acc, in[n*stripeLen:], sec[n*secretConsumeRate:])
	}
}

func scramble(acc *[8]uint64, sec []byte) {
	for i := 0; i < 8; i++ {
		a := acc[i]
		a ^= a >> 47
		a ^= le64(sec[8*i:])
		a *= uint64(p32_1)
		acc[i] = a
	}
}

func hashLongLoop(acc *[8]uint64, in, sec []byte) {
	nbStripesPerBlock := (len(sec) - stripeLen) / secretConsumeRate
	blockLen := stripeLen * nbStripesPerBlock
	nbBlocks := (len(in) - 1) / blockLen
	for n := 0; n < nbBlocks; n++ {
		accumulate(acc, in[n*blockLen:], sec, nbStripesPerBlock)
		scramble(acc, sec[len(sec)-stripeLen:])
	}
	nbStripes := ((len(in) - 1) - blockLen*nbBlocks) / stripeLen
	accumulate(acc, in[nbBlocks*blockLen:], sec, nbStripes)
	accumulate512(acc, in[len(in)-stripeLen:], sec[len(sec)-stripeLen-secretLastAccStart:])
}

func mergeAccs(acc *[8]uint64, sec []byte, start uint64) uint64 {
	r := start
	for i := 0; i < 4; i++ {
		r += mulFold64(acc[2*i]^le64(sec[16*i:]), acc[2*i+1]^le64(sec[16*i+8:]))
	}
	return avalanche3(r)
}

func finalizeLong64(acc *[8]uint64, sec []byte, n uint64) uint64 {
	return mergeAccs(acc, sec[secretMergeStart:], n*p64_1)
}

func finalizeLong128(acc *[8]uint64, sec []byte, n uint64) Uint128 {
	return Uint128{
		Lo: finalizeLong64(acc, sec, n),
		Hi: mergeAccs(acc, sec[len(sec)-stripeLen-secretMergeStart:], ^(n * p64_2)),
	}
}

func customSecret(seed uint64) []byte {
	s := make([]byte, len(kSecret))
	for i := 0; i < len(kSecret); i += 16 {
		binary.LittleEndian.PutUint64(s[i:], le64(kSecret[i:])+seed)
		binary.LittleEndian.PutUint64(s[i+8:], le64(kSecret[i+8:])-seed)
	}
	return s
}

// ---------- XXH3 64 ----------

func len0to16_64(in, sec []byte, seed uint64) uint64 {
	n := len(in)
	switch {
	case n > 8:
		bf1 := (le64(sec[24:]) ^ le64(sec[32:])) + seed
		bf2 := (le64(sec[40:]) ^ le64(sec[48:])) - seed
		lo := le64(in) ^ bf1
		hi := le64(in[n-8:]) ^ bf2
		acc := uint64(n) + bits.ReverseBytes64(lo) + hi + mulFold64(lo, hi)
		return avalanche3(acc)
	case n >= 4:
		seed ^= uint64(bits.ReverseBytes32(uint32(seed))) << 32
		in1 := le32(in)
		in2 := le32(in[n-4:])
		bf := (le64(sec[8:]) ^ le64(sec[16:])) - seed
		in64 := uint64(in2) + uint64(in1)<<32
		return rrmxmx(in64^bf, uint64(n))
	case n > 0:
		c1, c2, c3 := in[0], in[n>>1], in[n-1]
		combined := uint32(c1)<<16 | uint32(c2)<<24 | uint32(c3) | uint32(n)<<8
		bf := uint64(le32(sec)^le32(sec[4:])) + seed
		return xxh64Avalanche(uint64(combined) ^ bf)
	}
	return xxh64Avalanche(seed ^ le64(sec[56:]) ^ le64(sec[64:]))
}

func len17to128_64(in, sec []byte, seed uint64) uint64 {
	n := len(in)
	acc := uint64(n) * p64_1
	if n > 32 {
		if n > 64 {
			if n > 96 {
				acc += mix16B(in[48:], sec[96:], seed)
				acc += mix16B(in[n-64:], sec[112:], seed)
			}
			acc += mix16B(in[32:], sec[64:], seed)
			acc += mix16B(in[n-48:], sec[80:], seed)
		}
		acc += mix16B(in[16:], sec[32:], seed)
		acc += mix16B(in[n-32:], sec[48:], seed)
	}
	acc += mix16B(in, sec, seed)
	acc += mix16B(in[n-16:], sec[16:], seed)
	return avalanche3(acc)
}

func len129to240_64(in, sec []byte, seed uint64) uint64 {
	n := len(in)
	acc := uint64(n) * p64_1
	nbRounds := n / 16
	for i := 0; i < 8; i++ {
		acc += mix16B(in[16*i:], sec[16*i:], seed)
	}
	accEnd := mix16B(in[n-16:], sec[secretSizeMin-midLastOffset:], seed)
	acc = avalanche3(acc)
	for i := 8; i < nbRounds; i++ {
		accEnd += mix16B(in[16*i:], sec[16*(i-8)+midStartOffset:], seed)
	}
	return avalanche3(acc + accEnd)
}

func short64(in, sec []byte, seed uint64) uint64 {
	switch n := len(in); {
	case n <= 16:
		return len0to16_64(in, sec, seed)
	case n <= 128:
		return len17to128_64(in, sec, seed)
	default:
		return len129to240_64(in, sec, seed)
	}
}

// Sum3 returns the 64-bit XXH3 hash of b with the given seed.
func Sum3(b []byte, seed uint64) uint64 {
	if len(b) <= midSizeMax {
		return short64(b, kSecret[:], seed)
	}
	sec := kSecret[:]
	if seed != 0 {
		sec = customSecret(seed)
	}
	acc := initAcc()
	hashLongLoop(&acc, b, sec)
	return finalizeLong64(&acc, sec, uint64(len(b)))
}

// ---------- XXH128 ----------

// Uint128 is a 128-bit hash value.
type Uint128 struct {
	Hi, Lo uint64
}

// Bytes returns the canonical big-endian form, high half first, as the
// xxhsum tool prints it.
func (u Uint128) Bytes() []byte {
	b := make([]byte, 16)
	binary.BigEndian.PutUint64(b, u.Hi)
	binary.BigEndian.PutUint64(b[8:], u.Lo)
	return b
}

func len0to16_128(in, sec []byte, seed uint64) Uint128 {
	n := len(in)
	switch {
	case n > 8:
		bfl := (le64(sec[32:]) ^ le64(sec[40:])) - seed
		bfh := (le64(sec[48:]) ^ le64(sec[56:])) + seed
		lo := le64(in)
		hi := le64(in[n-8:])
		mHi, mLo := bits.Mul64(lo^hi^bfl, p64_1)
		mLo += uint64(n-1) << 54
		hi ^= bfh
		mHi += hi + uint64(uint32(hi))*uint64(p32_2-1)
		mLo ^= bits.ReverseBytes64(mHi)
		hHi, hLo := bits.Mul64(mLo, p64_2)
		hHi += mHi * p64_2
		return Uint128{Hi: avalanche3(hHi), Lo: avalanche3(hLo)}
	case n >= 4:
		seed ^= uint64(bits.ReverseBytes32(uint32(seed))) << 32
		inLo := le32(in)
		inHi := le32(in[n-4:])
		in64 := uint64(inLo) + uint64(inHi)<<32
		bf := (le64(sec[16:]) ^ le64(sec[24:])) + seed
		mHi, mLo := bits.Mul64(in64^bf, p64_1+uint64(n)<<2)
		mHi += mLo << 1
		mLo ^= mHi >> 3
		mLo ^= mLo >> 35
		mLo *= primeMX2
		mLo ^= mLo >> 28
		return Uint128{Hi: avalanche3(mHi), Lo: mLo}
	case n > 0:
		c1, c2, c3 := in[0], in[n>>1], in[n-1]
		cl := uint32(c1)<<16 | uint32(c2)<<24 | uint32(c3) | uint32(n)<<8
		ch := bits.RotateLeft32(bits.ReverseBytes32(cl), 13)
		bfl := uint64(le32(sec)^le32(sec[4:])) + seed
		bfh := uint64(le32(sec[8:])^le32(sec[12:])) - seed
		return Uint128{Hi: xxh64Avalanche(uint64(ch) ^ bfh), Lo: xxh64Avalanche(uint64(cl) ^ bfl)}
	}
	bfl := le64(sec[64:]) ^ le64(sec[72:])
	bfh := le64(sec[80:]) ^ le64(sec[88:])
	return Uint128{Hi: xxh64Avalanche(seed ^ bfh), Lo: xxh64Avalanche(seed ^ bfl)}
}

func mix32B(acc Uint128, in1, in2, sec []byte, seed uint64) Uint128 {
	acc.Lo += mix16B(in1, sec, seed)
	acc.Lo ^= le64(in2) + le64(in2[8:])
	acc.Hi += mix16B(in2, sec[16:], seed)
	acc.Hi ^= le64(in1) + le64(in1[8:])
	return acc
}

func finish128(acc Uint128, n int, seed uint64) Uint128 {
	lo := acc.Lo + acc.Hi
	hi := acc.Lo*p64_1 + acc.Hi*p64_4 + (uint64(n)-seed)*p64_2
	return Uint128{Lo: avalanche3(lo), Hi: -avalanche3(hi)}
}

func len17to128_128(in, sec []byte, seed uint64) Uint128 {
	n := len(in)
	acc := Uint128{Lo: uint64(n) * p64_1}
	if n > 32 {
		if n > 64 {
			if n > 96 {
				acc = mix32B(acc, in[48:], in[n-64:], sec[96:], seed)
			}
			acc = mix32B(acc, in[32:], in[n-48:], sec[64:], seed)
		}
		acc = mix32B(acc, in[16:], in[n-32:], sec[32:], seed)
	}
	acc = mix32B(acc, in, in[n-16:], sec, seed)
	return finish128(acc, n, seed)
}

func len129to240_128(in, sec []byte, seed uint64) Uint128 {
	n := len(in)
	acc := Uint128{Lo: uint64(n) * p64_1}
	for i := 32; i < 160; i += 32 {
		acc = mix32B(acc, in[i-32:], in[i-16:], sec[i-32:], seed)
	}
	acc.Lo = avalanche3(acc.Lo)
	acc.Hi = avalanche3(acc.Hi)
	for i := 160; i <= n; i += 32 {
		acc = mix32B(acc, in[i-32:], in[i-16:], sec[midStartOffset+i-160:], seed)
	}
	acc = mix32B(acc, in[n-16:], in[n-32:], sec[secretSizeMin-midLastOffset-16:], -seed)
	return finish128(acc, n, seed)
}

func short128(in, sec []byte, seed uint64) Uint128 {
	switch n := len(in); {
	case n <= 16:
		return len0to16_128(in, sec, seed)
	case n <= 128:
		return len17to128_128(in, sec, seed)
	default:
		return len129to240_128(in, sec, seed)
	}
}

// Sum128 returns the 128-bit XXH3 hash (XXH128) of b with the given seed.
func Sum128(b []byte, seed uint64) Uint128 {
	if len(b) <= midSizeMax {
		return short128(b, kSecret[:], seed)
	}
	sec := kSecret[:]
	if seed != 0 {
		sec = customSecret(seed)
	}
	acc := initAcc()
	hashLongLoop(&acc, b, sec)
	return finalizeLong128(&acc, sec, uint64(len(b)))
}

// ---------- streaming ----------

// state3 is the streaming state shared by Digest3 and Digest128.
type state3 struct {
	acc            [8]uint64
	buf            [bufSize3]byte
	buffered       int
	nbStripesSoFar int
	total          uint64
	seed           uint64
	secret         []byte
}

func (s *state3) reset(seed uint64) {
	s.acc = initAcc()
	s.buffered = 0
	s.nbStripesSoFar = 0
	s.total = 0
	if seed == 0 {
		s.secret = kSecret[:]
	} else if seed != s.seed || s.secret == nil || &s.secret[0] == &kSecret[0] {
		s.secret = customSecret(seed)
	}
	s.seed = seed
}

func (s *state3) consumeStripes(acc *[8]uint64, sofar *int, in []byte, nbStripes int) []byte {
	sec := s.secret
	secretLimit := len(sec) - stripeLen
	perBlock := secretLimit / secretConsumeRate
	initial := sec[*sofar*secretConsumeRate:]
	if nbStripes >= perBlock-*sofar {
		this := perBlock - *sofar
		for {
			accumulate(acc, in, initial, this)
			scramble(acc, sec[secretLimit:])
			in = in[this*stripeLen:]
			nbStripes -= this
			this = perBlock
			initial = sec
			*sofar = 0
			if nbStripes < perBlock {
				break
			}
		}
	}
	if nbStripes > 0 {
		accumulate(acc, in, initial, nbStripes)
		in = in[nbStripes*stripeLen:]
		*sofar += nbStripes
	}
	return in
}

func (s *state3) write(p []byte) {
	s.total += uint64(len(p))
	if len(p) <= bufSize3-s.buffered {
		copy(s.buf[s.buffered:], p)
		s.buffered += len(p)
		return
	}
	if s.buffered > 0 {
		load := bufSize3 - s.buffered
		copy(s.buf[s.buffered:], p[:load])
		p = p[load:]
		s.consumeStripes(&s.acc, &s.nbStripesSoFar, s.buf[:], bufSize3/stripeLen)
		s.buffered = 0
	}
	if len(p) > bufSize3 {
		nbStripes := (len(p) - 1) / stripeLen
		rest := s.consumeStripes(&s.acc, &s.nbStripesSoFar, p, nbStripes)
		consumed := len(p) - len(rest)
		copy(s.buf[bufSize3-stripeLen:], p[consumed-stripeLen:consumed])
		p = rest
	}
	copy(s.buf[:], p)
	s.buffered = len(p)
}

func (s *state3) digestLong() [8]uint64 {
	acc := s.acc
	sec := s.secret
	secretLimit := len(sec) - stripeLen
	var last []byte
	if s.buffered >= stripeLen {
		nbStripes := (s.buffered - 1) / stripeLen
		sofar := s.nbStripesSoFar
		s.consumeStripes(&acc, &sofar, s.buf[:], nbStripes)
		last = s.buf[s.buffered-stripeLen : s.buffered]
	} else {
		var tmp [stripeLen]byte
		catchup := stripeLen - s.buffered
		copy(tmp[:], s.buf[bufSize3-catchup:])
		copy(tmp[catchup:], s.buf[:s.buffered])
		last = tmp[:]
	}
	accumulate512(&acc, last, sec[secretLimit-secretLastAccStart:])
	return acc
}

// Digest3 is a streaming 64-bit XXH3 digest. It implements hash.Hash64.
type Digest3 struct{ s state3 }

// New3 returns a Digest3 with the given seed.
func New3(seed uint64) *Digest3 {
	d := &Digest3{}
	d.s.reset(seed)
	return d
}

var _ hash.Hash64 = (*Digest3)(nil)

// Reset implements hash.Hash: it returns the hash to its initial state.
func (d *Digest3) Reset() { d.s.reset(d.s.seed) }

// Size implements hash.Hash: the number of bytes Sum appends.
func (d *Digest3) Size() int { return 8 }

// BlockSize implements hash.Hash.
func (d *Digest3) BlockSize() int { return stripeLen }

// Write implements io.Writer.
func (d *Digest3) Write(p []byte) (int, error) { d.s.write(p); return len(p), nil }

// Sum64 returns the hash of everything written so far.
func (d *Digest3) Sum64() uint64 {
	s := &d.s
	if s.total > midSizeMax {
		acc := s.digestLong()
		return finalizeLong64(&acc, s.secret, s.total)
	}
	return short64(s.buf[:s.total], kSecret[:], s.seed)
}

// Sum appends the big-endian hash to b.
func (d *Digest3) Sum(b []byte) []byte {
	return binary.BigEndian.AppendUint64(b, d.Sum64())
}

// Digest128 is a streaming XXH128 digest. It implements hash.Hash; Sum
// appends the canonical big-endian form.
type Digest128 struct{ s state3 }

// New128 returns a Digest128 with the given seed.
func New128(seed uint64) *Digest128 {
	d := &Digest128{}
	d.s.reset(seed)
	return d
}

var _ hash.Hash = (*Digest128)(nil)

// Reset implements hash.Hash: it returns the hash to its initial state.
func (d *Digest128) Reset() { d.s.reset(d.s.seed) }

// Size implements hash.Hash: the number of bytes Sum appends.
func (d *Digest128) Size() int { return 16 }

// BlockSize implements hash.Hash.
func (d *Digest128) BlockSize() int { return stripeLen }

// Write implements io.Writer.
func (d *Digest128) Write(p []byte) (int, error) { d.s.write(p); return len(p), nil }

// Sum128 returns the hash of everything written so far.
func (d *Digest128) Sum128() Uint128 {
	s := &d.s
	if s.total > midSizeMax {
		acc := s.digestLong()
		return finalizeLong128(&acc, s.secret, s.total)
	}
	return short128(s.buf[:s.total], kSecret[:], s.seed)
}

// Sum appends the canonical big-endian hash to b.
func (d *Digest128) Sum(b []byte) []byte {
	return append(b, d.Sum128().Bytes()...)
}
