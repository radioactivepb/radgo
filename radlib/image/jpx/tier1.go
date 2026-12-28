package jpx

// Decoding of the code-blocks, T.800 annex D, on the arithmetic decoder of
// annex C.

// Styles of code-blocks, table A.19. The one for predictable termination (16)
// changes nothing for a decoder.
const (
	styleBypass   = 1
	styleReset    = 2
	styleTermAll  = 4
	styleCausal   = 8
	styleSegments = 32
)

// Contexts, table D.1 and after it.
const (
	ctxSign    = 9
	ctxRefine  = 14
	ctxRun     = 17
	ctxUniform = 18
	numCtx     = 19
)

// State of a coefficient.
const (
	sig     = 1 // it is significant
	neg     = 2 // and negative
	visited = 4 // coded in this bit-plane
	refined = 8 // refined before
)

// The significant neighbours of a coefficient, a bit for each.
const (
	nearW = 1 << iota
	nearE
	nearN
	nearS
	nearNW
	nearNE
	nearSW
	nearSE
	nearBelow = nearS | nearSW | nearSE
)

// zeroContexts give the context of table D.1 by the orientation of the
// sub-band (0 LL and LH, 1 HL, 2 HH) and the significant neighbours.
var zeroContexts = func() (t [3][256]uint8) {
	for near := range 256 {
		h := near&1 + near>>1&1
		v := near>>2&1 + near>>3&1
		d := near>>4&1 + near>>5&1 + near>>6&1 + near>>7&1
		t[0][near], t[1][near] = zeroContext(h, v, d), zeroContext(v, h, d)
		switch hv := h + v; {
		case d >= 3:
			t[2][near] = 8
		case d == 2:
			t[2][near] = uint8(6 + min(hv, 1))
		case d == 1:
			t[2][near] = uint8(3 + min(hv, 2))
		default:
			t[2][near] = uint8(min(hv, 2))
		}
	}
	return t
}()

// zeroContext is the column of table D.1 for LL and LH.
func zeroContext(h, v, d int) uint8 {
	switch {
	case h == 2:
		return 8
	case h == 1 && v >= 1:
		return 7
	case h == 1 && d >= 1:
		return 6
	case h == 1:
		return 5
	case v == 2:
		return 4
	case v == 1:
		return 3
	}
	return uint8(min(d, 2))
}

// blockDecoder decodes one code-block after another.
type blockDecoder struct {
	w, h   int
	stride int
	flags  []uint8  // these four with a border of one
	near   []uint8  // the significant neighbours
	val    []uint32 // magnitudes
	low    []uint8  // the lowest bit-plane that is known of each
	cx     [numCtx]mqState
	mq     *arithDecoder
	raw    *rawReader
	zero   *[256]uint8
	causal bool

	// What was known before a pass that may be noise.
	oldFlags, oldLow []uint8
	oldVal           []uint32
}

func (b *blockDecoder) resetContexts() {
	b.cx = [numCtx]mqState{0: 4 << 1, ctxRun: 3 << 1, ctxUniform: 46 << 1}
}

// rawReader reads the bits of the lazy passes, D.6.
type rawReader struct {
	b    []byte
	p    int
	left int
	cur  byte
	past int
}

func (r *rawReader) bit() uint8 {
	if r.left == 0 {
		was := r.cur
		r.cur, r.left = 0xFF, 8
		if r.p < len(r.b) {
			r.cur = r.b[r.p]
			r.p++
		} else {
			r.past++
		}
		if was == 0xFF {
			r.left = 7
		}
	}
	r.left--
	return r.cur >> r.left & 1
}

// lookAhead is how many bytes the arithmetic decoder makes up before a bit
// rests on them.
const lookAhead = 2

// decode decodes c, which leaves the magnitudes and flags in b. The sub-band
// has the orientation orient, and planes bit-planes.
func (b *blockDecoder) decode(c *codeBlock, orient, style, planes int) {
	b.w, b.h, b.zero = int(c.x1-c.x0), int(c.y1-c.y0), &zeroContexts[[4]int{0, 1, 0, 2}[orient]]
	b.stride = b.w + 2
	n := b.stride * (b.h + 2)
	if cap(b.flags) < n {
		b.flags, b.near, b.val, b.low = make([]uint8, n), make([]uint8, n), make([]uint32, n), make([]uint8, n)
	}
	b.flags, b.near, b.val, b.low = b.flags[:n], b.near[:n], b.val[:n], b.low[:n]
	clear(b.flags)
	clear(b.near)
	clear(b.val)
	b.causal = style&styleCausal != 0
	b.resetContexts()
	plane := planes - 1 - int(c.zeroPlanes)
	pass, kind := 0, 2
	for _, s := range c.segments {
		raw := style&styleBypass != 0 && pass >= 10 && kind != 2
		if raw {
			b.raw = &rawReader{b: s.data}
		} else {
			b.mq = newArith(s.data)
		}
		for range s.passes {
			if plane < 0 || plane >= maxPlanes {
				return
			}
			if s.cut {
				b.oldFlags = append(b.oldFlags[:0], b.flags...)
				b.oldLow = append(b.oldLow[:0], b.low...)
				b.oldVal = append(b.oldVal[:0], b.val...)
			}
			switch kind {
			case 0:
				b.significance(plane, raw)
			case 1:
				b.refine(plane, raw)
			default:
				b.cleanup(plane)
				if style&styleSegments != 0 {
					for range 4 {
						b.mq.bit(&b.cx[ctxUniform])
					}
				}
			}
			if s.cut && (raw && b.raw.past > 0 || !raw && b.mq.past >= lookAhead) {
				// The end of this pass is noise. What came before is not.
				copy(b.flags, b.oldFlags)
				copy(b.low, b.oldLow)
				copy(b.val, b.oldVal)
				return
			}
			if style&styleReset != 0 {
				b.resetContexts()
			}
			pass++
			if kind++; kind == 3 {
				kind = 0
				plane--
			}
		}
	}
}

// become makes the coefficient at i significant, from bit-plane plane on, and
// tells its neighbours. s is 1 if it is negative.
func (b *blockDecoder) become(i, plane int, s uint8) {
	b.flags[i] |= sig | s<<1
	b.val[i], b.low[i] = 1<<plane, uint8(plane)
	up, on, dn := b.near[i-b.stride-1:][:3], b.near[i-1:][:3], b.near[i+b.stride-1:][:3]
	up[0] |= nearSE
	up[1] |= nearS
	up[2] |= nearSW
	on[0] |= nearE
	on[2] |= nearW
	dn[0] |= nearNE
	dn[1] |= nearN
	dn[2] |= nearNW
}

// signPart is what a neighbour adds to the sign's context, table D.2.
func signPart(f uint8) int {
	switch f & (sig | neg) {
	case sig:
		return 1
	case sig | neg:
		return -1
	}
	return 0
}

// sign decodes the sign of the coefficient at i, D.3.2, and makes it
// significant. below is false where the line below does not count.
func (b *blockDecoder) sign(i, plane int, below bool) {
	h, v := signPart(b.flags[i-1])+signPart(b.flags[i+1]), signPart(b.flags[i-b.stride])
	if below {
		v += signPart(b.flags[i+b.stride])
	}
	h, v = max(-1, min(h, 1)), max(-1, min(v, 1))
	flip := uint8(0)
	if h < 0 || h == 0 && v < 0 {
		h, v, flip = -h, -v, 1
	}
	b.become(i, plane, b.mq.bit(&b.cx[ctxSign+3*h+v])^flip)
}

// The passes go over the block in the order of the scan, D.1: strips of four
// lines, column by column.

func (b *blockDecoder) significance(plane int, raw bool) {
	for y := 0; y < b.h; y += 4 {
		end := min(y+4, b.h)
		for x := range b.w {
			i := (y+1)*b.stride + x + 1
			for j := y; j < end; j, i = j+1, i+b.stride {
				near, below := b.near[i], true
				if b.causal && j == y+3 {
					near, below = near&^nearBelow, false
				}
				if near == 0 || b.flags[i]&sig != 0 {
					continue
				}
				b.flags[i] |= visited
				switch {
				case raw:
					if b.raw.bit() == 1 {
						b.become(i, plane, b.raw.bit())
					}
				case b.mq.bit(&b.cx[b.zero[near]]) == 1:
					b.sign(i, plane, below)
				}
			}
		}
	}
}

func (b *blockDecoder) refine(plane int, raw bool) {
	for y := 0; y < b.h; y += 4 {
		end := min(y+4, b.h)
		for x := range b.w {
			i := (y+1)*b.stride + x + 1
			for j := y; j < end; j, i = j+1, i+b.stride {
				f := b.flags[i]
				if f&(sig|visited) != sig {
					continue
				}
				var bit uint8
				if raw {
					bit = b.raw.bit()
				} else {
					c := ctxRefine + 2
					if f&refined == 0 {
						near := b.near[i]
						if b.causal && j == y+3 {
							near &^= nearBelow
						}
						c = ctxRefine + b2i(near != 0)
					}
					bit = b.mq.bit(&b.cx[c])
				}
				b.val[i] |= uint32(bit) << plane
				b.low[i] = uint8(plane)
				b.flags[i] = f | refined
			}
		}
	}
}

func (b *blockDecoder) cleanup(plane int) {
	s := b.stride
	for y := 0; y < b.h; y += 4 {
		end := min(y+4, b.h)
		for x := range b.w {
			i := (y+1)*s + x + 1
			j := y
			if end-y == 4 {
				last := b.near[i+3*s]
				if b.causal {
					last &^= nearBelow
				}
				if b.near[i]|b.near[i+s]|b.near[i+2*s]|last == 0 && (b.flags[i]|b.flags[i+s]|b.flags[i+2*s]|b.flags[i+3*s])&(sig|visited) == 0 {
					// Four at once.
					if b.mq.bit(&b.cx[ctxRun]) == 0 {
						continue
					}
					k := int(b.mq.bit(&b.cx[ctxUniform])) << 1
					k |= int(b.mq.bit(&b.cx[ctxUniform]))
					b.sign(i+k*s, plane, !(b.causal && k == 3))
					j, i = y+k+1, i+(k+1)*s
				}
			}
			for ; j < end; j, i = j+1, i+s {
				if b.flags[i]&(sig|visited) != 0 {
					continue
				}
				near, below := b.near[i], true
				if b.causal && j == y+3 {
					near, below = near&^nearBelow, false
				}
				if b.mq.bit(&b.cx[b.zero[near]]) == 1 {
					b.sign(i, plane, below)
				}
			}
		}
	}
	for i := range b.flags {
		b.flags[i] &^= visited
	}
}
