package stream

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
)

// NAL follows an H.264 or H.265 stream as containers have it: NAL units with
// their lengths before them, and parameter sets in an avcC or hvcC record, in
// the packets (avc3, hev1), or both.
type NAL struct {
	hevc   bool
	length int // bytes of a unit's length in the packets

	setup, sets setStore // of the record, and as they are now
	use         [][]byte // the sets of the last picture
	info        Info
}

// Kinds of parameter sets.
const (
	kindVPS = iota
	kindSPS
	kindPPS
)

type setID struct{ kind, id int }

// setStore holds parameter sets by their kind and number, so it can't grow
// past 16 + 32 + 256 of them.
type setStore map[setID]parameterSet

type parameterSet struct {
	data   []byte
	parent int  // the SPS of a PPS, the VPS of an H.265 SPS
	info   Info // of an SPS
}

// maxSet is more than the longest parameter set takes: a length has 16 bits
// in the records.
const maxSet = 1<<16 - 1

// NewNAL reads an avcC record (H.264) or an hvcC record (H.265).
func NewNAL(hevc bool, record []byte) (*NAL, error) {
	n := &NAL{hevc: hevc, setup: setStore{}}
	bad := fmt.Errorf("%w: setup record of %d bytes", ErrBad, len(record))
	b := record
	take := func(k int) []byte {
		if k > len(b) {
			b = nil
			return nil
		}
		v := b[:k]
		b = b[k:]
		return v
	}
	var first []byte // the first SPS
	// units reads count units with 16-bit lengths.
	units := func(count int) bool {
		for range count {
			l := take(2)
			if l == nil {
				return false
			}
			u := take(int(l[0])<<8 | int(l[1]))
			if u == nil {
				return false
			}
			if kind, ok := n.kindOf(u); ok && n.add(n.setup, kind, u) && kind == kindSPS && first == nil {
				first = u
			}
		}
		return true
	}
	if !hevc {
		h := take(6)
		if h == nil || h[0] != 1 {
			return nil, bad
		}
		n.length = int(h[4]&3) + 1
		if !units(int(h[5] & 31)) {
			return nil, bad
		}
		if c := take(1); c == nil || !units(int(c[0])) {
			return nil, bad
		}
	} else {
		h := take(23)
		if h == nil || h[0] > 1 {
			return nil, bad
		}
		n.length = int(h[21]&3) + 1
		for range h[22] {
			a := take(3)
			if a == nil || !units(int(a[1])<<8|int(a[2])) {
				return nil, bad
			}
		}
	}
	n.Reset()
	if first != nil {
		for k, s := range n.sets {
			if k.kind == kindSPS && bytes.Equal(s.data, first) {
				if use, in, ok := n.of(k.id); ok {
					n.use, n.info = use, in
				}
			}
		}
	}
	return n, nil
}

// Reset goes back to the parameter sets of the record, for a jump to another
// place: what the packets there need of their own, they have.
func (n *NAL) Reset() {
	n.sets = setStore{}
	for k, v := range n.setup {
		n.sets[k] = v
	}
}

// HeaderLen is the bytes of the lengths in the samples that Unit returns.
func (n *NAL) HeaderLen() int {
	if n.length == 3 {
		return 4
	}
	return n.length
}

// Sets returns the parameter sets of the last picture: an H.265 stream's VPS,
// then the SPS, then the PPSs that refer to it. It is nil before there are
// any.
func (n *NAL) Sets() [][]byte { return n.use }

// Info says what the SPS of Sets says.
func (n *NAL) Info() Info { return n.info }

func (n *NAL) kindOf(u []byte) (kind int, ok bool) {
	if !n.hevc {
		if len(u) < 2 {
			return 0, false
		}
		switch u[0] & 31 {
		case 7:
			return kindSPS, true
		case 8:
			return kindPPS, true
		}
		return 0, false
	}
	// The sets of higher layers, of a second view say, are left to the
	// decoder.
	if len(u) < 3 || u[0]&1 != 0 || u[1]>>3 != 0 {
		return 0, false
	}
	switch u[0] >> 1 & 63 {
	case 32:
		return kindVPS, true
	case 33:
		return kindSPS, true
	case 34:
		return kindPPS, true
	}
	return 0, false
}

// add puts a parameter set into s. One that can't be read is left out.
func (n *NAL) add(s setStore, kind int, u []byte) bool {
	if len(u) > maxSet {
		return false
	}
	head := 1
	if n.hevc {
		head = 2
	}
	if len(u) <= head {
		return false
	}
	var p parameterSet
	var id int
	switch {
	case kind == kindVPS:
		id = int(u[head] >> 4)
	case kind == kindSPS && !n.hevc:
		var err error
		if id, p.info, err = h264SPS(u); err != nil {
			return false
		}
	case kind == kindSPS:
		var err error
		if id, p.parent, p.info, err = h265SPS(u); err != nil {
			return false
		}
	default:
		r := &bits{b: unescape(u[head:], 16)}
		pps, sps := r.ue(), r.ue()
		if r.bad || pps > 255 || sps > 31 {
			return false
		}
		id, p.parent = int(pps), int(sps)
	}
	k := setID{kind, id}
	if old, ok := s[k]; ok && bytes.Equal(old.data, u) {
		return true
	}
	p.data = bytes.Clone(u)
	s[k] = p
	return true
}

// of returns the sets that pictures of an SPS use.
func (n *NAL) of(sps int) (use [][]byte, in Info, ok bool) {
	s, ok := n.sets[setID{kindSPS, sps}]
	if !ok {
		return nil, in, false
	}
	if n.hevc {
		v, ok := n.sets[setID{kindVPS, s.parent}]
		if !ok {
			return nil, in, false
		}
		use = append(use, v.data)
	}
	use = append(use, s.data)
	var ids []int
	for k, p := range n.sets {
		if k.kind == kindPPS && p.parent == sps {
			ids = append(ids, k.id)
		}
	}
	if len(ids) == 0 {
		return nil, in, false
	}
	slices.SortFunc(ids, cmp.Compare)
	for _, id := range ids {
		use = append(use, n.sets[setID{kindPPS, id}].data)
	}
	return use, s.info, true
}

// slicePPS returns the number of the PPS of a unit that is a slice.
func (n *NAL) slicePPS(u []byte) (id int, slice, ok bool) {
	if !n.hevc {
		if len(u) == 0 {
			return 0, false, false
		}
		if t := u[0] & 31; t != 1 && t != 2 && t != 5 {
			return 0, false, false
		}
		r := &bits{b: unescape(u[1:], 32)}
		r.ue() // first_mb_in_slice
		r.ue() // slice_type
		v := r.ue()
		return int(v), true, !r.bad && v <= 255
	}
	if len(u) < 3 || u[0]>>1&63 > 31 || u[0]&1 != 0 || u[1]>>3 != 0 {
		return 0, false, false
	}
	t := u[0] >> 1 & 63
	r := &bits{b: unescape(u[2:], 32)}
	r.bit() // first_slice_segment_in_pic_flag
	if t >= 16 && t <= 23 {
		r.bit() // no_output_of_prior_pics_flag
	}
	v := r.ue()
	return int(v), true, !r.bad && v <= 63
}

// Unit reads the packet of one picture. It returns the sample to give to the
// decoder, without the parameter sets and with lengths of HeaderLen bytes,
// which may be data itself; nil if the packet has no picture. changed says
// that Sets has others than before.
func (n *NAL) Unit(data []byte) (sample []byte, changed bool, err error) {
	// Most packets have no parameter sets and go to the decoder as they
	// are; out is made when that isn't so.
	var out []byte
	copied := n.length == 3
	kept, picture, pps := 0, false, -1
	at := 0
	for at+n.length <= len(data) {
		l := 0
		for _, c := range data[at : at+n.length] {
			l = l<<8 | int(c)
		}
		if l < 0 || l > len(data)-at-n.length {
			return nil, false, fmt.Errorf("%w: a NAL unit of %d bytes in %d", ErrBad, l, len(data)-at-n.length)
		}
		u := data[at+n.length : at+n.length+l]
		start := at
		at += n.length + l
		kind, isSet := n.kindOf(u)
		if isSet {
			n.add(n.sets, kind, u)
		}
		if isSet || l == 0 {
			if !copied {
				out, copied = append(out, data[:start]...), true
			}
			continue
		}
		if id, slice, ok := n.slicePPS(u); slice {
			if !ok {
				return nil, false, fmt.Errorf("%w: slice header", ErrBad)
			}
			if pps < 0 {
				pps = id
			}
		}
		if n.isVCL(u) {
			picture = true
		}
		kept++
		if copied {
			for i := n.HeaderLen() - 1; i >= 0; i-- {
				out = append(out, byte(l>>(8*i)))
			}
			out = append(out, u...)
		}
	}
	if !copied {
		out = data[:at]
	}
	if kept == 0 && at == 0 {
		return nil, false, fmt.Errorf("%w: a packet of %d bytes", ErrBad, len(data))
	}
	if !picture {
		return nil, false, nil
	}
	if pps >= 0 {
		p, ok := n.sets[setID{kindPPS, pps}]
		if !ok {
			return nil, false, fmt.Errorf("%w: no picture parameter set %d", ErrBad, pps)
		}
		use, in, ok := n.of(p.parent)
		if !ok {
			return nil, false, fmt.Errorf("%w: no parameter sets for set %d", ErrBad, pps)
		}
		if !slices.EqualFunc(use, n.use, bytes.Equal) {
			n.use, n.info, changed = use, in, true
		}
	} else if n.use == nil {
		return nil, false, fmt.Errorf("%w: no parameter sets", ErrBad)
	}
	return out, changed, nil
}

func (n *NAL) isVCL(u []byte) bool {
	if len(u) == 0 {
		return false
	}
	if !n.hevc {
		t := u[0] & 31
		return t >= 1 && t <= 5
	}
	return u[0]>>1&63 <= 31
}
