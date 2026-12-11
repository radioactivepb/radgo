// Package snappy implements Google's Snappy compression: the block format
// and the framing format (https://github.com/google/snappy), compatible
// with the reference library and with python-snappy.
//
// Encode and Decode handle single blocks, as used inside other formats
// (Parquet, LevelDB, Cassandra). NewReader and NewWriter handle the framing
// format ("sNaPpY" streams, the .sz files the snzip tool writes).
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package snappy

import (
	"encoding/binary"
	"errors"
	"math"
	"math/bits"
)

// ErrCorrupt reports malformed Snappy data.
var ErrCorrupt = errors.New("snappy: corrupt input")

// ErrTooLarge reports a block whose decoded length exceeds the limit.
var ErrTooLarge = errors.New("snappy: decoded block is too large")

const (
	tagLiteral = 0
	tagCopy1   = 1
	tagCopy2   = 2
	tagCopy4   = 3
)

// DecodedLen returns the length of the decoded block.
func DecodedLen(src []byte) (int, error) {
	v, n := binary.Uvarint(src)
	if n <= 0 || v > 0xffffffff {
		return 0, ErrCorrupt
	}
	if uint64(int(v)) != v {
		return 0, ErrTooLarge
	}
	return int(v), nil
}

// Decode decodes a block, reusing dst if it is large enough.
func Decode(dst, src []byte) ([]byte, error) {
	return DecodeLimit(dst, src, math.MaxInt)
}

// DecodeLimit is Decode that refuses blocks whose header claims more than
// limit bytes, before allocating anything.
func DecodeLimit(dst, src []byte, limit int) ([]byte, error) {
	v, n := binary.Uvarint(src)
	if n <= 0 || v > 0xffffffff {
		return nil, ErrCorrupt
	}
	if v > uint64(limit) {
		return nil, ErrTooLarge
	}
	dlen := int(v)
	// No element expands more than 64/3 times (a 3-byte copy of 64 bytes),
	// so a header claiming more than 22 times the input is corrupt; reject
	// it before allocating.
	if dlen/22 > len(src)-n {
		return nil, ErrCorrupt
	}
	if cap(dst) < dlen {
		dst = make([]byte, dlen)
	} else {
		dst = dst[:dlen]
	}
	if err := decodeBody(dst, src[n:]); err != nil {
		return nil, err
	}
	return dst, nil
}

func decodeBody(dst, src []byte) error {
	d, s := 0, 0
	for s < len(src) {
		tag := src[s]
		var length, off int
		switch tag & 3 {
		case tagLiteral:
			x := int(tag >> 2)
			s++
			if x >= 60 {
				nb := x - 59
				if s+nb > len(src) {
					return ErrCorrupt
				}
				x = 0
				for i := nb - 1; i >= 0; i-- {
					x = x<<8 | int(src[s+i])
				}
				s += nb
			}
			length = x + 1
			if length <= 0 || length > len(src)-s || length > len(dst)-d {
				return ErrCorrupt
			}
			copy(dst[d:], src[s:s+length])
			d += length
			s += length
			continue
		case tagCopy1:
			if s+2 > len(src) {
				return ErrCorrupt
			}
			length = 4 + int(tag>>2&7)
			off = int(tag>>5)<<8 | int(src[s+1])
			s += 2
		case tagCopy2:
			if s+3 > len(src) {
				return ErrCorrupt
			}
			length = 1 + int(tag>>2)
			off = int(binary.LittleEndian.Uint16(src[s+1:]))
			s += 3
		case tagCopy4:
			if s+5 > len(src) {
				return ErrCorrupt
			}
			length = 1 + int(tag>>2)
			off = int(binary.LittleEndian.Uint32(src[s+1:]))
			s += 5
		}
		if off <= 0 || off > d || length > len(dst)-d {
			return ErrCorrupt
		}
		m := d - off
		if off >= length {
			copy(dst[d:d+length], dst[m:m+length])
			d += length
		} else {
			end := d + length
			for d < end {
				d += copy(dst[d:end], dst[m:d])
			}
		}
	}
	if d != len(dst) {
		return ErrCorrupt
	}
	return nil
}

// MaxEncodedLen returns the largest encoded size of an n-byte block.
func MaxEncodedLen(n int) int { return 32 + n + n/6 }

const (
	maxBlock  = 1 << 16 // the encoder hashes 64 KiB fragments independently
	hashLog   = 14
	inputMarg = 15
)

// Encoder holds reusable state for Encode. The zero value is ready to use.
type Encoder struct {
	table []uint16
}

// Encode encodes src as one block, reusing dst if it is large enough.
func Encode(dst, src []byte) []byte {
	var e Encoder
	return e.Encode(dst, src)
}

// Encode encodes src as one block, reusing dst if it is large enough.
func (e *Encoder) Encode(dst, src []byte) []byte {
	dst = dst[:0]
	if cap(dst) < MaxEncodedLen(len(src)) {
		dst = make([]byte, 0, MaxEncodedLen(len(src)))
	}
	dst = binary.AppendUvarint(dst, uint64(len(src)))
	if e.table == nil {
		e.table = make([]uint16, 1<<hashLog)
	}
	for len(src) > 0 {
		p := src
		if len(p) > maxBlock {
			p = p[:maxBlock]
		}
		src = src[len(p):]
		if len(p) < inputMarg+2 {
			dst = emitLiteral(dst, p)
		} else {
			dst = e.encodeFragment(dst, p)
		}
	}
	return dst
}

func emitLiteral(dst, lit []byte) []byte {
	n := len(lit) - 1
	switch {
	case n < 60:
		dst = append(dst, byte(n)<<2|tagLiteral)
	case n < 1<<8:
		dst = append(dst, 60<<2|tagLiteral, byte(n))
	case n < 1<<16:
		dst = append(dst, 61<<2|tagLiteral, byte(n), byte(n>>8))
	case n < 1<<24:
		dst = append(dst, 62<<2|tagLiteral, byte(n), byte(n>>8), byte(n>>16))
	default:
		dst = append(dst, 63<<2|tagLiteral, byte(n), byte(n>>8), byte(n>>16), byte(n>>24))
	}
	return append(dst, lit...)
}

func emitCopy(dst []byte, off, length int) []byte {
	for length >= 68 {
		dst = append(dst, 63<<2|tagCopy2, byte(off), byte(off>>8))
		length -= 64
	}
	if length > 64 {
		dst = append(dst, 59<<2|tagCopy2, byte(off), byte(off>>8))
		length -= 60
	}
	if length >= 12 || off >= 2048 {
		return append(dst, byte(length-1)<<2|tagCopy2, byte(off), byte(off>>8))
	}
	return append(dst, byte(off>>8)<<5|byte(length-4)<<2|tagCopy1, byte(off))
}

func load32(b []byte, i int) uint32 { return binary.LittleEndian.Uint32(b[i:]) }
func load64(b []byte, i int) uint64 { return binary.LittleEndian.Uint64(b[i:]) }

func hash(u uint32) uint32 { return (u * 0x1e35a7bd) >> (32 - hashLog) }

// encodeFragment encodes at most 64 KiB with offsets inside the fragment.
func (e *Encoder) encodeFragment(dst, src []byte) []byte {
	t := e.table
	clear(t)
	limit := len(src) - inputMarg
	anchor := 0
	s := 1
	for {
		skip := 32
		var cand int
		for {
			if s > limit {
				goto tail
			}
			h := hash(load32(src, s))
			cand = int(t[h])
			t[h] = uint16(s)
			if load32(src, cand) == load32(src, s) && cand < s {
				break
			}
			s += skip >> 5
			skip++
		}
		dst = emitLiteral(dst, src[anchor:s])
		for {
			base := s
			s += 4
			for c := cand + 4; s+8 <= len(src); c, s = c+8, s+8 {
				if x := load64(src, c) ^ load64(src, s); x != 0 {
					s += bits.TrailingZeros64(x) >> 3
					goto matched
				}
			}
			for c := cand + (s - base); s < len(src) && src[c] == src[s]; c++ {
				s++
			}
		matched:
			dst = emitCopy(dst, base-cand, s-base)
			anchor = s
			if s >= limit {
				goto tail
			}
			t[hash(load32(src, s-1))] = uint16(s - 1)
			h := hash(load32(src, s))
			cand = int(t[h])
			t[h] = uint16(s)
			if cand >= s || load32(src, cand) != load32(src, s) {
				s++
				break
			}
		}
	}
tail:
	if anchor < len(src) {
		dst = emitLiteral(dst, src[anchor:])
	}
	return dst
}
