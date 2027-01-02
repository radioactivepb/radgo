package theora

import (
	"math/bits"
	"math/rand"

	"git.radon.win/radon/radgo/radlib/media/ogg"
)

// Encoders use a small part of the format. randomStream writes valid streams
// that use all of it, whose pictures are noise.

type bitWriter struct {
	data []byte
	n    int
}

func (w *bitWriter) bits(v, n int) {
	for i := n - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.data = append(w.data, 0)
		}
		w.data[w.n/8] |= uint8(v>>i&1) << (7 - w.n%8)
		w.n++
	}
}

type randomWriter struct {
	bitWriter
	*rand.Rand
	info
	layout *layout
	codes  [80][32]struct{ code, length int } // length 0 for tokens without one
}

func (w *randomWriter) bool(percent int) bool { return w.Intn(100) < percent }

func (w *randomWriter) packet() []byte {
	data := w.data
	w.bitWriter = bitWriter{}
	return data
}

func (w *randomWriter) identification() []byte {
	w.data, w.n = []byte("\x80theora\x03\x02\x01"), 80
	w.bits(w.codedWidth/16, 16)
	w.bits(w.codedHeight/16, 16)
	w.bits(w.width, 24)
	w.bits(w.height, 24)
	w.bits(w.x, 8)
	w.bits(w.y, 8)
	w.bits(25, 32)
	w.bits(1, 32)
	w.bits(w.aspectX, 24)
	w.bits(w.aspectY, 24)
	w.bits(w.colorSpace, 8)
	w.bits(0, 24)
	w.bits(0, 6)
	w.bits(6, 5)
	w.bits(w.format, 2)
	w.bits(0, 3)
	return w.packet()
}

func (w *randomWriter) setupHeader() []byte {
	w.data, w.n = []byte("\x82theora"), 56
	n := w.Intn(8)
	w.bits(n, 3)
	for range 64 {
		w.bits(w.Intn(1<<n), n)
	}
	for range 2 { // the scales of AC and DC
		n := 1 + w.Intn(12)
		w.bits(n-1, 4)
		for range 64 {
			w.bits(w.Intn(1<<n), n)
		}
	}
	matrices := 1 + w.Intn(8)
	w.bits(matrices-1, 9)
	for range 64 * matrices {
		w.bits(w.Intn(256), 8)
	}
	for i := range 6 {
		if i > 0 && w.bool(50) {
			w.bits(0, 1)
			if i >= 3 {
				w.bits(w.Intn(2), 1)
			}
			continue
		}
		if i > 0 {
			w.bits(1, 1)
		}
		width := bits.Len(uint(matrices - 1))
		w.bits(w.Intn(matrices), width)
		for at := 0; at < 63; {
			size := 1 + w.Intn(63-at)
			w.bits(size-1, bits.Len(uint(62-at)))
			w.bits(w.Intn(matrices), width)
			at += size
		}
	}
	for i := range w.codes {
		tokens := w.Perm(32)
		if w.bool(20) {
			// Not all tokens, but what every block can use: an end of one
			// block and a coefficient.
			tokens = append([]int{0, 9, 7}, w.Perm(32)[:w.Intn(20)]...)
		}
		clear(w.codes[i][:])
		w.code(&w.codes[i], tokens, 0, 0)
	}
	return w.packet()
}

// code writes a random Huffman code for tokens.
func (w *randomWriter) code(to *[32]struct{ code, length int }, tokens []int, code, length int) {
	if len(tokens) == 1 {
		w.bits(1, 1)
		w.bits(tokens[0], 5)
		to[tokens[0]] = struct{ code, length int }{code, length}
		return
	}
	w.bits(0, 1)
	n := len(tokens) / 2
	if w.bool(60) {
		n = 1 + w.Intn(len(tokens)-1)
	}
	w.code(to, tokens[:n], code<<1, length+1)
	w.code(to, tokens[n:], code<<1|1, length+1)
}

// list writes a list of bits by the lengths of its runs.
func (w *randomWriter) list(list []int, short bool) {
	start, extra := []int{1, 2, 4, 6, 10, 18, 34, 4130}, []int{0, 1, 1, 2, 3, 4, 12}
	if short {
		start, extra = []int{1, 3, 5, 7, 11, 15, 31}, []int{1, 1, 1, 2, 2, 4}
	}
	most := start[len(start)-1] - 1
	fresh := true
	for len(list) > 0 {
		if fresh {
			w.bits(list[0], 1)
		}
		n := 1
		for n < len(list) && list[n] == list[0] && n < most {
			n++
		}
		i := 0
		for start[i+1] <= n {
			i++
		}
		if i == len(extra)-1 {
			w.bits(1<<i-1, i)
		} else {
			w.bits(1<<(i+1)-2, i+1)
		}
		w.bits(n-start[i], extra[i])
		fresh = n == most && !short
		list = list[n:]
	}
}

func (w *randomWriter) vector(fixed bool) {
	for range 2 {
		v := w.Intn(63) - 31
		size, sign := max(v, -v), 0
		if v < 0 {
			sign = 1
		}
		switch {
		case fixed:
			w.bits(size, 5)
			w.bits(sign, 1)
		case size == 0:
			w.bits(0, 3)
		case size == 1:
			w.bits(1+sign, 3)
		case size < 4:
			w.bits(size+1, 3)
			w.bits(sign, 1)
		default:
			n := bits.Len(uint(size))
			w.bits(n+2, 3)
			w.bits(size-1<<(n-1), n-1)
			w.bits(sign, 1)
		}
	}
}

func (w *randomWriter) frame(key, even bool) []byte {
	w.bits(0, 1)
	if key {
		w.bits(0, 1)
	} else {
		w.bits(1, 1)
	}
	levels := 1 + w.Intn(3)
	for i := range levels {
		w.bits(w.Intn(64), 6)
		if i < 2 {
			more := 0
			if i+1 < levels {
				more = 1
			}
			w.bits(more, 1)
		}
	}
	var coded [3][]bool // by number
	blocks := [3]int{}
	for i := range coded {
		coded[i] = make([]bool, len(w.layout.planes[i].blocks)+4*w.layout.planes[i].step+4*w.layout.planes[i].rows)
	}
	if key {
		w.bits(0, 3)
		for i := range blocks {
			blocks[i] = len(w.layout.planes[i].blocks)
		}
	} else {
		share := w.Intn(101)
		var partly, whole, single []int
		for i := range w.layout.planes {
			from := int32(0)
			for _, to := range w.layout.planes[i].supers {
				list := w.layout.planes[i].blocks[from:to]
				from = to
				kind := w.Intn(3)
				if kind == 2 {
					partly = append(partly, 1)
				} else {
					partly = append(partly, 0)
					whole = append(whole, kind)
				}
				for j, b := range list {
					on := kind == 1
					if kind == 2 {
						// Runs of a whole superblock at most.
						if on = w.bool(share); j == 1 && len(list) > 1 {
							on = single[len(single)-1] == 0
						}
						v := 0
						if on {
							v = 1
						}
						single = append(single, v)
					}
					if on {
						coded[i][b] = true
						blocks[i]++
					}
				}
			}
		}
		w.list(partly, false)
		w.list(whole, false)
		w.list(single, true)
		w.modes(coded[0])
	}
	// Which quality each has.
	left := blocks[0] + blocks[1] + blocks[2]
	for level := range levels - 1 {
		list := make([]int, left)
		left = 0
		share := w.Intn(101)
		if even {
			share = 100 - 100*level
		}
		for i := range list {
			if w.bool(share) {
				list[i] = 1
				left++
			}
		}
		w.list(list, false)
	}
	w.coefficients(blocks)
	return w.packet()
}

// modes writes the modes and vectors of the macroblocks.
func (w *randomWriter) modes(coded []bool) {
	scheme := w.Intn(8)
	w.bits(scheme, 3)
	var codes [8]uint8
	switch scheme {
	case 0:
		for mode, place := range w.Perm(8) {
			w.bits(place, 3)
			codes[place] = uint8(mode)
		}
	case 7:
	default:
		codes = modeCodes[scheme-1]
	}
	l := &w.layout.planes[0]
	var modes []int
	for _, at := range w.layout.macroblocks {
		b := l.place(2*int(at[0]), 2*int(at[1]))
		if !coded[b] && !coded[b+1] && !coded[b+l.step] && !coded[b+l.step+1] {
			modes = append(modes, modeStill)
			continue
		}
		v := w.Intn(8)
		if scheme == 7 {
			w.bits(v, 3)
			modes = append(modes, v)
			continue
		}
		w.bits((1<<v-1)<<1, min(v+1, 8))
		if v == 7 {
			// No zero follows seven ones.
			w.n--
			if w.n%8 == 0 {
				w.data = w.data[:len(w.data)-1]
			}
		}
		modes = append(modes, int(codes[v]))
	}
	fixed := w.bool(50)
	if fixed {
		w.bits(1, 1)
	} else {
		w.bits(0, 1)
	}
	for i, at := range w.layout.macroblocks {
		b := l.place(2*int(at[0]), 2*int(at[1]))
		switch modes[i] {
		case modeMoved, modeGoldenMoved:
			w.vector(fixed)
		case modeFour:
			for _, b := range []int{b, b + 1, b + l.step, b + l.step + 1} {
				if coded[b] {
					w.vector(fixed)
				}
			}
		}
	}
}

// coefficients writes the tokens of as many blocks as the planes have.
func (w *randomWriter) coefficients(blocks [3]int) {
	var waiting [3][65]int
	left := 0
	for i, n := range blocks {
		waiting[i][0] = n
		left += n
	}
	ends := 0
	var code [2]int
	end := 5 + w.Intn(60)
	small := w.bool(70)
	for zz := range 64 {
		if zz < 2 {
			for i := range code {
				code[i] = w.Intn(16)
				w.bits(code[i], 4)
			}
		}
		for i := range waiting {
			codes := &w.codes[16*int(groups[zz])+code[min(i, 1)]]
			for range waiting[i][zz] {
				if ends > 0 {
					ends--
					left--
					continue
				}
				for {
					token := 7 + w.Intn(25)
					if w.bool(end) {
						token = w.Intn(7)
					}
					if codes[token].length == 0 || small && token >= 20 && token < 23 {
						continue
					}
					n := int(tokenBits[token])
					x := w.Intn(1 << n)
					run := 1
					switch {
					case token < 7:
						run = 0
						if ends = endRuns[token] + x; ends == 0 {
							ends = left
						}
					case token < 9:
						run = x + 1
					case token >= 30:
						run = token - 28 + x&1*(token-30)
					case token >= 28:
						run = 7 + 4*(token-28) + x&(1<<(n-1)-1)
					case token >= 23:
						run = token - 21
					}
					if zz+run > 64 || ends > left {
						ends = 0
						continue
					}
					w.bits(codes[token].code, codes[token].length)
					w.bits(x, n)
					if run == 0 {
						ends--
						left--
					} else if zz+run < 64 {
						waiting[i][zz+run]++
					} else {
						left--
					}
					break
				}
			}
		}
	}
}

// randomStream returns the stream of a seed. Large ones have lists that are
// longer than their longest run.
func randomStream(seed int64, large bool) stream {
	w := &randomWriter{Rand: rand.New(rand.NewSource(seed))}
	w.codedWidth, w.codedHeight = 16*(1+w.Intn(9)), 16*(1+w.Intn(9))
	w.format = []int{pixels420, pixels420, pixels422, pixels444}[w.Intn(4)]
	frames := 6
	if large {
		w.codedWidth, w.codedHeight, frames = 1040, 784, 3
	}
	w.width, w.height = w.codedWidth, w.codedHeight
	if w.bool(50) {
		w.x, w.y = w.Intn(16), w.Intn(16)
		w.width -= w.x + w.Intn(w.width-w.x)
		w.height -= w.y + w.Intn(w.height-w.y)
	}
	w.layout = newLayout(&w.info)
	s := stream{private: ogg.XiphLace([][]byte{w.identification(), []byte("\x81theora\x00\x00\x00\x00\x00\x00\x00\x00"), w.setupHeader()})}
	for i := range frames {
		s.packets = append(s.packets, w.frame(i == 0 || w.bool(10), large))
	}
	return s
}
