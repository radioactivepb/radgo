// Package rtable holds compact, read-only lookup tables that map a rune to a
// small integer, as used by the Unicode property packages in radlib-go.
//
// A table is a three-stage trie stored in string constants, so it lives in
// read-only data and costs nothing at program start:
//
//	stage 1: r >> 12        -> mid block number
//	stage 2: (r >> 6) & 63  -> leaf block number (within the mid block)
//	stage 3: r & 63         -> value (within the leaf block)
//
// Identical blocks at each stage are shared. Tables are produced by Build at
// generation time and written out as Go source with Table8.GoString or
// Table16.GoString.
package rtable

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	leafBits = 6
	leafSize = 1 << leafBits
	midBits  = 6
	midSize  = 1 << midBits
	topShift = leafBits + midBits
	maxRune  = 0x10FFFF
	numTop   = (maxRune >> topShift) + 1
)

// Table8 maps runes to 8-bit values.
type Table8 struct {
	Top  string // numTop entries, 2 bytes each: mid block number
	Mid  string // midSize entries per block, 2 bytes each: leaf block number
	Leaf string // leafSize bytes per block
}

// Lookup returns the value for r. Runes outside 0..0x10FFFF give 0.
func (t *Table8) Lookup(r rune) uint8 {
	if uint32(r) > maxRune {
		return 0
	}
	u := uint32(r)
	h := u >> topShift
	m := uint32(t.Top[2*h])<<8 | uint32(t.Top[2*h+1])
	mi := m<<midBits | (u>>leafBits)&(midSize-1)
	l := uint32(t.Mid[2*mi])<<8 | uint32(t.Mid[2*mi+1])
	return t.Leaf[l<<leafBits|u&(leafSize-1)]
}

// Table16 maps runes to 16-bit values.
type Table16 struct {
	Top  string
	Mid  string
	Leaf string // leafSize entries per block, 2 bytes each (big endian)
}

// Lookup returns the value for r. Runes outside 0..0x10FFFF give 0.
func (t *Table16) Lookup(r rune) uint16 {
	if uint32(r) > maxRune {
		return 0
	}
	u := uint32(r)
	h := u >> topShift
	m := uint32(t.Top[2*h])<<8 | uint32(t.Top[2*h+1])
	mi := m<<midBits | (u>>leafBits)&(midSize-1)
	l := uint32(t.Mid[2*mi])<<8 | uint32(t.Mid[2*mi+1])
	i := 2 * (l<<leafBits | u&(leafSize-1))
	return uint16(t.Leaf[i])<<8 | uint16(t.Leaf[i+1])
}

// Builder accumulates rune values before Build packs them.
type Builder struct {
	vals []uint16
}

// NewBuilder returns a builder with every rune set to def.
func NewBuilder(def uint16) *Builder {
	b := &Builder{vals: make([]uint16, maxRune+1)}
	if def != 0 {
		for i := range b.vals {
			b.vals[i] = def
		}
	}
	return b
}

// Set assigns v to r.
func (b *Builder) Set(r rune, v uint16) { b.vals[r] = v }

// SetRange assigns v to lo..hi inclusive.
func (b *Builder) SetRange(lo, hi rune, v uint16) {
	for r := lo; r <= hi; r++ {
		b.vals[r] = v
	}
}

// Get returns the value currently assigned to r.
func (b *Builder) Get(r rune) uint16 { return b.vals[r] }

type packed struct {
	top, mid []uint16
	leaves   [][]uint16
}

func (b *Builder) pack() packed {
	var p packed
	leafIdx := map[string]uint16{}
	midIdx := map[string]uint16{}
	key := func(v []uint16) string {
		var sb strings.Builder
		for _, x := range v {
			sb.WriteByte(byte(x >> 8))
			sb.WriteByte(byte(x))
		}
		return sb.String()
	}
	for h := 0; h < numTop; h++ {
		mid := make([]uint16, midSize)
		for m := 0; m < midSize; m++ {
			base := h<<topShift | m<<leafBits
			leaf := b.vals[base : base+leafSize]
			k := key(leaf)
			n, ok := leafIdx[k]
			if !ok {
				n = uint16(len(p.leaves))
				leafIdx[k] = n
				p.leaves = append(p.leaves, append([]uint16(nil), leaf...))
			}
			mid[m] = n
		}
		k := key(mid)
		n, ok := midIdx[k]
		if !ok {
			n = uint16(len(p.mid) / midSize)
			midIdx[k] = n
			p.mid = append(p.mid, mid...)
		}
		p.top = append(p.top, n)
	}
	return p
}

func be16(v []uint16) string {
	var sb strings.Builder
	for _, x := range v {
		sb.WriteByte(byte(x >> 8))
		sb.WriteByte(byte(x))
	}
	return sb.String()
}

// Build8 packs the builder into a Table8. It panics if a value exceeds 255.
func (b *Builder) Build8() *Table8 {
	p := b.pack()
	var leaf strings.Builder
	for _, l := range p.leaves {
		for _, x := range l {
			if x > 0xFF {
				panic("rtable: value does not fit in 8 bits")
			}
			leaf.WriteByte(byte(x))
		}
	}
	return &Table8{Top: be16(p.top), Mid: be16(p.mid), Leaf: leaf.String()}
}

// Build16 packs the builder into a Table16.
func (b *Builder) Build16() *Table16 {
	p := b.pack()
	var leaf strings.Builder
	for _, l := range p.leaves {
		leaf.WriteString(be16(l))
	}
	return &Table16{Top: be16(p.top), Mid: be16(p.mid), Leaf: leaf.String()}
}

// GoString renders t as a Go variable declaration named name.
func (t *Table8) GoString(name string) string {
	return fmt.Sprintf("var %s = &rtable.Table8{\n\tTop:  %s,\n\tMid:  %s,\n\tLeaf: %s,\n}\n",
		name, Quote(t.Top), Quote(t.Mid), Quote(t.Leaf))
}

// GoString renders t as a Go variable declaration named name.
func (t *Table16) GoString(name string) string {
	return fmt.Sprintf("var %s = &rtable.Table16{\n\tTop:  %s,\n\tMid:  %s,\n\tLeaf: %s,\n}\n",
		name, Quote(t.Top), Quote(t.Mid), Quote(t.Leaf))
}

// Size reports the bytes of data in t.
func (t *Table8) Size() int { return len(t.Top) + len(t.Mid) + len(t.Leaf) }

// Size reports the bytes of data in t.
func (t *Table16) Size() int { return len(t.Top) + len(t.Mid) + len(t.Leaf) }

// Quote renders s as a Go string literal split over lines of hex escapes.
func Quote(s string) string {
	if len(s) == 0 {
		return `""`
	}
	var sb strings.Builder
	const per = 32
	for i := 0; i < len(s); i += per {
		j := min(i+per, len(s))
		if i > 0 {
			sb.WriteString(" +\n\t\t")
		}
		sb.WriteByte('"')
		for k := i; k < j; k++ {
			sb.WriteString(`\x`)
			sb.WriteString(strconv.FormatUint(uint64(s[k])>>4, 16))
			sb.WriteString(strconv.FormatUint(uint64(s[k])&15, 16))
		}
		sb.WriteByte('"')
	}
	return sb.String()
}
