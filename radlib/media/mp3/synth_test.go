package mp3

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/rand/v2"
)

// synth makes MP3 streams with random content that use every feature of
// the format, and knows what they decode to: expect computes that from the
// formulas of the standard, slowly and in float64.
type synth struct {
	rng     *rand.Rand
	version int
	rate    int // index of the sample rate, 0 to 2
	mono    bool
	joint   bool // random stereo modes, and the same block types in both channels
	noIS    bool // but no intensity stereo
	noMixed bool
	wild    bool // mixed blocks begin and end anywhere, which encoders avoid
	crc     bool
	free    int // payload of all frames for a free format, or 0
	kbit    int // index of the bit rate, or 0 for a random one

	frames []synthFrame
	starts []int  // where frames begin in the output of encode, and its end
	out    []byte // the output of encode
}

type synthFrame struct {
	mode byte // the upper half of the last header byte
	side [2][2]synthGranule
}

// synthGranule is one channel in one granule.
type synthGranule struct {
	channelInfo
	factors [39]int
	bands   int // how many factors there are
	bits    []byte
	x       [granule]int
}

func newSynth(seed uint64, version, rate, frames int) *synth {
	s := &synth{rng: rand.New(rand.NewPCG(seed, 1)), version: version, rate: rate, joint: true}
	s.frames = make([]synthFrame, frames)
	return s
}

func (s *synth) header() header {
	b := []byte{0xff, [4]byte{0, 0xfb, 0xf3, 0xe3}[s.version], 0x10 | byte(s.rate)<<2, 0}
	if s.mono {
		b[3] = 0xc0
	}
	h, _ := parseHeader(b)
	return h
}

// bitWriter collects single bits, one per byte.
type bitWriter struct{ b []byte }

func (w *bitWriter) put(v, n int) {
	for i := n - 1; i >= 0; i-- {
		w.b = append(w.b, byte(v>>i&1))
	}
}

func (w *bitWriter) bytes() []byte {
	out := make([]byte, (len(w.b)+7)/8)
	for i, v := range w.b {
		out[i/8] |= v << (7 - i%8)
	}
	return out
}

// pairBits finds the codes of a table by walking through all of them.
var pairBits = func() (all [32]map[[2]int][2]int) {
	for t := range all {
		start := int(pairStart[t])
		if start == 0 {
			continue
		}
		all[t] = map[[2]int][2]int{}
		codes := pairCodes[start:]
		var walk func(base, width, code, size int)
		walk = func(base, width, code, size int) {
			for i := 0; i < 1<<width; {
				e := int(codes[base+i])
				if e < 0 {
					walk(-(e >> 3), e&7, code<<width|i, size+width)
					i++
					continue
				}
				n := e >> 8
				all[t][[2]int{e & 15, e >> 4 & 15}] = [2]int{(code<<width | i) >> (width - n), size + n}
				i += 1 << (width - n)
			}
		}
		walk(0, 5, 0, 0)
	}
	return all
}()

// fill makes the content of a channel that takes up to budget bits.
func (s *synth) fill(g *synthGranule, h *header, ch, budget int, first *synthGranule, mixed, isRight bool) {
	rng := s.rng
	w := &bitWriter{}
	*g = synthGranule{channelInfo: channelInfo{kind: g.kind}}
	g.long, g.firstShort = 22, 13
	g.mixed = mixed
	g.scale = 1 + rng.IntN(2)
	g.gain = 150 + rng.IntN(35)
	switch {
	case g.kind == 2:
		g.long, g.firstShort = 0, 0
		if g.mixed {
			g.long, g.firstShort = 8, 3
			if s.version != 1 {
				g.long = 6
			}
		}
		g.blockGain = [3]int{rng.IntN(4), rng.IntN(4), rng.IntN(4)}
	case s.version == 1:
		g.preflag = rng.IntN(3) == 0
	}

	// Scale factors.
	var groups [][2]int // number and bits
	if s.version == 1 {
		g.compress = rng.IntN(16)
		sizes := [2][16]int{{0, 0, 0, 0, 3, 1, 1, 1, 2, 2, 2, 3, 3, 3, 4, 4}, {0, 1, 2, 3, 0, 1, 2, 3, 1, 2, 3, 1, 2, 3, 2, 3}}
		a, b := sizes[0][g.compress], sizes[1][g.compress]
		if g.kind == 2 {
			n := 18
			if g.mixed {
				n = 17
			}
			groups = [][2]int{{n, a}, {18, b}}
		} else {
			groups = [][2]int{{6, a}, {5, a}, {5, b}, {5, b}}
			if first != nil && first.kind != 2 {
				g.share = rng.IntN(16)
			}
		}
	} else {
		shape := 0
		if g.kind == 2 {
			shape = 1
			if g.mixed {
				shape = 2
			}
		}
		var size [4]int
		var row int
		n := rng.IntN(3)
		if isRight {
			switch n {
			case 0:
				size = [4]int{rng.IntN(5), rng.IntN(6), rng.IntN(6)}
				g.compress = size[0]*36 + size[1]*6 + size[2]
			case 1:
				size = [4]int{rng.IntN(4), rng.IntN(4), rng.IntN(4)}
				g.compress = 180 + size[0]*16 + size[1]*4 + size[2]
			case 2:
				size = [4]int{rng.IntN(4), rng.IntN(3)}
				g.compress = 244 + size[0]*3 + size[1]
			}
			g.compress = g.compress*2 + rng.IntN(2)
			row = 3 + n
		} else {
			switch n {
			case 0:
				size = [4]int{rng.IntN(5), rng.IntN(5), rng.IntN(4), rng.IntN(4)}
				g.compress = size[0]*80 + size[1]*16 + size[2]*4 + size[3]
			case 1:
				size = [4]int{rng.IntN(5), rng.IntN(5), rng.IntN(4)}
				g.compress = 400 + size[0]*20 + size[1]*4 + size[2]
			case 2:
				size = [4]int{rng.IntN(4), rng.IntN(3)}
				g.compress = 500 + size[0]*3 + size[1]
				g.preflag = true
			}
			row = n
		}
		for i, n := range groups2[row][shape] {
			groups = append(groups, [2]int{int(n), size[i]})
		}
	}
	for i, group := range groups {
		for range group[0] {
			v := rng.IntN(1 << group[1])
			if g.share>>(3-i)&1 == 1 {
				v = first.factors[g.bands]
			} else {
				w.put(v, group[1])
			}
			g.factors[g.bands] = v
			g.bands++
		}
	}

	// The spectrum.
	long := &longBands[h.bands]
	g.region = [2]int{int(long[8]), granule}
	g.table = [3]int{s.table(), s.table(), 0}
	if g.kind == 2 {
		g.region[0] = 36
		if h.bands == bands8000 {
			g.region[0] = 72
		}
	} else if g.kind == 0 {
		g.table[2] = s.table()
		r0 := rng.IntN(16)
		r1 := rng.IntN(8)
		g.region = [2]int{int(long[min(r0+1, 22)]), int(long[min(r0+r1+2, 22)])}
		g.blockGain = [3]int{r0, r1, 0} // kept here for encode
	}
	pairs := rng.IntN(granule/2 + 1)
	if isRight && rng.IntN(3) > 0 {
		pairs = rng.IntN(100) // leave room for intensity bands
	}
	for ; g.pairs < pairs; g.pairs++ {
		t := g.table[2]
		if 2*g.pairs < g.region[0] {
			t = g.table[0]
		} else if 2*g.pairs < g.region[1] {
			t = g.table[1]
		}
		if len(w.b)+50 > budget {
			break
		}
		codes := pairBits[t]
		if codes == nil {
			continue
		}
		top := 1
		for codes[[2]int{top, 0}][1] > 0 {
			top++
		}
		var v [2]int
		for i := range v {
			v[i] = int(float64(top) * math.Pow(rng.Float64(), 3))
		}
		code := codes[v]
		w.put(code[0], code[1])
		for i, a := range v {
			if a == 15 && linBits[t] > 0 {
				more := rng.IntN(1 << min(linBits[t], 5))
				w.put(more, int(linBits[t]))
				a += more
			}
			if a != 0 {
				sign := rng.IntN(2)
				w.put(sign, 1)
				a -= 2 * a * sign
			}
			g.x[2*g.pairs+i] = a
		}
	}
	g.quadTable = rng.IntN(2)
	for n, more := 2*g.pairs, rng.IntN(60); more > 0 && n+4 <= granule && len(w.b)+10 <= budget; n, more = n+4, more-1 {
		if isRight {
			break
		}
		v := rng.IntN(16)
		if g.quadTable == 1 {
			w.put(15-v, 4)
		} else {
			w.put(int(quadCodes[v].code), int(quadCodes[v].size))
		}
		for i := range 4 {
			if v>>(3-i)&1 == 1 {
				sign := rng.IntN(2)
				w.put(sign, 1)
				g.x[n+i] = 1 - 2*sign
			}
		}
	}
	g.length = len(w.b)
	g.bits = w.b
}

func (s *synth) table() int {
	for {
		if t := s.rng.IntN(32); t != 4 && t != 14 {
			return t
		}
	}
}

// encode fills the frames and returns the file.
func (s *synth) encode() []byte {
	h := s.header()
	channels, granules, back, scale := 2, 2, 511, 4
	if s.mono {
		channels = 1
	}
	if s.version != 1 {
		granules, back, scale = 1, 255, 9
	}
	head := h.mainOffset
	if s.crc {
		head += 2
	}
	var payload []byte // of all frames
	var heads [][]byte
	var sizes []int
	free := 0 // where in payload the next main data may begin
	s.starts = nil
	kinds, mixed := [2]int{}, [2]bool{}
	for f := range s.frames {
		fr := &s.frames[f]
		fr.mode = 0
		if s.mono {
			fr.mode = 0xc0
		} else if s.joint {
			fr.mode = 0x40 | byte(s.rng.IntN(4))<<4
			if s.noIS {
				fr.mode &^= 0x10
			}
		}
		intensity := fr.mode&0xd0 == 0x50
		// The frame size.
		br, pad, size := 0, s.rng.IntN(2), s.free
		if s.free == 0 {
			br = s.kbit
			if br == 0 {
				br = 1 + s.rng.IntN(14)
			}
			size = h.samples/8*1000*bitRates[min(s.version-1, 1)][2][br]/h.rate - head
		}
		size += pad
		at := len(payload)
		free = max(free, at-back)
		if s.rng.IntN(5) == 0 {
			free = at
		}
		budget := (at + size - free) * 8 / (granules * channels)
		var main []byte
		for g := range granules {
			for ch := range channels {
				c := &fr.side[g][ch]
				c.channelInfo = channelInfo{}
				if ch == 0 || !s.joint {
					// Any order but those a real encoder uses now and then.
					next := [4][]int{{0, 0, 1}, {2}, {2, 3}, {0, 1}}[kinds[ch]]
					kinds[ch] = next[s.rng.IntN(len(next))]
					if kinds[ch] <= 1 || s.wild {
						mixed[ch] = kinds[ch] > 0 && s.rng.IntN(2) == 0 && !s.noMixed
					}
				} else {
					kinds[1], mixed[1] = kinds[0], mixed[0]
				}
				c.kind = kinds[ch]
				var first *synthGranule
				if g == 1 {
					first = &fr.side[0][ch]
				}
				for {
					s.fill(c, &h, ch, min(budget, 4095), first, mixed[ch], intensity && ch == 1)
					if c.length <= min(budget, 4095) {
						break
					}
				}
				main = append(main, c.bits...)
			}
		}
		// Side information.
		w := &bitWriter{}
		if s.version == 1 {
			w.put(at-free, 9)
			w.put(0, 7-2*channels)
			for ch := range channels {
				w.put(fr.side[1][ch].share, 4)
			}
		} else {
			w.put(at-free, 8)
			w.put(0, channels)
		}
		for g := range granules {
			for ch := range channels {
				c := &fr.side[g][ch]
				w.put(c.length, 12)
				w.put(c.pairs, 9)
				w.put(c.gain, 8)
				w.put(c.compress, scale)
				if c.kind == 0 {
					w.put(0, 1)
					w.put(c.table[0], 5)
					w.put(c.table[1], 5)
					w.put(c.table[2], 5)
					w.put(c.blockGain[0], 4)
					w.put(c.blockGain[1], 3)
				} else {
					w.put(1, 1)
					w.put(c.kind, 2)
					mixed := 0
					if c.mixed {
						mixed = 1
					}
					w.put(mixed, 1)
					w.put(c.table[0], 5)
					w.put(c.table[1], 5)
					w.put(c.blockGain[0], 3)
					w.put(c.blockGain[1], 3)
					w.put(c.blockGain[2], 3)
				}
				if s.version == 1 {
					preflag := 0
					if c.preflag {
						preflag = 1
					}
					w.put(preflag, 1)
				}
				w.put(c.scale-1, 1)
				w.put(c.quadTable, 1)
			}
		}
		hd := []byte{0xff, [4]byte{0, 0xfb, 0xf3, 0xe3}[s.version], byte(br)<<4 | byte(s.rate)<<2 | byte(pad)<<1, fr.mode}
		side := w.bytes()
		if s.crc {
			hd[1]--
			crc := crc16(crc16(0xffff, hd[2:]), side)
			hd = binary.BigEndian.AppendUint16(hd, crc)
		}
		heads = append(heads, append(hd, side...))
		sizes = append(sizes, size)
		payload = append(payload, make([]byte, size)...)
		b := (&bitWriter{main}).bytes()
		copy(payload[free:], b)
		free += len(b)
	}
	var out []byte
	for i, hd := range heads {
		s.starts = append(s.starts, len(out))
		out = append(out, hd...)
		out = append(out, payload[:sizes[i]]...)
		payload = payload[sizes[i]:]
	}
	s.starts = append(s.starts, len(out))
	s.out = bytes.Clone(out)
	return out
}

// expect returns the samples, interleaved, by the formulas of 11172-3
// section 2.4.3 and 13818-3 section 2.4.3.
func (s *synth) expect() []float64 {
	h := s.header()
	channels, granules := 2, 2
	if s.mono {
		channels = 1
	}
	if s.version != 1 {
		granules = 1
	}
	out := make([]float64, 0, len(s.frames)*granules*granule*channels)
	var overlap [2][32][18]float64
	var v [2][1024]float64
	for f := range s.frames {
		fr := &s.frames[f]
		is, ms := fr.mode&0xd0 == 0x50, fr.mode&0xe0 == 0x60
		for g := range granules {
			var x [2][granule]float64
			for ch := range channels {
				c := &fr.side[g][ch]
				bandsOf(&h, c, func(k, w, from, to int) {
					sf := float64(c.factors[k])
					if c.kind != 2 && c.preflag {
						sf += float64(preemphasis[k])
					}
					e := float64(c.gain-210)/4 - 0.5*float64(c.scale)*sf
					if w >= 0 {
						e -= 2 * float64(c.blockGain[w])
					}
					for i := from; i < to; i++ {
						a := float64(c.x[i])
						x[ch][i] = math.Copysign(math.Pow(math.Abs(a), 4./3), a) * math.Exp2(e)
					}
				})
			}
			if is || ms {
				s.stereo(&h, fr, g, &x, is, ms)
			}
			start := len(out)
			out = append(out, make([]float64, channels*granule)...)
			for ch := range channels {
				c := &fr.side[g][ch]
				sub := hybrid(&h, c, &x[ch], &overlap[ch])
				for t := range 18 {
					copy(v[ch][64:], v[ch][:960])
					for i := range 64 {
						v[ch][i] = 0
						for k := range 32 {
							v[ch][i] += cosines[(16+i)*(2*k+1)&127] * sub[k][t]
						}
					}
					for j := range 32 {
						sum := 0.0
						for i := range 16 {
							u := v[ch][i/2*128+j]
							if i&1 == 1 {
								u = v[ch][i/2*128+96+j]
							}
							d := float64(window[min(j+32*i, 512-j-32*i)]) / 65536
							if i&2 != 0 {
								d = -d
							}
							sum += u * d
						}
						out[start+(32*t+j)*channels+ch] = sum
					}
				}
			}
		}
	}
	return out
}

// cosines holds cos(i*pi/64).
var cosines = func() (c [128]float64) {
	for i := range c {
		c[i] = math.Cos(float64(i) * math.Pi / 64)
	}
	return c
}()

// bandsOf calls f for each scale factor band with its number, its window
// or -1, and its lines.
func bandsOf(h *header, c *synthGranule, f func(k, w, from, to int)) {
	k := 0
	for ; k < c.long; k++ {
		f(k, -1, int(longBands[h.bands][k]), int(longBands[h.bands][k+1]))
	}
	if c.kind == 2 {
		short := &shortBands[h.bands]
		for sfb := c.firstShort; sfb < 13; sfb++ {
			n := int(short[sfb+1] - short[sfb])
			for w := range 3 {
				from := 3*int(short[sfb]) + w*n
				f(k, w, from, from+n)
				k++
			}
		}
	}
}

func (s *synth) stereo(h *header, fr *synthFrame, g int, x *[2][granule]float64, is, ms bool) {
	r := &fr.side[g][1]
	// The highest band of the right channel that is not zero, for each
	// window, and last for the long bands, to which all windows count.
	last := [4]int{-1, -1, -1, -1}
	places := r.factors
	legal := [39]bool{}
	n := 0
	bandsOf(h, r, func(k, w, from, to int) {
		n = k + 1
		for _, v := range x[1][from:to] {
			if v != 0 && w < 0 {
				last = [4]int{k, k, k, k}
			} else if v != 0 {
				last[w], last[3] = k, k
			}
		}
		legal[k] = s.version != 1 || places[k] < 7
	})
	if s.version != 1 {
		// The largest value that the bits of a factor can hold is illegal.
		row, v, sizes := 3, r.compress>>1, [4]int{}
		switch {
		case v < 180:
			sizes = [4]int{v / 36, v / 6 % 6, v % 6}
		case v < 244:
			row, sizes = 4, [4]int{(v - 180) / 16, (v - 180) / 4 % 4, (v - 180) % 4}
		default:
			row, sizes = 5, [4]int{(v - 244) / 3, (v - 244) % 3}
		}
		shape := 0
		if r.kind == 2 {
			shape = 1
			if r.mixed {
				shape = 2
			}
		}
		k := 0
		for i, count := range groups2[row][shape] {
			for range count {
				legal[k] = sizes[i] == 0 || places[k] != 1<<sizes[i]-1
				k++
			}
		}
	}
	bandsOf(h, r, func(k, w, from, to int) {
		p, ok := places[k], legal[k]
		if w < 0 {
			w = 3
		}
		if step := 3; k >= n-step && r.kind == 2 || k == n-1 {
			if r.kind != 2 {
				step = 1
			}
			p, ok = places[k-step], legal[k-step]
			if s.version != 1 && last[w] >= k-step {
				p, ok = 0, true
			}
		}
		for i := from; i < to; i++ {
			a, b := x[0][i], x[1][i]
			switch {
			case is && k > last[w] && ok && s.version == 1:
				if p == 6 {
					x[0][i], x[1][i] = a, 0
				} else {
					t := math.Tan(float64(p) * math.Pi / 12)
					x[0][i], x[1][i] = a*t/(1+t), a/(1+t)
				}
			case is && k > last[w] && ok:
				fall := math.Pow(2, -float64((p+1)/2)/4*float64(1+r.compress&1))
				if x[0][i], x[1][i] = a, a*fall; p%2 == 1 {
					x[0][i], x[1][i] = a*fall, a
				}
			case ms:
				x[0][i], x[1][i] = (a+b)/math.Sqrt2, (a-b)/math.Sqrt2
			}
		}
	})
}

// hybrid returns 18 samples for each subband.
func hybrid(h *header, c *synthGranule, x *[granule]float64, overlap *[32][18]float64) (sub [32][18]float64) {
	low := 0 // subbands with the normal window
	if c.mixed {
		low = 2
		if h.bands == bands8000 {
			low = 4
		}
	}
	if c.kind == 2 {
		in := *x
		bandsOf(h, c, func(k, w, from, to int) {
			if w >= 0 {
				for i := range to - from {
					x[from-w*(to-from)+3*i+w] = in[from+i]
				}
			}
		})
	}
	for sb := 1; sb < 32 && (c.kind != 2 || sb < low); sb++ {
		for i, ci := range [8]float64{-0.6, -0.535, -0.33, -0.185, -0.095, -0.041, -0.0142, -0.0037} {
			cs, ca := 1/math.Sqrt(1+ci*ci), ci/math.Sqrt(1+ci*ci)
			a, b := x[18*sb-1-i], x[18*sb+i]
			x[18*sb-1-i], x[18*sb+i] = a*cs-b*ca, b*cs+a*ca
		}
	}
	for sb := range 32 {
		in := x[18*sb:][:18]
		var out [36]float64
		if c.kind == 2 && sb >= low {
			for w := range 3 {
				for i := range 12 {
					sum := 0.0
					for k := range 6 {
						sum += in[3*k+w] * math.Cos(math.Pi/24*float64((2*i+7)*(2*k+1)))
					}
					out[6+6*w+i] += sum * math.Sin(math.Pi/12*(float64(i)+0.5))
				}
			}
		} else {
			for i := range 36 {
				sum := 0.0
				for k := range 18 {
					sum += in[k] * math.Cos(math.Pi/72*float64((2*i+19)*(2*k+1)))
				}
				at, kind := i, c.kind
				if sb < low {
					kind = 0
				}
				if kind == 3 {
					at = 35 - i
				}
				win := math.Sin(math.Pi / 36 * (float64(i) + 0.5))
				if kind != 0 && at >= 18 {
					win = [3]float64{1, math.Sin(math.Pi / 12 * (float64(at-18) + 0.5)), 0}[(at-18)/6]
				}
				out[i] = sum * win
			}
		}
		for i := range 18 {
			sub[sb][i] = out[i] + overlap[sb][i]
			overlap[sb][i] = out[18+i]
			if sb&1 == 1 && i&1 == 1 {
				sub[sb][i] = -sub[sb][i]
			}
		}
	}
	return sub
}
