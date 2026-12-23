package dwg

import "encoding/binary"

// The compression of R2004 pages (ODA spec §4.7 pp. 32-34), an LZ77
// variant: a first run of literal bytes, then copies of earlier output,
// each followed by more literals, up to the byte 0x11.

// lzEnd ends a compressed stream.
const lzEnd = 0x11

// lzMaxOffset is the largest offset field of a near copy, 14 bits.
const lzMaxOffset = 0x3FFF

// lzReader reads the length and offset codes of a compressed stream.
type lzReader struct {
	src []byte
	p   int
	max int // no length can be larger
	bad bool
}

func (r *lzReader) next() int {
	if r.p >= len(r.src) {
		r.bad = true
		return 1 // ends a run of zeros
	}
	c := r.src[r.p]
	r.p++
	return int(c)
}

// run continues a length whose first byte was 0: each further 0 adds 0xFF
// and the first other byte ends it. total is what the length has already,
// with all that its form adds, so nothing is added to a result near max.
func (r *lzReader) run(total int) int {
	for {
		c := r.next()
		add := c
		if c == 0 {
			add = 0xFF
		}
		if total > r.max-add { // before adding: int may have 32 bits
			r.bad = true
			return 0
		}
		if total += add; c != 0 {
			return total
		}
	}
}

// literals reads a Literal Length. A byte with a bit in the high nibble is
// the next opcode, and the length is 0.
func (r *lzReader) literals() int {
	c := r.next()
	switch {
	case r.bad:
		return 0
	case c&0xF0 != 0:
		r.p--
		return 0
	case c == 0:
		return r.run(0x0F + 3)
	}
	return c + 3
}

// long reads a Long Compression Offset and adds add to it.
func (r *lzReader) long(add int) int {
	if c := r.next(); c != 0 {
		return c + add
	}
	return r.run(0xFF + add)
}

// lzDecompress appends the data that src holds to dst. It fails, with
// ErrFormat, on more than max bytes, a copy from before the data, and a
// stream that does not end. It allocates no more than max bytes and
// does work in proportion to them and src. bias is lzOffsetBias.
func lzDecompress(dst, src []byte, max, bias int) ([]byte, error) {
	start := len(dst)
	r := &lzReader{src: src, max: max}
	bad := func(what string) ([]byte, error) {
		return dst[:start], formatErr("compressed data: %s at byte %d of %d", what, r.p, len(src))
	}
	n := r.literals()
	for {
		if r.bad || n > len(src)-r.p {
			return bad("cut short")
		}
		if n > max-(len(dst)-start) {
			return bad("too much data")
		}
		dst = append(dst, src[r.p:r.p+n]...)
		r.p += n

		op := r.next()
		if r.bad {
			return bad("no end")
		}
		if op == lzEnd {
			return dst, nil
		}
		var length, offset int
		switch {
		case op >= 0x40:
			length = op>>4 - 1
			offset = r.next()<<2 | op>>2&3
			n = op & 3
		case op >= 0x10:
			switch {
			case op == 0x10:
				length = r.long(9)
			case op < 0x20:
				length = op&0x0F + 2
			case op == 0x20:
				length = r.long(0x21)
			default:
				length = op - 0x1E
			}
			c := r.next()
			offset = c>>2 | r.next()<<6
			n = c & 3
			if op < 0x20 {
				offset += 0x3FFF
			}
		default:
			return bad("opcode below 0x10")
		}
		if n == 0 {
			n = r.literals()
		}
		if r.bad {
			return bad("cut short")
		}
		from := len(dst) - offset - bias
		if from < start || from >= len(dst) {
			return bad("copy from outside the data")
		}
		if length > max-(len(dst)-start) {
			return bad("too much data")
		}
		for ; length > 0; length-- { // may overlap what it writes
			dst = append(dst, dst[from])
			from++
		}
	}
}

// lzWriter builds a compressed stream. The copy last found waits, because
// its code also holds the count of literals after it.
type lzWriter struct {
	out            []byte
	length, offset int // the waiting copy; length 0 before the first
}

// number writes n >= 1 as the bytes that follow a 0: 0 for each 0xFF, then
// the rest.
func (w *lzWriter) number(n int) {
	for ; n > 0xFF; n -= 0xFF {
		w.out = append(w.out, 0)
	}
	w.out = append(w.out, byte(n))
}

// flush writes the waiting copy, then the literals lit.
func (w *lzWriter) flush(lit []byte) {
	n := len(lit)
	if w.length > 0 {
		few := 0
		if n < 4 {
			few = n
		}
		v := w.offset
		if w.length <= 14 && v <= 0x3FF {
			w.out = append(w.out, byte((w.length+1)<<4|v&3<<2|few), byte(v>>2))
		} else {
			if w.length <= 33 {
				w.out = append(w.out, byte(0x1E+w.length))
			} else {
				w.out = append(w.out, 0x20)
				long := w.length - 0x21
				if long > 0xFF {
					w.out = append(w.out, 0)
					long -= 0xFF
				}
				w.number(long)
			}
			w.out = append(w.out, byte(v&0x3F<<2|few), byte(v>>6))
		}
	}
	switch {
	case n < 4: // in the code of the copy
	case n <= 18:
		w.out = append(w.out, byte(n-3))
	default:
		w.out = append(w.out, 0)
		w.number(n - 3 - 0x0F)
	}
	w.out = append(w.out, lit...)
}

// lzCompress compresses src, which must hold at least 4 bytes: the first
// run of literals cannot be shorter. With runsOnly it only uses copies
// inside a run of one byte value, see lzRunsOnly.
func lzCompress(src []byte, runsOnly bool) []byte {
	const minLen = 4
	w := &lzWriter{}
	lit := 0 // start of the literals not written yet
	var head []int32
	var prev []int32
	if !runsOnly {
		head, prev = make([]int32, 1<<13), make([]int32, len(src))
	}
	hash := func(i int) uint32 { return binary.LittleEndian.Uint32(src[i:]) * 2654435761 >> 19 }
	insert := func(i int) {
		if !runsOnly && i+4 <= len(src) {
			h := hash(i)
			prev[i], head[h] = head[h], int32(i+1)
		}
	}
	for i := 0; i < 4 && i < len(src); i++ {
		insert(i)
	}
	for i := 4; i < len(src); {
		best, offset := 0, 0
		if runsOnly {
			c := src[i]
			if src[i-1] == c && src[i-2] == c {
				for best = 1; i+best < len(src) && src[i+best] == c; best++ {
				}
				offset = 1 // the source is one or two bytes back: both are c
			}
		} else if i+4 <= len(src) {
			at := int(head[hash(i)]) - 1
			for tries := 0; at >= 0 && i-at-lzOffsetBias <= lzMaxOffset && tries < 16; tries++ {
				n := 0
				for i+n < len(src) && src[at+n] == src[i+n] {
					n++
				}
				if n > best {
					best, offset = n, i-at-lzOffsetBias
				}
				at = int(prev[at]) - 1
			}
		}
		if best < minLen {
			insert(i)
			i++
			continue
		}
		w.flush(src[lit:i])
		w.length, w.offset = best, offset
		for k := 0; k < best; k++ {
			insert(i + k)
		}
		i += best
		lit = i
	}
	w.flush(src[lit:])
	return append(w.out, lzEnd)
}
