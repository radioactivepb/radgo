// Package lz4 implements the LZ4 block format and the LZ4 frame format
// (https://github.com/lz4/lz4/tree/dev/doc), compatible with the lz4
// command-line tool and liblz4.
//
// Blocks are compressed with a fast single-probe matcher (like LZ4_compress
// at acceleration 1) or, at higher levels, with hash chains and lazy
// matching (like LZ4HC). Frames are read with linked or independent blocks,
// block and content checksums, and the legacy format written by `lz4 -l`.
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package lz4

import (
	"encoding/binary"
	"errors"
	"math/bits"
)

// ErrCorrupt reports malformed LZ4 data.
var ErrCorrupt = errors.New("lz4: corrupt input")

// ErrShortBuffer reports that a block decodes to more than the buffer holds.
var ErrShortBuffer = errors.New("lz4: output buffer too small")

const (
	minMatch    = 4
	lastLits    = 5  // the last 5 bytes of a block are always literals
	mfLimit     = 12 // no match may start within the last 12 bytes
	maxDistance = 65535
)

// CompressBlockBound returns the largest compressed size of an n-byte block.
func CompressBlockBound(n int) int { return n + n/255 + 16 }

// DecodeBlock decompresses an LZ4 block into dst and returns the number of
// bytes written. dst must be large enough for the whole result; bytes of
// dst past the result may be overwritten.
func DecodeBlock(dst, src []byte) (int, error) {
	n, err := decodeBlock(dst, 0, src)
	return n, err
}

// DecodeBlockDict is DecodeBlock where matches may refer back into dict, the
// data that preceded this block.
func DecodeBlockDict(dst, src, dict []byte) (int, error) {
	if len(dict) == 0 {
		return DecodeBlock(dst, src)
	}
	if len(dict) > maxDistance {
		dict = dict[len(dict)-maxDistance:]
	}
	buf := make([]byte, len(dict)+len(dst))
	copy(buf, dict)
	end, err := decodeBlock(buf, len(dict), src)
	n := copy(dst, buf[len(dict):end])
	return n, err
}

// decodeBlock decodes src into out starting at out[start]; out[:start] is
// history that matches may use. It returns the end position in out.
func decodeBlock(out []byte, start int, src []byte) (int, error) {
	o, s := start, 0
	for {
		if s >= len(src) {
			return o, ErrCorrupt
		}
		tok := src[s]
		s++
		lit := int(tok >> 4)
		if lit < 15 && s+16 <= len(src) && o+16 <= len(out) {
			// Short literal run: copy 16 bytes, keep lit.
			binary.LittleEndian.PutUint64(out[o:], load64(src, s))
			binary.LittleEndian.PutUint64(out[o+8:], load64(src, s+8))
			o += lit
			s += lit
			if s == len(src) {
				return o, nil
			}
			goto offset
		}
		if lit == 15 {
			for {
				if s >= len(src) {
					return o, ErrCorrupt
				}
				b := src[s]
				s++
				lit += int(b)
				if b != 255 {
					break
				}
				if lit > len(src) {
					return o, ErrCorrupt
				}
			}
		}
		if lit > len(src)-s {
			return o, ErrCorrupt
		}
		if lit > len(out)-o {
			return o, ErrShortBuffer
		}
		copy(out[o:], src[s:s+lit])
		o += lit
		s += lit
		if s == len(src) {
			return o, nil // last sequence: literals only
		}
	offset:
		if s+2 > len(src) {
			return o, ErrCorrupt
		}
		off := int(src[s]) | int(src[s+1])<<8
		s += 2
		if off == 0 || off > o {
			return o, ErrCorrupt
		}
		ml := int(tok & 15)
		if ml == 15 {
			for {
				if s >= len(src) {
					return o, ErrCorrupt
				}
				b := src[s]
				s++
				ml += int(b)
				if b != 255 {
					break
				}
				if ml > len(out) {
					return o, ErrShortBuffer
				}
			}
		}
		ml += minMatch
		if ml > len(out)-o {
			return o, ErrShortBuffer
		}
		m := o - off
		if off >= 8 && ml <= 24 && o+24 <= len(out) {
			binary.LittleEndian.PutUint64(out[o:], load64(out, m))
			binary.LittleEndian.PutUint64(out[o+8:], load64(out, m+8))
			binary.LittleEndian.PutUint64(out[o+16:], load64(out, m+16))
			o += ml
		} else if off >= ml {
			copy(out[o:o+ml], out[m:m+ml])
			o += ml
		} else if off == 1 {
			b := out[m]
			d := out[o : o+ml]
			for i := range d {
				d[i] = b
			}
			o += ml
		} else {
			end := o + ml
			for o < end {
				o += copy(out[o:end], out[m:o])
			}
		}
	}
}

// emit appends one sequence: literals lits followed by a match of length ml
// (0 for the final literals-only sequence) at offset off.
func emit(dst []byte, lits []byte, off, ml int) []byte {
	ll := len(lits)
	tok := byte(0)
	if ll >= 15 {
		tok = 15 << 4
	} else {
		tok = byte(ll) << 4
	}
	mlc := ml - minMatch
	if ml > 0 {
		if mlc >= 15 {
			tok |= 15
		} else {
			tok |= byte(mlc)
		}
	}
	dst = append(dst, tok)
	if ll >= 15 {
		dst = appendLen(dst, ll-15)
	}
	dst = append(dst, lits...)
	if ml == 0 {
		return dst
	}
	dst = append(dst, byte(off), byte(off>>8))
	if mlc >= 15 {
		dst = appendLen(dst, mlc-15)
	}
	return dst
}

func appendLen(dst []byte, n int) []byte {
	for n >= 255 {
		dst = append(dst, 255)
		n -= 255
	}
	return append(dst, byte(n))
}

const (
	fastHashLog = 14
	fastHashMul = 2654435761
)

func load32(b []byte, i int) uint32 { return binary.LittleEndian.Uint32(b[i:]) }
func load64(b []byte, i int) uint64 { return binary.LittleEndian.Uint64(b[i:]) }

func hash4(u uint32, shift uint) uint32 { return (u * fastHashMul) >> shift }

// matchLen returns the length of the common prefix of src[a:] and src[b:],
// with b > a, not reading past limit.
func matchLen(src []byte, a, b, limit int) int {
	n := 0
	for b+n+8 <= limit {
		x := load64(src, a+n) ^ load64(src, b+n)
		if x != 0 {
			return n + bits.TrailingZeros64(x)>>3
		}
		n += 8
	}
	for b+n < limit && src[a+n] == src[b+n] {
		n++
	}
	return n
}

// Compressor holds reusable state for block compression. The zero value is
// ready to use; reusing one avoids allocating its tables for every block.
type Compressor struct {
	table []int32 // fast matcher: last position + 1 for each hash
	head  []int32 // HC: last position + 1 for each hash
	chain []uint16
}

// CompressBlock compresses src as one independent LZ4 block appended to dst.
// Level 0 or 1 uses the fast matcher; levels 2 to 12 use hash chains, with
// longer searches at higher levels, like LZ4HC.
func (c *Compressor) CompressBlock(dst, src []byte, level int) []byte {
	return c.compressWithHistory(dst, src, 0, level)
}

// compressWithHistory compresses src[start:]; matches may reach into
// src[:start].
func (c *Compressor) compressWithHistory(dst, src []byte, start, level int) []byte {
	if level <= 1 {
		return c.compressFast(dst, src, start)
	}
	return c.compressHC(dst, src, start, level)
}

// CompressBlock compresses src as one independent block appended to dst,
// with a fresh Compressor.
func CompressBlock(dst, src []byte, level int) []byte {
	var c Compressor
	return c.CompressBlock(dst, src, level)
}

func (c *Compressor) compressFast(dst, src []byte, start int) []byte {
	n := len(src)
	if n-start < mfLimit+1 {
		return emit(dst, src[start:], 0, 0)
	}
	if c.table == nil {
		c.table = make([]int32, 1<<fastHashLog)
	} else {
		clear(c.table)
	}
	t := c.table
	const shift = 32 - fastHashLog
	for i := max(0, start-maxDistance); i < start; i++ {
		t[hash4(load32(src, i), shift)] = int32(i + 1)
	}
	anchor := start
	limit := n - mfLimit // last position a match may start
	matchEnd := n - lastLits
	s := start + 1
	t[hash4(load32(src, start), shift)] = int32(start + 1)
	for {
		// Find a match, skipping faster through incompressible data.
		step, searches := 1, 1<<6
		var cand int
		for {
			if s > limit {
				return emit(dst, src[anchor:], 0, 0)
			}
			h := hash4(load32(src, s), shift)
			cand = int(t[h]) - 1
			t[h] = int32(s + 1)
			if cand >= 0 && s-cand <= maxDistance && load32(src, cand) == load32(src, s) {
				break
			}
			s += step
			searches++
			step = searches >> 6
		}
		// Extend backwards.
		for s > anchor && cand > 0 && src[s-1] == src[cand-1] {
			s--
			cand--
		}
		for {
			ml := minMatch + matchLen(src, cand+minMatch, s+minMatch, matchEnd)
			dst = emit(dst, src[anchor:s], s-cand, ml)
			s += ml
			anchor = s
			if s > limit {
				return emit(dst, src[anchor:], 0, 0)
			}
			t[hash4(load32(src, s-2), shift)] = int32(s - 2 + 1)
			// Try an immediate repeat match at s.
			h := hash4(load32(src, s), shift)
			cand = int(t[h]) - 1
			t[h] = int32(s + 1)
			if cand >= 0 && s-cand <= maxDistance && load32(src, cand) == load32(src, s) {
				continue
			}
			s++
			break
		}
	}
}

const (
	hcHashLog  = 15
	hcChainLen = 1 << 16
)

func (c *Compressor) compressHC(dst, src []byte, start, level int) []byte {
	n := len(src)
	if n-start < mfLimit+1 {
		return emit(dst, src[start:], 0, 0)
	}
	if level > 12 {
		level = 12
	}
	attempts := 1 << (level - 1) // 2: 2, 9: 256, 12: 2048
	if c.head == nil {
		c.head = make([]int32, 1<<hcHashLog)
		c.chain = make([]uint16, hcChainLen)
	} else {
		clear(c.head)
	}
	head, chain := c.head, c.chain
	const shift = 32 - hcHashLog
	next := max(0, start-maxDistance) // next position to insert
	insert := func(upto int) {
		for ; next < upto; next++ {
			h := hash4(load32(src, next), shift)
			prev := int(head[h]) - 1
			d := next - prev
			if prev < 0 || d > maxDistance {
				d = 0
			}
			chain[next&(hcChainLen-1)] = uint16(d)
			head[h] = int32(next + 1)
		}
	}
	limit := n - mfLimit
	matchEnd := n - lastLits
	// find returns the longest match at s (length 0 if none).
	find := func(s int) (int, int) {
		insert(s)
		h := hash4(load32(src, s), shift)
		cand := int(head[h]) - 1
		best, bestOff := 0, 0
		cur := load32(src, s)
		for k := 0; k < attempts && cand >= 0 && s-cand <= maxDistance; k++ {
			if load32(src, cand) == cur && (best == 0 || src[cand+best] == src[s+best]) {
				ml := minMatch + matchLen(src, cand+minMatch, s+minMatch, matchEnd)
				if ml > best {
					best, bestOff = ml, s-cand
					if s+ml >= matchEnd {
						break
					}
				}
			}
			d := int(chain[cand&(hcChainLen-1)])
			if d == 0 {
				break
			}
			cand -= d
		}
		return best, bestOff
	}
	anchor, s := start, start
	for s <= limit {
		ml, off := find(s)
		if ml < minMatch {
			s++
			continue
		}
		// Lazy evaluation: prefer a longer match starting one or two later.
		for s+1 <= limit {
			ml2, off2 := find(s + 1)
			if ml2 > ml+1 || (ml2 > ml && level >= 9) {
				s, ml, off = s+1, ml2, off2
				continue
			}
			break
		}
		// Extend backwards into pending literals.
		for s > anchor && s-off > 0 && src[s-1] == src[s-off-1] {
			s--
			ml++
		}
		dst = emit(dst, src[anchor:s], off, ml)
		s += ml
		anchor = s
	}
	return emit(dst, src[anchor:], 0, 0)
}
