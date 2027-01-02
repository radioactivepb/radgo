package tags

import (
	"encoding/binary"
	"fmt"
	"math"
)

// mp4Moves is how the media data moves when the moov box changes: the
// byte at file offset v goes to to(v). Offsets before the tags stay,
// those in the moov box behind the tags move with the change of the
// tags, and those behind the moov box move with what a free box after
// it did not take up.
type mp4Moves struct {
	tagsEnd, moovEnd int64 // in the file as it was
	delta, shift     int64
}

func (m mp4Moves) to(v int64) int64 {
	switch {
	case v >= m.moovEnd:
		return v + m.shift
	case v >= m.tagsEnd:
		return v + m.delta
	}
	return v
}

// mp4Tracks corrects the file offsets in every track: the chunk offsets
// (stco, co64) and the offsets of the samples' auxiliary information
// (saio, which encrypted files have). kids are the children of the moov
// copy mv.
func mp4Tracks(ms *state, kids []box, mv []byte, mm mp4Moves) error {
	path := []string{"mdia", "minf", "stbl"}
	for _, trak := range kids {
		if trak.typ != "trak" {
			continue
		}
		level := []box{trak}
		for _, name := range path {
			var next []box
			for _, b := range level {
				bs, err := ms.boxes(b.start, b.end, 1<<12)
				if err != nil {
					return err
				}
				for _, c := range bs {
					if c.typ == name {
						next = append(next, c)
					}
				}
			}
			level = next
		}
		for _, stbl := range level {
			bs, err := ms.boxes(stbl.start, stbl.end, 1<<12)
			if err != nil {
				return err
			}
			for _, b := range bs {
				var err error
				switch b.typ {
				case "stco", "co64":
					// Chunks are never in the moov box, so they
					// move only with what follows it.
					if mm.shift == 0 {
						continue
					}
					err = mp4Chunks(mv[b.start:b.end], b.typ, mm)
				case "saio":
					err = mp4Saio(mv[b.start:b.end], mm)
				}
				if err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// mp4Chunks corrects the payload of an stco or co64 box.
func mp4Chunks(b []byte, typ string, mm mp4Moves) error {
	width := 4
	if typ == "co64" {
		width = 8
	}
	if len(b) < 8 {
		return fmt.Errorf("%w: %s box", ErrFormat, typ)
	}
	return mp4Offsets(b[8:], int64(binary.BigEndian.Uint32(b[4:])), width, typ, mm)
}

// mp4Saio corrects the payload of a saio box in a sample table, whose
// offsets count from the start of the file.
func mp4Saio(b []byte, mm mp4Moves) error {
	if len(b) < 8 {
		return fmt.Errorf("%w: saio box", ErrFormat)
	}
	width, at := 4, 4
	if b[0] != 0 {
		width = 8
	}
	if b[3]&1 != 0 {
		at += 8 // aux_info_type and its parameter
	}
	if len(b) < at+4 {
		return fmt.Errorf("%w: saio box", ErrFormat)
	}
	return mp4Offsets(b[at+4:], int64(binary.BigEndian.Uint32(b[at:])), width, "saio", mm)
}

// mp4Offsets corrects the n file offsets of width bytes at the start of
// b.
func mp4Offsets(b []byte, n int64, width int, typ string, mm mp4Moves) error {
	if n > int64(len(b)/width) {
		return fmt.Errorf("%w: %s entry count", ErrFormat, typ)
	}
	for i := range int(n) {
		p := b[i*width:][:width]
		u := mp4Uint(p)
		if u > math.MaxInt64 {
			return fmt.Errorf("%w: %s offset", ErrFormat, typ)
		}
		v := mm.to(int64(u))
		if v == int64(u) {
			continue
		}
		if !mp4Fits(v, width) {
			if width == 4 && v >= 0 {
				return fmt.Errorf("%w: offset past 4 GiB (%s)", ErrWriteUnsupported, typ)
			}
			return fmt.Errorf("%w: %s offset", ErrFormat, typ)
		}
		mp4PutUint(p, uint64(v))
	}
	return nil
}

// mp4Uint is the big-endian number in b, of at most 8 bytes; none is 0.
func mp4Uint(b []byte) uint64 {
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v
}

// mp4PutUint writes v into all of b.
func mp4PutUint(b []byte, v uint64) {
	for i := len(b) - 1; i >= 0; i-- {
		b[i] = byte(v)
		v >>= 8
	}
}

// mp4Fits reports whether v can be written in width bytes.
func mp4Fits(v int64, width int) bool {
	return v >= 0 && width > 0 && (width >= 8 || v < 1<<(8*width))
}

// mp4Items corrects the file offsets of the items (the iloc box) that
// the meta box m lists, if it does. payload gives the bytes of a box to
// read or to change; mp4Items returns the iloc box and its new payload,
// or nil when nothing in it moves. A meta box whose children cannot be
// listed holds no iloc that could be found.
func mp4Items(ms *state, m box, payload func(box) ([]byte, error), mm mp4Moves) (box, []byte, error) {
	start := m.start
	// ISO meta starts with version and flags, which are 0; QuickTime's
	// starts with the size of its first child.
	if h, err := ms.readFree(start, min(4, m.end-start)); err == nil && len(h) == 4 && binary.BigEndian.Uint32(h) == 0 {
		start += 4
	}
	kids, err := ms.boxes(start, m.end, 1<<12)
	if err != nil {
		return box{}, nil, nil
	}
	iloc, ok := findBox(kids, "iloc")
	if !ok {
		return box{}, nil, nil
	}
	// Data references that say "this file": the others point elsewhere.
	var here []bool
	if dinf, ok := findBox(kids, "dinf"); ok {
		bs, err := ms.boxes(dinf.start, dinf.end, 1<<10)
		if err != nil {
			return box{}, nil, err
		}
		if dref, ok := findBox(bs, "dref"); ok && dref.end-dref.start >= 8 {
			entries, err := ms.boxes(dref.start+8, dref.end, 1<<16)
			if err != nil {
				return box{}, nil, err
			}
			for _, e := range entries {
				h, err := ms.readFree(e.start, min(4, e.end-e.start))
				if err != nil {
					return box{}, nil, err
				}
				here = append(here, len(h) == 4 && h[3]&1 != 0)
			}
		}
	}
	b, err := payload(iloc)
	if err != nil {
		return box{}, nil, err
	}
	changed, err := mp4Iloc(b, here, mm)
	if err != nil || !changed {
		return box{}, nil, err
	}
	return iloc, b, nil
}

// mp4Iloc corrects the payload of an iloc box (ISO 14496-12, 8.11.3) in
// place and reports whether it changed. Only items stored at file
// offsets (construction method 0) in this file move; here says for each
// data reference whether it is this file.
func mp4Iloc(b []byte, here []bool, mm mp4Moves) (changed bool, err error) {
	bad := fmt.Errorf("%w: iloc box", ErrFormat)
	p := 0
	take := func(n int) []byte {
		if err != nil || n > len(b)-p {
			err = bad
			return nil
		}
		s := b[p : p+n]
		p += n
		return s
	}
	num := func(n int) uint64 { return mp4Uint(take(n)) }
	version := int(num(1))
	take(3)
	sizes := num(2)
	offSize, lenSize := int(sizes>>12&15), int(sizes>>8&15)
	baseSize, indexSize := int(sizes>>4&15), int(sizes&15)
	if err != nil {
		return false, err
	}
	if version > 2 {
		return false, fmt.Errorf("%w: iloc box of version %d", ErrWriteUnsupported, version)
	}
	if version == 0 {
		indexSize = 0
	}
	for _, n := range []int{offSize, lenSize, baseSize, indexSize} {
		if n != 0 && n != 4 && n != 8 {
			return false, bad
		}
	}
	idSize := 2
	if version == 2 {
		idSize = 4
	}
	type extent struct {
		at   []byte // the offset field
		off  int64
		move int64 // by how much its data moves
	}
	var extents []extent
	for range num(idSize) {
		take(idSize) // item_ID
		method := 0
		if version > 0 {
			method = int(num(2) & 15)
		}
		ref := int(num(2))
		baseAt := take(baseSize)
		base := mp4Uint(baseAt)
		count := int(num(2))
		if err != nil {
			return false, err
		}
		moves := method == 0 && (ref == 0 || ref <= len(here) && here[ref-1])
		extents = extents[:0]
		for range count {
			take(indexSize)
			at := take(offSize)
			off := mp4Uint(at)
			take(lenSize)
			if err != nil {
				return false, err
			}
			if !moves {
				continue
			}
			if base > math.MaxInt64 || off > math.MaxInt64-base {
				return false, bad
			}
			v := int64(base + off)
			extents = append(extents, extent{at, int64(off), mm.to(v) - v})
		}
		// The base offset takes the move when all extents move alike,
		// else each extent's own offset does.
		same, any := true, false
		for _, e := range extents {
			same = same && e.move == extents[0].move
			any = any || e.move != 0
		}
		if !any {
			continue
		}
		changed = true
		baseTakes := same && mp4Fits(int64(base)+extents[0].move, baseSize)
		extentsTake := true
		for _, e := range extents {
			extentsTake = extentsTake && mp4Fits(e.off+e.move, offSize)
		}
		switch {
		case baseTakes && (base != 0 || !extentsTake):
			mp4PutUint(baseAt, uint64(int64(base)+extents[0].move))
		case extentsTake:
			for _, e := range extents {
				mp4PutUint(e.at, uint64(e.off+e.move))
			}
		default:
			return false, fmt.Errorf("%w: item offsets of an iloc box that cannot hold where the data moves", ErrWriteUnsupported)
		}
	}
	return changed, err
}
