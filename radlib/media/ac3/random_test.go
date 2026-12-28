package ac3

import (
	"bytes"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// writer makes frames with random settings and values. It runs the decoder
// along with it to know what the bit allocation is, so what it proves is that
// another decoder understands the same.
type writer struct {
	*rand.Rand
	b    []byte
	n    int // bits
	f    frame
	m    mantissas
	loud int // the coarse signal-to-noise ratio
	// Values of the hybrid transform have no bits, or would have none in a
	// later block. FFmpeg makes noise of the first and nothing of the others,
	// whatever the flags say. And its table E.3.4 (quantizer 4) lacks the first
	// row of the specification's, so all others are off by one.
	noise bool

	enhanced, extension, hybrid, coupling bool
	blocks, mode, rate                    int
	lfe                                   bool
	kind, channels, id                    int  // of a dependent frame
	own                                   bool // enhanced coupling, which FFmpeg doesn't have
}

func (w *writer) put(v, n int) {
	for i := n - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[w.n/8] |= byte(v>>i&1) << (7 - w.n%8)
		w.n++
	}
}

// any writes a random number.
func (w *writer) any(n int) int { return w.upTo(1<<n-1, n) }

func (w *writer) upTo(most, n int) int {
	v := w.IntN(most + 1)
	w.put(v, n)
	return v
}

func (w *writer) flag(chance float64) bool {
	on := w.Float64() < chance
	if on {
		w.put(1, 1)
	} else {
		w.put(0, 1)
	}
	return on
}

// maybe writes n random bits behind a flag, or only the flag.
func (w *writer) maybe(n int) {
	if w.flag(0.3) {
		w.any(n)
	}
}

const (
	randomSize = 4096 // of an E-AC-3 frame
	randomCode = 36   // 640 kbit/s
)

// frame returns the next frame.
func (w *writer) frame(t *testing.T) []byte {
	for w.loud = 14 + w.IntN(20); ; w.loud -= 3 {
		if w.hybrid && !w.own {
			w.loud = 20 + w.IntN(24)
		}
		w.b, w.n, w.noise = nil, 0, false
		w.header()
		h, err := parseHeader(append(w.b, make([]byte, 4096)...))
		if err != nil {
			t.Fatal(err)
		}
		if h.at != w.n && !w.enhanced {
			t.Fatalf("the header ends at %d, not %d", h.at, w.n)
		}
		if w.write(t, &h) {
			b := append(w.b, make([]byte, h.size-len(w.b))...)
			seal(b)
			return b
		}
	}
}

func (w *writer) header() {
	w.put(0x0b77, 16)
	dual := w.mode == 0
	if !w.enhanced {
		w.put(0, 16)
		w.put(w.rate, 2)
		w.put(randomCode, 6)
		w.put(8, 5)
		w.put(0, 3)
		w.put(w.mode, 3)
		if w.mode&1 != 0 && w.mode != 1 {
			w.any(2)
		}
		if w.mode&4 != 0 {
			w.any(2)
		}
		if w.mode == 2 {
			w.any(2)
		}
		w.put(b2i(w.lfe), 1)
		for range 1 + b2i(dual) {
			w.put(27, 5)
			w.maybe(8)
			w.maybe(8)
			w.maybe(7)
		}
		w.any(2)
		w.maybe(14)
		w.maybe(14)
		w.additional()
		return
	}
	w.put(w.kind, 2)
	w.put(w.id, 3)
	w.put(randomSize/2-1, 11)
	if w.rate >= 3 {
		w.put(3, 2)
		w.put(w.rate-3, 2)
	} else {
		w.put(w.rate, 2)
		w.put(map[int]int{1: 0, 2: 1, 3: 2, 6: 3}[w.blocks], 2)
	}
	w.put(w.mode, 3)
	w.put(b2i(w.lfe), 1)
	w.put(16, 5)
	for range 1 + b2i(dual) {
		w.put(27, 5)
		w.maybe(8)
	}
	if w.kind == dependent {
		if w.flag(b2f(w.channels != 0)) {
			w.put(w.channels, 16)
		}
	}
	if w.flag(0.5) {
		w.mixing()
	}
	if w.flag(0.5) {
		w.any(5)
		if w.mode == 2 {
			w.any(4)
		}
		if w.mode >= 6 {
			w.any(2)
		}
		w.maybe(8)
		if dual {
			w.maybe(8)
		}
		if w.rate < 3 {
			w.any(1)
		}
	}
	if w.kind == independent && w.blocks != 6 {
		w.any(1)
	}
	w.additional()
}

func (w *writer) mixing() {
	if w.mode > 2 {
		w.any(2)
	}
	if w.mode&1 != 0 && w.mode > 2 {
		w.any(6)
	}
	if w.mode&4 != 0 {
		w.any(6)
	}
	if w.lfe {
		w.maybe(5)
	}
	if w.kind != independent {
		return
	}
	w.maybe(6)
	if w.mode == 0 {
		w.maybe(6)
	}
	w.maybe(6)
	switch w.any(2) {
	case 1:
		w.any(5)
	case 2:
		w.any(12)
	case 3:
		n := w.any(5)
		for range n + 2 {
			w.put(0, 8)
		}
	}
	if w.mode < 2 {
		w.maybe(14)
		if w.mode == 0 {
			w.maybe(14)
		}
	}
	if w.flag(0.5) {
		if w.blocks == 1 {
			w.any(5)
		} else {
			for range w.blocks {
				w.maybe(5)
			}
		}
	}
}

func (w *writer) additional() {
	if w.flag(0.2) {
		n := w.any(6) + 1
		for range n {
			w.any(8)
		}
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func b2f(b bool) float64 { return float64(b2i(b)) }

// write writes the blocks. It reports whether they fit.
func (w *writer) write(t *testing.T, h *header) bool {
	f := &w.f
	f.m = &w.m
	full, coded := h.full, h.coded()
	each := func(do func(ch int)) {
		for ch := range full {
			do(ch)
		}
	}
	// What the whole frame has.
	var strategies [maxBlocks][coupling + 1]int
	var coupled, newCoupling [maxBlocks]bool
	switches, dithers, model, fast, deltas, skips := true, true, true, true, true, true
	offsets := -1
	if w.enhanced {
		eachBlock, hybrid := true, false
		if h.blocks == 6 {
			eachBlock, hybrid = w.flag(0.5), w.flag(b2f(w.hybrid))
		}
		// FFmpeg reads the ratios of the blocks in another way than the syntax
		// has them, so only the tests without it have those.
		if offsets = 0; w.own {
			offsets = w.IntN(3)
		}
		w.put(offsets, 2)
		transients := w.flag(0.2)
		switches = w.flag(0.5)
		w.put(1, 1)
		model, fast, deltas, skips = w.flag(0.5), w.flag(0.5), w.flag(0.5), w.flag(0.5)
		attenuate := w.flag(0.5)
		couplings := 0
		if h.mode > 1 {
			for b := range h.blocks {
				newCoupling[b] = b == 0 || w.flag(b2f(!hybrid)*0.3)
				if newCoupling[b] {
					// FFmpeg has no default for the fast gain of coupling that
					// starts later.
					coupled[b] = w.flag(b2f(w.coupling && (b == 0 || fast && deltas || coupled[0])) * 0.8)
				} else {
					coupled[b] = coupled[b-1]
				}
				couplings += b2i(coupled[b])
			}
		}
		if eachBlock {
			for b := range h.blocks {
				pick := func(ch int) {
					s := w.IntN(4)
					if hybrid {
						s = 0
					}
					if s == 0 && (b == 0 || newCoupling[b]) {
						s = 1 + w.IntN(3)
					}
					w.put(s, 2)
					strategies[b][ch] = s
				}
				if coupled[b] {
					pick(coupling)
				}
				each(pick)
			}
		} else {
			pick := func(ch int) {
			again:
				v := w.IntN(32)
				if hybrid && w.IntN(2) == 0 {
					v = 0
				}
				for b, s := range frameStrategies[v] {
					if newCoupling[b] && s == 0 {
						goto again
					}
				}
				w.put(v, 5)
				for b, s := range frameStrategies[v] {
					strategies[b][ch] = int(s)
				}
			}
			if couplings > 0 {
				pick(coupling)
			}
			each(pick)
		}
		if h.lfe {
			for b := range h.blocks {
				strategies[b][full] = b2i(w.flag(b2f(b == 0) + b2f(!hybrid)*0.3))
			}
		}
		if h.kind == independent && (h.blocks == 6 || w.flag(0.5)) {
			each(func(int) { w.any(5) })
		}
		if hybrid {
			once := func(ch int) bool {
				n := 0
				for b := range 6 {
					n += b2i(strategies[b][ch] != 0 || ch == coupling && newCoupling[b])
				}
				return n == 1
			}
			if couplings == 6 && once(coupling) {
				w.any(1)
			}
			for ch := range coded {
				if once(ch) {
					w.flag(0.8)
				}
			}
		}
		if offsets == 0 {
			w.put(w.loud, 6)
			w.any(4)
		}
		if transients {
			each(func(int) { w.put(0, 1) })
		}
		if attenuate {
			each(func(int) { w.maybe(5) })
		}
		if h.blocks > 1 {
			if w.flag(0.2) {
				for range h.blocks - 1 {
					w.any(4 + 11)
				}
			}
		}
	}
	// begin and block of the decoder follow.
	run := func(do func() error) {
		f.r.b = append(append([]byte{}, w.b...), make([]byte, 1024)...)
		f.r.end = 8 * len(w.b)
		if err := do(); err != nil {
			t.Fatalf("%v at bit %d of %d", err, f.r.pos, w.n)
		}
		if f.r.pos != w.n {
			t.Fatalf("the decoder is at bit %d, the writer at %d", f.r.pos, w.n)
		}
	}
	run(func() error {
		return f.begin(append(w.b, make([]byte, 1024)...), h)
	})
	var level [coupling + 1]int // what the exponents stay near to
	for ch := range level {
		level[ch] = 6 + w.IntN(8)
	}
	var (
		ext        bool
		extBegin   int
		extBands   int
		extDefault bool
		inExt      [maxFull]bool
		extTold    [maxFull]bool
		joinExt    = defaultSpectral
		cpl        bool
		own        bool
		phases     bool
		start      int // of the coupling channel
		end        int
		bands      int
		inCpl      [maxFull]bool
		cplTold    [maxFull]bool
		leakTold   bool
		joined     = [2][22]bool{defaultCoupling, defaultEnhanced}
		width      [maxFull]int
		delta      [coupling + 1]bool
		fastTold   bool
		cplNoise   bool // it has its ratio
		cplDelta   bool
		reach      int // bands from the start of the coupling channel that are changed
	)
	join := func(from, to int, j *[22]bool) {
		for i := from; i < to; i++ {
			j[i] = w.flag(0.5)
		}
	}
	count := func(first, last int, j *[22]bool) int {
		n := 1
		for i := first + 1; i < last; i++ {
			n += b2i(!j[i])
		}
		return n
	}
	exponents := func(ch, groups, size int, at int) {
		for range groups {
			g := 0
			for range 3 {
				d := w.IntN(5) - 2
				if at > level[ch]+3 {
					d = -w.IntN(3)
				} else if at < level[ch]-3 {
					d = w.IntN(3)
				}
				at += d
				g = 5*g + d + 2
			}
			w.put(g, 7)
		}
	}
	for b := range h.blocks {
		if switches {
			each(func(int) { w.flag(0.2) })
		}
		if dithers {
			each(func(int) { w.put(0, 1) })
		}
		for range 1 + b2i(h.mode == 0) {
			if w.flag(0.3) {
				w.put((w.IntN(96)-64)&255, 8)
			}
		}
		extNew := false
		// Extension can only change with new exponents and coupling.
		fresh := !coupled[b] || newCoupling[b]
		for ch := range full {
			fresh = fresh && strategies[b][ch] != 0
		}
		if w.enhanced && (b == 0 || w.flag(b2f(fresh)*0.4)) {
			ext = w.flag(b2f(w.extension) * 0.8)
			extNew = true
			extDefault = extDefault || b == 0 && ext
			if ext {
				each(func(ch int) { inExt[ch] = h.mode == 1 || w.flag(0.7) })
				from, first, last := w.IntN(4), w.IntN(6), w.IntN(6)
				extBegin = first + 2
				if first >= 6 {
					extBegin = 2*first - 3
				}
				if extBegin <= from {
					from = 1
				}
				extEnd := func() int {
					if last < 3 {
						return last + 5
					}
					return 2*last + 3
				}
				if extEnd() <= extBegin {
					last = 5
				}
				w.put(from, 2)
				w.put(first, 3)
				w.put(last, 3)
				if w.flag(0.5 + b2f(b > 0 && !extDefault)) { // like in coupling
					join(extBegin+1, extEnd(), &joinExt)
				}
				extBands = count(extBegin, extEnd(), &joinExt)
			} else {
				inExt, extTold = [maxFull]bool{}, [maxFull]bool{}
			}
		}
		if ext {
			each(func(ch int) {
				if !inExt[ch] {
					extTold[ch] = false
					return
				}
				if !extTold[ch] || w.flag(0.4+b2f(extNew)) {
					extTold[ch] = true
					w.put(31, 5) // no noise, up to part 13
					w.any(2)
					for range extBands {
						w.put(4+w.IntN(12), 4)
						w.any(2)
					}
				}
			})
		}
		news := newCoupling[b]
		if !w.enhanced {
			if news = w.flag(b2f(b == 0) + 0.2); news {
				coupled[b] = w.flag(b2f(w.coupling && h.mode > 1) * 0.8)
			} else {
				coupled[b] = cpl
			}
		}
		changed := false // the coupling channel needs exponents
		if news && coupled[b] {
			changed = true
			cpl, own = true, false
			if w.enhanced {
				own = w.flag(b2f(w.own) * 0.6)
			}
			if h.mode == 2 && w.enhanced {
				inCpl[0], inCpl[1] = true, true
			} else {
				left := 2 // at least
				each(func(ch int) {
					inCpl[ch] = w.flag(0.6 + b2f(full-ch <= left))
					left -= b2i(inCpl[ch])
				})
			}
			if !own {
				phases = h.mode == 2 && w.flag(0.5)
				last := 3 + w.IntN(16)
				if ext {
					last = extBegin - 1
				}
				first := w.IntN(min(last, 16))
				if int(bandOf[37+12*first])+reach > 50 {
					first = 0
				}
				w.put(first, 4)
				if !ext {
					w.put(last-3, 4)
				}
				// FFmpeg only has the default in the first block.
				if !w.enhanced || w.flag(0.5+b2f(b > 0 && !coupled[0])) {
					join(first+1, last, &joined[0])
				}
				start, end, bands = 37+12*first, 37+12*last, count(first, last, &joined[0])
			} else {
				last := 7 + w.IntN(16)
				if ext {
					last = extBegin + 3
				}
				code := w.IntN(8)
				first := code + 2
				if code < 3 {
					first = 2 * code
				}
				if first >= last || int(bandOf[enhancedStart(first)])+reach > 50 {
					code, first = 0, 0
				}
				w.put(code, 4)
				if !ext {
					w.put(last-7, 4)
				}
				if w.flag(0.5) {
					join(max(9, first+1), last, &joined[1])
				}
				start, end, bands = enhancedStart(first), enhancedStart(last), count(first, last, &joined[1])
			}
		} else if news {
			cpl, own, phases, leakTold, cplDelta = false, false, false, false, false
			inCpl, cplTold = [maxFull]bool{}, [maxFull]bool{}
		}
		if cpl && !own {
			told := false
			each(func(ch int) {
				if !inCpl[ch] {
					cplTold[ch] = false
					return
				}
				put := true
				if cplTold[ch] || !w.enhanced {
					p := 0.3 + b2f(!cplTold[ch])
					if news || phases && ch == 1 && told { // FFmpeg keeps the signs in the gains
						p = 1
					} else if phases && ch == 1 {
						p = 0
					}
					put = w.flag(p)
				}
				cplTold[ch] = true
				if put {
					told = true
					w.any(2)
					for range bands {
						w.put(2+w.IntN(14), 4)
						w.any(4)
					}
				}
			})
			if phases && told {
				for range bands {
					w.any(1)
				}
			}
		} else if cpl {
			w.any(1)
			first := true
			each(func(ch int) {
				if !inCpl[ch] {
					cplTold[ch] = false
					return
				}
				gains, more := true, !first
				if cplTold[ch] {
					gains = w.flag(0.4)
					more = !first && w.flag(0.4)
				}
				cplTold[ch] = true
				if gains {
					for range bands {
						w.any(5)
					}
				}
				if more {
					for range bands - 1 {
						w.any(9)
					}
				}
				if !first {
					w.any(1)
				}
				first = false
			})
		}
		if h.mode == 2 && (w.enhanced && b == 0 || w.flag(0.3+b2f(b == 0 || news || extNew))) {
			n := 4
			if cpl {
				n = 0
				for _, at := range []int{13, 25, 37, 61} {
					n += b2i(start > at)
				}
			} else if ext && extBegin < 4 {
				n = 3
			}
			w.any(n)
		}
		s := &strategies[b]
		if !w.enhanced {
			pick := func(ch int) {
				s[ch] = w.IntN(4)
				if s[ch] == 0 && (b == 0 || ch == coupling && changed || ch != coupling && news) {
					s[ch] = 1 + w.IntN(3)
				}
				w.put(s[ch], 2)
			}
			if s[coupling] = 0; cpl {
				pick(coupling)
			}
			each(pick)
			if h.lfe {
				s[full] = b2i(w.flag(0.3 + b2f(b == 0)))
			}
		}
		each(func(ch int) {
			if s[ch] != 0 && !inCpl[ch] && !inExt[ch] {
				width[ch] = 37 + 3*(w.upTo(60, 6)+12)
			}
		})
		if cpl && s[coupling] != 0 {
			size := 1 << (s[coupling] - 1)
			w.put(level[coupling]/2, 4)
			exponents(coupling, (end-start)/3/size, size, level[coupling]/2*2)
		}
		for ch := range coded {
			if s[ch] == 0 {
				continue
			}
			to := width[min(ch, 4)]
			switch {
			case ch == full:
				to = 7
			case inCpl[ch]:
				to = start
			case inExt[ch]:
				to = 25 + 12*extBegin
			}
			size := 1 << (s[ch] - 1)
			w.put(level[ch], 4)
			exponents(ch, (to-1+3*(size-1))/(3*size), size, level[ch])
			if ch < full {
				w.any(2)
			}
		}
		if model && w.flag(0.3+b2f(b == 0)) {
			w.any(11)
		}
		if !w.enhanced {
			if w.flag(0.3 + b2f(b == 0 || cpl && !cplNoise)) {
				w.put(w.loud, 6)
				if cplNoise = cpl; cpl {
					w.any(7)
				}
				for range coded {
					w.any(7)
				}
			}
		} else {
			if offsets > 0 && (b == 0 || w.flag(0.3+b2f(cpl && !cplNoise))) {
				cplNoise = cpl
				w.put(w.loud, 6)
				if offsets == 1 {
					w.any(4)
				} else {
					for range coded + b2i(cpl) {
						w.any(4)
					}
				}
			}
			// The syntax has the default without new codes, FFmpeg the last
			// ones. So there are always new ones after the first.
			if fast && w.flag(0.4+b2f(fastTold || cpl && !coupled[0])) {
				fastTold = true
				for range coded + b2i(cpl) {
					w.any(3)
				}
			}
			if h.kind == independent {
				w.maybe(10)
			}
		}
		if cpl {
			put := true
			if leakTold || !w.enhanced {
				put = w.flag(0.3 + b2f(!leakTold))
			}
			leakTold = true
			if put {
				w.any(6)
			}
		}
		// FFmpeg keeps those of coupling from the frame before when it starts
		// later in the frame.
		if deltas && w.flag(0.3+b2f(cpl && !cplDelta)) {
			cplDelta = cpl
			var how []int
			for ch := range full + b2i(cpl) {
				if cpl {
					ch = (ch + coupling) % (coupling + 1) // it comes first
				}
				v := 1 + w.IntN(2)
				if delta[ch] && !(ch == coupling && changed) {
					v = w.IntN(3) // the ones before can only be used again when there are any
				}
				delta[ch] = v != 2
				w.put(v, 2)
				how = append(how, v)
			}
			for i, v := range how {
				if v != 1 {
					continue
				}
				if cpl && i == 0 && bandOf[start] > 25 {
					w.put(0, 3)
					w.put(0, 5)
					reach = w.upTo(49-int(bandOf[start]), 4)
					w.any(3)
					continue
				}
				n := w.upTo(1, 3)
				at := 0
				for range n + 1 {
					at += w.upTo(7, 5)
					at += w.upTo(5, 4)
					w.any(3)
				}
				if cpl && i == 0 {
					reach = at
				}
			}
		}
		if skips && w.flag(0.2) {
			n := w.upTo(9, 9)
			for range n {
				w.any(8)
			}
		}
		run(func() error { return f.block(b) })
		w.values(b, cpl, inCpl)
		run(func() error { f.readMantissas(b); return nil })
		if w.n > 8*h.size-32 || w.noise && !w.own {
			return false
		}
	}
	return true
}

// values writes the values of a block, for the bit allocation that the decoder
// has found.
func (w *writer) values(b int, cpl bool, inCpl [maxFull]bool) {
	f := &w.f
	n3, n5, n11 := 0, 0, 0
	ordinary := func(ch int) {
		a := f.alloc[ch]
		for i := a.start; i < a.end; i++ {
			switch q := f.quant[ch][i]; q {
			case 0:
			case 1:
				if n3%3 == 0 {
					w.upTo(26, 5)
				}
				n3++
			case 2:
				if n5%3 == 0 {
					w.upTo(124, 7)
				}
				n5++
			case 3:
				w.upTo(6, 3)
			case 4:
				if n11%2 == 0 {
					w.upTo(120, 7)
				}
				n11++
			case 5:
				w.upTo(14, 4)
			default:
				w.any(int(mantissaBits[q]))
			}
		}
	}
	hybrid := func(ch int) {
		a := f.alloc[ch]
		mode := w.any(2)
		var gains []int
		var at []int16
		for i := a.start; i < a.end; i++ {
			if q := f.quant[ch][i]; mode > 0 && q >= 8 && (q < 12 || mode > 1 && q < 17) {
				at = append(at, i)
			}
		}
		for i := range at {
			switch {
			case mode < 3:
				gains = append(gains, mode*w.any(1))
			case i%3 == 0:
				g := w.upTo(26, 5)
				gains = append(gains, g/9, g/3%3, g%3)
			}
		}
		gain := map[int16]int{}
		for i, at := range at {
			gain[at] = gains[i]
		}
		for i := a.start; i < a.end; i++ {
			q := f.quant[ch][i]
			if q < 8 {
				w.any(int(vectorBits[q]))
				continue
			}
			for range 6 {
				n, g := int(hybridBits[q]), gain[i]
				if v := w.any(n - g); g > 0 && v == 1<<(n-g-1) {
					w.any(n - g%2)
				}
			}
		}
	}
	write := func(ch int) {
		if !f.hybrid[ch] {
			ordinary(ch)
			return
		}
		for i := f.alloc[ch].start; i < f.alloc[ch].end; i++ {
			q := f.quant[ch][i]
			w.noise = w.noise || q == 0 && ch != f.full || q == 4
		}
		if b == 0 {
			hybrid(ch)
		}
	}
	done := false
	for ch := range f.coded() {
		write(ch)
		if ch < f.full && cpl && inCpl[ch] && !done {
			done = true
			write(coupling)
		}
	}
}

// randomStream is a file of random frames: of one writer, or of one for each
// substream.
type randomStream struct {
	name string
	ws   []writer
}

func (s randomStream) enhanced() bool { return s.ws[0].enhanced }

func (s randomStream) file(t *testing.T, frames int) (b []byte) {
	r := rand.New(rand.NewPCG(uint64(len(s.name)), uint64(s.name[len(s.name)-1])))
	ws := slices.Clone(s.ws)
	for range frames {
		for i := range ws {
			ws[i].Rand = r
			b = append(b, ws[i].frame(t)...)
		}
	}
	return b
}

// randomStreams returns those that FFmpeg decodes as the specification says.
func randomStreams() (list []randomStream) {
	add := func(name string, ws ...writer) { list = append(list, randomStream{name, ws}) }
	// No LFE channel with two programs: FFmpeg gives it the gain of the
	// second.
	for mode := range 8 {
		for i := range 2 {
			add(fmt.Sprint("ac3 mode ", mode, " ", i), writer{blocks: 6, mode: mode, lfe: i == 1 && mode > 0, rate: mode % 3, coupling: i == 1})
		}
		for i, blocks := range []int{1, 2, 3, 6, 6, 6, 6, 6} {
			add(fmt.Sprint("eac3 mode ", mode, " blocks ", blocks, " ", i), writer{enhanced: true, blocks: blocks, mode: mode, lfe: i%2 == 1 && mode > 0, rate: mode % 3,
				coupling: i > 3, extension: i == 5 || i == 7, hybrid: i > 5})
		}
	}
	main := writer{enhanced: true, blocks: 6, mode: 7, lfe: true}
	add("eac3 7.1", main, writer{enhanced: true, blocks: 6, mode: 6, kind: dependent, channels: 0x1a00})
	main.mode, main.lfe = 2, false
	add("eac3 stereo and lfe", main, writer{enhanced: true, blocks: 6, mode: 1, kind: dependent, channels: 0x0001})
	return list
}

// otherStreams returns those that FFmpeg can't decode or gets wrong.
func otherStreams() (list []randomStream) {
	add := func(name string, ws ...writer) { list = append(list, randomStream{name, ws}) }
	for mode := range 8 {
		add(fmt.Sprint("eac3 own ", mode), writer{enhanced: true, own: true, blocks: 6, mode: mode, lfe: mode > 0, coupling: true, extension: mode%2 == 1, hybrid: mode&2 != 0})
	}
	for rate := 3; rate < 6; rate++ {
		add(fmt.Sprint("eac3 half rate ", rate), writer{enhanced: true, blocks: 6, mode: 2, rate: rate, coupling: true})
	}
	add("eac3 7.1 with two channels more", writer{enhanced: true, blocks: 6, mode: 7, lfe: true},
		writer{enhanced: true, blocks: 6, mode: 2, kind: dependent, channels: 0x0200})
	return list
}

// TestRandom compares files with random settings with FFmpeg's decoder.
func TestRandom(t *testing.T) {
	if os.Getenv("RADLIB_AC3_REF") == "" {
		t.Skip("RADLIB_AC3_REF is not set")
	}
	dir := t.TempDir()
	for _, s := range randomStreams() {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			b := s.file(t, 20)
			file := filepath.Join(dir, fmt.Sprintf("%x.%s", s.name, map[bool]string{false: "ac3", true: "eac3"}[s.enhanced()]))
			// FFmpeg forgets half a block at the first block in which the
			// transforms of the channels differ, so everything comes twice.
			if err := os.WriteFile(file, append(b, b...), 0o600); err != nil {
				t.Fatal(err)
			}
			if db := compare(t, file, true, len(s.ws) > 1); db < 90 {
				t.Errorf("%.1f dB", db)
			} else {
				t.Logf("%.1f dB", db)
			}
		})
	}
}

// TestSamples compares a few samples of random files with those of a decoder
// that TestRandom had passed with. RADLIB_AC3_REF=write writes them.
func TestSamples(t *testing.T) {
	const name = "testdata/samples.txt"
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]float64{}
	for line := range strings.Lines(string(b)) {
		stream, list, _ := strings.Cut(strings.TrimSpace(line), ": ")
		for _, v := range strings.Fields(list) {
			x, err := strconv.ParseFloat(v, 64)
			if err != nil {
				t.Fatal(err)
			}
			want[stream] = append(want[stream], x)
		}
	}
	var out strings.Builder
	for _, s := range append(randomStreams(), otherStreams()...) {
		r, err := NewReader(bytes.NewReader(s.file(t, 4)), nil)
		if err != nil {
			t.Fatal(s.name, err)
		}
		x := readAll(t, r)
		fmt.Fprintf(&out, "%s:", s.name)
		loud := 0.0
		var got []float64
		for _, v := range x {
			loud += float64(v) * float64(v) / float64(len(x))
		}
		got = append(got, math.Sqrt(loud), float64(len(x)))
		for i := range 10 {
			got = append(got, float64(x[(2*i+1)*len(x)/20+i%r.Format().Channels]))
		}
		for _, v := range got {
			fmt.Fprintf(&out, " %.7g", v)
		}
		out.WriteString("\n")
		w := want[s.name]
		if len(w) != len(got) {
			t.Errorf("%s: no samples in %s", s.name, name)
			continue
		}
		for i := range got {
			if math.Abs(got[i]-w[i]) > 2e-5*got[0] {
				t.Errorf("%s: value %d is %g, want %g", s.name, i, got[i], w[i])
			}
		}
	}
	if os.Getenv("RADLIB_AC3_REF") == "write" {
		if err := os.WriteFile(name, []byte(out.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
