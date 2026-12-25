package dwg

import "encoding/binary"

// The writing half of the compression of R2007 (§5.10 pp. 53-57); see
// lz7Decompress.

const (
	lz7MaxOffset = 0xFFFF         // of the instructions with a 16-bit offset
	lz7MaxLength = 0x100 + 0xFFFF // of the longest copy instruction
	lz7MinLength = 3
)

// lz7Writer builds a compressed stream. The copy last found waits, because
// its code also holds the count of a short run of bytes after it.
type lz7Writer struct {
	out       []byte
	n, off    int  // the waiting copy; n is 0 before the first
	afterCopy bool // the waiting copy follows a copy, not a run of bytes
	begun     bool // past the first run
}

// flush writes the waiting copy, then the run of bytes lit.
func (w *lz7Writer) flush(lit []byte) {
	few := byte(0) // a run of 1 to 7 bytes is counted in the code before it
	if len(lit) < 8 {
		few = byte(len(lit))
	}
	o, n := w.off-1, w.n
	switch {
	case !w.begun: // the first run
		if len(lit) < 8 {
			w.out = append(w.out, 0x20, 0, 0, few)
		}
	case n <= 14 && o < 0x200:
		w.out = append(w.out, byte(n<<4)|byte(o&15), byte(o>>4<<3)|few)
	case n <= 18 && o < 0x2000:
		w.out = append(w.out, 0x10|byte(n-3), byte(o), byte(o>>8<<3)|few)
	case n >= 19 && n <= 50 && o < 0x1000:
		l, op := n-19, byte(0)
		if w.afterCopy { // where a high half of 0 would start a run of bytes
			op = 0xF0
		}
		w.out = append(w.out, op|byte(l&15), byte(o), byte(l&0x10)<<3|byte(o>>8<<3)|few)
	case n <= 0xFF:
		w.out = append(w.out, 0x20|byte(n&7), byte(w.off), byte(w.off>>8), byte(n&0xF8)|few)
	default:
		l := n - 0x100
		w.out = append(w.out, 0x28|byte(l&7), byte(o), byte(o>>8), byte(l>>3), byte(l>>11<<3)|few)
	}
	w.begun = true
	w.afterCopy = len(lit) == 0
	if n := len(lit); n >= 23 {
		w.out = append(w.out, 0x0F)
		if n -= 23; n < 0xFF {
			w.out = append(w.out, byte(n))
		} else {
			w.out = append(w.out, 0xFF)
			for n -= 0xFF; n >= 0xFFFF; n -= 0xFFFF {
				w.out = append(w.out, 0xFF, 0xFF)
			}
			w.out = append(w.out, byte(n), byte(n>>8))
		}
	} else if n >= 8 {
		w.out = append(w.out, byte(n-8))
	}
	for len(lit) > 0 { // each run of up to 32 bytes in the order of §5.10.1
		order := lz7Order[min(len(lit), 32)]
		at := len(w.out)
		w.out = append(w.out, lit[:len(order)]...)
		for i, to := range order {
			w.out[at+int(to)] = lit[i]
		}
		lit = lit[len(order):]
	}
}

// lz7Compress compresses src for lz7Decompress. The result can be longer
// than src.
func lz7Compress(src []byte) []byte {
	if len(src) == 0 {
		return nil
	}
	w := &lz7Writer{}
	lit := 0 // start of the bytes not written yet
	// Chains of the earlier places with the same hash of 4 bytes. Copies of
	// 3 bytes only are not looked for: they save next to nothing.
	head, prev := make([]int32, 1<<13), make([]int32, len(src))
	hash := func(i int) uint32 { return binary.LittleEndian.Uint32(src[i:]) * 2654435761 >> 19 }
	insert := func(i int) {
		if i+4 <= len(src) {
			h := hash(i)
			prev[i], head[h] = head[h], int32(i+1)
		}
	}
	for i := 0; i < len(src); {
		best, off := 0, 0
		if i+4 <= len(src) {
			at := int(head[hash(i)]) - 1
			for tries := 0; at >= 0 && i-at <= lz7MaxOffset && tries < 16; tries++ {
				n := 0
				for n < lz7MaxLength && i+n < len(src) && src[at+n] == src[i+n] {
					n++
				}
				if n > best {
					best, off = n, i-at
				}
				at = int(prev[at]) - 1
			}
		}
		if best < lz7MinLength {
			insert(i)
			i++
			continue
		}
		w.flush(src[lit:i])
		w.n, w.off = best, off
		for k := range best {
			insert(i + k)
		}
		i += best
		lit = i
	}
	w.flush(src[lit:])
	return w.out
}
