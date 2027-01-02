package vp9

import (
	"math/bits"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// Reading the coefficients of the transform blocks (6.4.21 to 6.4.26).

// scanOrder is the order of the coefficients of a transform block, and the
// neighbours of each that its context depends on (9.3.2).
type scanOrder struct {
	pos       []uint16
	neighbors [][2]uint16
}

// scans by transform size and type.
var scans = func() (s [4][4]scanOrder) {
	for size := range s {
		n := 4 << size
		for typ := range s[size] {
			o := &s[size][typ]
			row, col := typ == adstDct, typ == dctAdst
			pick := func(def, rows, cols []uint16) []uint16 {
				if row {
					return rows
				} else if col {
					return cols
				}
				return def
			}
			switch size {
			case tx4x4:
				o.pos = pick(defaultScan4x4[:], rowScan4x4[:], colScan4x4[:])
			case tx8x8:
				o.pos = pick(defaultScan8x8[:], rowScan8x8[:], colScan8x8[:])
			case tx16x16:
				o.pos = pick(defaultScan16x16[:], rowScan16x16[:], colScan16x16[:])
			default:
				o.pos = defaultScan32x32[:]
				row, col = false, false
			}
			o.neighbors = make([][2]uint16, len(o.pos))
			for c, p := range o.pos {
				i, j := int(p)/n, int(p)%n
				above, left := uint16((i-1)*n+j), uint16(i*n+j-1)
				switch {
				case c == 0:
					above, left = 0, 0
				case i > 0 && j > 0:
					if col {
						left = above
					} else if row {
						above = left
					}
				case i > 0:
					left = above
				default:
					above = left
				}
				o.neighbors[c] = [2]uint16{above, left}
			}
		}
	}
	return
}()

// bands gives the band of each position in the scan of a transform block:
// first those of 4x4, then those of the larger ones.
var bands = func() (t [2][1024]uint8) {
	copy(t[0][:], coefband4x4[:])
	n := 0
	for band, count := range [6]int{1, 2, 3, 4, 11, 1024} {
		for ; count > 0 && n < 1024; count-- {
			t[1][n] = uint8(band)
			n++
		}
	}
	return
}()

// pareto holds the probabilities of the nodes of token_tree from the third
// on, by the probability of the third (9.3.2).
var pareto = func() (t [256][8]uint8) {
	for p := 1; p < 256; p++ {
		x := (p - 1) / 2
		for i := range t[p] {
			if p&1 != 0 {
				t[p][i] = paretoTable[x][i]
			} else {
				t[p][i] = uint8((int(paretoTable[x][i]) + int(paretoTable[x+1][i])) >> 1)
			}
		}
	}
	return
}()

// planeSub returns the subsampling of a plane.
func (f *frame) planeSub(plane int) (x, y int) {
	if plane == 0 {
		return 0, 0
	}
	return f.subX, f.subY
}

// uvTxSize is get_uv_tx_size.
func (f *frame) uvTxSize(size, tx uint8) uint8 {
	if size < block8x8 {
		return tx4x4
	}
	return min(tx, maxTxsize[ssSize[size][f.subX][f.subY]])
}

// clearNonzero notes that the current block has no coefficients.
func (t *tileReader) clearNonzero() {
	for plane := range 3 {
		sx, sy := t.planeSub(plane)
		x, y := 2*t.miCol>>sx, 2*(t.miRow&7)>>sy
		clear(t.aboveNonzero[plane][x:][:2*t.width8>>sx])
		clear(t.leftNonzero[plane][y:][:2*t.height8>>sy])
	}
}

// residual reads the coefficients of a block that isn't skipped. It reports
// whether there are any.
func (t *tileReader) residual(inter bool) (any bool) {
	b := &t.blk
	r := t.out
	ref := count(inter)
	for plane := range 3 {
		sx, sy := t.planeSub(plane)
		tx := int(b.tx)
		if plane > 0 {
			tx = int(t.uvTxSize(b.size, b.tx))
		}
		step := 1 << tx
		x0, y0 := 2*t.miCol>>sx, 2*(t.miRow&7)>>sy
		w, h := 2*t.width8>>sx, 2*t.height8>>sy
		above, left := t.aboveNonzero[plane][x0:][:w], t.leftNonzero[plane][y0:][:h]
		// The part of the block that is in the frame.
		visW := min(w, 2*t.miCols>>sx-x0)
		visH := min(h, 2*t.miRows>>sy-2*t.miRow>>sy)
		typ := dctDct
		perBlock := false
		if plane == 0 && tx != tx32x32 && !t.hdr.Lossless {
			if tx > tx4x4 {
				typ = int(mode2txfmMap[b.mode])
			} else if !inter {
				typ = int(mode2txfmMap[b.mode])
				perBlock = b.size < block8x8
			}
		}
		for y := 0; y < h; y += step {
			if y >= visH {
				clear(left[y:])
				break
			}
			for x := 0; x < w; x += step {
				if x >= visW {
					clear(above[x:])
					break
				}
				if perBlock {
					typ = int(mode2txfmMap[b.subModes[y*2+x]])
				}
				a, l := above[x:x+step], left[y:y+step]
				before := len(r.coefs)
				n := t.tokens(min(plane, 1), ref, tx, typ, anySet(a)+anySet(l))
				r.txs = append(r.txs, txRec{n: uint16(len(r.coefs) - before), typ: uint8(typ)})
				v := uint8(0)
				if n > 0 {
					v = 1
					any = true
				}
				for i := range a {
					a[i] = v
					l[i] = v
				}
				if v != 0 {
					if x+step > visW {
						clear(a[visW-x:])
					}
					if y+step > visH {
						clear(l[visH-y:])
					}
				}
			}
		}
	}
	return
}

func anySet(ctx []uint8) int {
	v := uint8(0)
	for _, c := range ctx {
		v |= c
	}
	return int(v)
}

// tokens reads the coefficients of a transform block and adds them to the
// row. It returns how far they go in the scan.
func (t *tileReader) tokens(plane, ref, tx, typ, ctx int) int {
	// The first reads are written out, on copies that needn't be in memory:
	// this loop is what decoding high bit rates takes most time for.
	b := t.b
	value, rng, ahead := b.Value, b.Range, b.Count
	order := &scans[tx][typ]
	pos := order.pos
	neighbors := order.neighbors[:len(pos)]
	band := bands[min(tx, 1)][:len(pos)]
	probs := &t.probs.coef[tx][plane][ref]
	tokens, more := &t.counts.token[tx][plane][ref], &t.counts.moreCoefs[tx][plane][ref]
	cache := &t.tokenCache
	coefs := t.out.coefs
	dq := int(t.dequant[plane][0])
	half := count(tx == tx32x32)
	afterZero := false
	c := 0
	for ; c < len(pos); c++ {
		if c > 0 {
			nb := &neighbors[c]
			ctx = int(1+cache[nb[0]&1023]+cache[nb[1]&1023]) >> 1
		}
		k := band[c] & 7 % 6
		p := &probs[k][ctx]
		if ahead < 4*7 {
			// Enough for the four reads up to the sign.
			b.Value, b.Count = value, ahead
			b.Fill()
			value, ahead = b.Value, b.Count
		}

		if !afterZero { // more_coefs doesn't follow ZERO_TOKEN
			split := 1 + ((rng-1)*uint32(p[0]))>>8
			big := uint64(split) << 56
			if value < big {
				s := codec.Norm[uint8(split)] & 7
				rng = split << s
				value <<= s
				ahead -= int(s)
				if t.counting {
					more[k][ctx][0]++
				}
				break
			}
			rng -= split
			value -= big
			s := codec.Norm[uint8(rng)] & 7
			rng <<= s
			value <<= s
			ahead -= int(s)
			if t.counting {
				more[k][ctx][1]++
			}
		}

		at := pos[c] & 1023
		split := 1 + ((rng-1)*uint32(p[1]))>>8
		big := uint64(split) << 56
		if value < big {
			s := codec.Norm[uint8(split)] & 7
			rng = split << s
			value <<= s
			ahead -= int(s)
			if t.counting {
				tokens[k][ctx][0]++
			}
			cache[at] = 0
			dq = int(t.dequant[plane][1])
			afterZero = true
			continue
		}
		rng -= split
		value -= big
		s := codec.Norm[uint8(rng)] & 7
		rng <<= s
		value <<= s
		ahead -= int(s)
		afterZero = false

		v := 1
		split = 1 + ((rng-1)*uint32(p[2]))>>8
		big = uint64(split) << 56
		if value < big {
			s := codec.Norm[uint8(split)] & 7
			rng = split << s
			value <<= s
			ahead -= int(s)
			cache[at] = 1
			if t.counting {
				tokens[k][ctx][1]++
			}
		} else {
			rng -= split
			value -= big
			s := codec.Norm[uint8(rng)] & 7
			b.Range = rng << s
			b.Value = value << s
			b.Count = ahead - int(s)
			if t.counting {
				tokens[k][ctx][2]++
			}
			v, cache[at] = largeToken(&b, &pareto[p[2]], t.bitDepth)
			value, rng, ahead = b.Value, b.Range, b.Count
		}
		v = v * dq >> half
		dq = int(t.dequant[plane][1])

		// The sign, with a probability of a half and so without a branch: all
		// bits of minus are set if it is negative.
		split = (rng + 1) >> 1
		big = uint64(split) << 56
		_, less := bits.Sub64(value, big, 0)
		minus := less - 1
		v = (v ^ int(minus)) - int(minus)
		value -= big & minus
		split ^= (split ^ (rng - split)) & uint32(minus)
		s = codec.Norm[uint8(split)] & 7
		rng = split << s
		value <<= s
		ahead -= int(s)
		coefs = append(coefs, packCoef(int(at), v))
	}
	b.Value, b.Range, b.Count = value, rng, ahead
	if b.Count < 0 {
		b.Fill()
	}
	t.b, t.out.coefs = b, coefs
	return c
}

// largeToken reads the rest of a token from TWO_TOKEN on, and its extra bits.
// It returns the coefficient and its energy class.
func largeToken(b *codec.BoolDecoder, p *[8]uint8, bitDepth int) (int, uint8) {
	if b.Read(p[0]) == 0 {
		if b.Read(p[1]) == 0 {
			return 2, 2
		}
		return 3 + b.Read(p[2]), 3
	}
	if b.Read(p[3]) == 0 {
		if b.Read(p[4]) == 0 {
			return 5 + b.Read(159), 4
		}
		return 7 + extraBits(b, catProbs[2][:2]), 4
	}
	if b.Read(p[5]) == 0 {
		if b.Read(p[6]) == 0 {
			return 11 + extraBits(b, catProbs[3][:3]), 5
		}
		return 19 + extraBits(b, catProbs[4][:4]), 5
	}
	if b.Read(p[7]) == 0 {
		return 35 + extraBits(b, catProbs[5][:5]), 5
	}
	v := 0
	for i := 8; i < bitDepth; i++ {
		v = 2*v + b.Read(255)
	}
	return 67 + v<<14 + extraBits(b, catProbs[6][:]), 5
}

func extraBits(b *codec.BoolDecoder, probs []uint8) int {
	v := 0
	for _, p := range probs {
		v = 2*v + b.Read(p)
	}
	return v
}
