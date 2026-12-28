package mp3

import (
	"encoding/binary"
	"math"
	"sync"
)

const (
	granule = 576 // lines of the spectrum, or samples, per channel
	// maxReservoir is how far back the main data of a frame can begin,
	// in bytes of the main data of the frames before.
	maxReservoir = 511
	// slack is how many bytes the bit readers may look at past the end.
	// The scale factors of a channel take 21 at most.
	slack = 40
)

// tables holds what is computed once: x to the power of 4/3 and the gains.
type tables struct {
	pow43 [15 + 1<<13]float32 // the largest value is 15 plus 13 bits
	gain  [256 + gainBias]float32
	long  [4][2][36]float32 // see hybrid
	win   [32][16]float32   // see synth
	quad  [64]uint8         // see quadCodes
}

// gainBias is more than the scale factors can lower the gain: 210 for the
// zero point, 8*7 for the subblock gain, and 4*(31+3) for the factors.
const gainBias = 210 + 8*7 + 4*(31+3)

var getTables = sync.OnceValue(func() *tables {
	t := new(tables)
	for i := range t.pow43 {
		t.pow43[i] = float32(math.Pow(float64(i), 4./3))
	}
	for i := range t.gain {
		t.gain[i] = float32(math.Exp2(float64(i-gainBias) / 4))
	}
	for v, c := range quadCodes {
		first := int(c.code) << (6 - c.size)
		for i := range 1 << (6 - c.size) {
			t.quad[first+i] = c.size<<4 | uint8(v)
		}
	}
	t.windows()
	return t
})

// bitReader reads b, which has slack more bytes than may be read.
type bitReader struct {
	b   []byte
	pos int // in bits
}

// peek returns the next bits, at least 57 of them, at the top of a word.
func (r *bitReader) peek() uint64 {
	return binary.BigEndian.Uint64(r.b[r.pos>>3:]) << (r.pos & 7)
}

// get reads up to 32 bits.
func (r *bitReader) get(n int) int {
	v := r.peek() >> 1 >> (63 - n)
	r.pos += n
	return int(v)
}

// channelInfo is the side information for one granule of one channel.
type channelInfo struct {
	length     int // of the scale factors and Huffman codes, in bits
	pairs      int // "big values": pairs with codes from the tables
	gain       int
	compress   int // selects how many bits the scale factors take
	kind       int // 0 long, 1 start, 2 short, 3 stop
	mixed      bool
	table      [3]int
	region     [2]int // lines where the second and the third table begin
	blockGain  [3]int
	preflag    bool
	scale      int // 1 or 2, how far scale factors are shifted
	quadTable  int
	share      int // MPEG-1: bit 3-i is set if group i takes the factors of the first granule
	long       int // scale factor bands of long blocks
	firstShort int // the first band of short blocks after them
}

// decoder turns the frames of a stream into samples. All it keeps from
// one granule to the next is the overlap and the last 15 inputs of the
// synthesis window; both are given by the two granules before, whatever
// came earlier. SeekFrame relies on that.
type decoder struct {
	t *tables

	// main holds the main data of earlier frames, as far as it can still
	// be used, and that of the current one. Layers I and II have no such
	// reservoir and use it for the current frame alone.
	main [maxReservoir + maxFree + slack]byte
	have int // bytes in main
	// torn says that main data is missing before main because of damage,
	// not because the stream begins there.
	torn bool

	sub subbands // of the frame, in Layers I and II

	side    [2][2]channelInfo
	factors [2][39]uint8 // scale factors by channel
	places  [39]uint8    // the intensity positions among them
	bounds  [39]int16    // the end of each scale factor band
	nbands  int
	x       [2][granule]float32 // the spectrum
	top     [2]int              // the lines from here on are zero

	overlap [2][granule]float32
	history [2][32][15 + 18]float32
	// pcm is the output: two channels, interleaved.
	pcm [2 * 2 * granule]float32
}

// push adds the main data of a frame to the reservoir.
func (d *decoder) push(data []byte) {
	if drop := d.have - maxReservoir; drop > 0 {
		copy(d.main[:], d.main[drop:d.have])
		d.have -= drop
	}
	d.have += copy(d.main[d.have:len(d.main)-slack], data)
}

// tear forgets the reservoir because of a gap in the stream.
func (d *decoder) tear() {
	d.have = 0
	d.torn = true
}

// restart sets the decoder up for the start of the stream, or for a place
// in the middle.
func (d *decoder) restart(start bool) {
	d.have = 0
	d.torn = !start
	d.overlap = [2][granule]float32{}
	d.history = [2][32][15 + 18]float32{}
}

// frame decodes a frame of at most maxFree bytes into pcm. A mono frame
// gives both channels the same samples. It returns false if the frame is
// damaged; the granules that are lost are then taken as silence, which
// fades out what was before.
func (d *decoder) frame(h *header, frame []byte, checkCRC bool) bool {
	if h.layer != 3 {
		return d.frame12(h, frame, checkCRC)
	}
	channels, granules := h.counts()
	begin, ok := sideInfo(h, frame, &d.side)
	ok = ok && (!checkCRC || !h.crc || h.crcOK(frame))
	d.push(frame[h.mainOffset:])
	clear(d.main[d.have : d.have+slack])
	from := d.have - (len(frame) - h.mainOffset) - begin
	joined, loud := false, false
	if ok && from < 0 {
		// At the start of a stream cut from a longer one this is no damage.
		ok, joined = false, !d.torn
	}
	r := bitReader{d.main[:], from * 8}
	for g := range granules {
		good := ok
		for ch := range channels {
			if ok {
				end := r.pos + d.side[g][ch].length
				if end > d.have*8 || !d.channel(h, &r, &d.side[g][ch], g, ch, end) {
					good, ok = false, false
				}
				r.pos = end
			}
		}
		if good {
			if h.is && channels == 2 {
				d.intensity(h, &d.side[g][1])
			} else if h.ms {
				n := max(d.top[0], d.top[1])
				midSide(d.x[0][:n], d.x[1][:n])
				d.top = [2]int{n, n}
			}
		} else {
			clear(d.x[0][:])
			clear(d.x[1][:])
			d.top = [2]int{}
		}
		for ch := range channels {
			c := channelInfo{}
			if good {
				c = d.side[g][ch]
			}
			d.transform(h, &c, ch)
			d.synth(ch, g, 18)
		}
		if channels == 1 {
			// The second channel begins anew when stereo frames follow, as
			// in the decoder of the standard after a start in mono.
			clear(d.overlap[1][:])
			for i := range d.history[1] {
				clear(d.history[1][i][:15])
			}
			out := d.pcm[g*2*granule:][:2*granule]
			for i := 0; i < len(out); i += 2 {
				out[i+1] = out[i]
			}
		}
		loud = mute(d.pcm[g*2*granule:][:2*granule]) || loud
	}
	return (ok || joined) && !loud
}

// maxLevel is the highest sample that is given out. Damaged data that still
// looks right can come out hundreds of thousands of times over full scale.
// Sound at full scale is at most about 2 behind LAME, the loudest stream of
// the ISO comes to 8, and what LAME makes of floating-point samples that go
// up to 8 to 16.
const maxLevel = 64

// mute clears a part of pcm, a granule or what stands for one, and returns
// true, when it is too loud. The state of the decoder stays as it is, so
// that a granule still depends only on itself and the two before.
func mute(pcm []float32) bool {
	const abs = 1<<31 - 1
	var a, b, c, e uint32 // the largest ones as bits, which are in the same order
	for i := 0; i+4 <= len(pcm); i += 4 {
		x := (*[4]float32)(pcm[i:])
		a = max(a, math.Float32bits(x[0])&abs)
		b = max(b, math.Float32bits(x[1])&abs)
		c = max(c, math.Float32bits(x[2])&abs)
		e = max(e, math.Float32bits(x[3])&abs)
	}
	if max(a, b, c, e) <= math.Float32bits(maxLevel) {
		return false
	}
	clear(pcm)
	return true
}

// silence puts a frame without sound in pcm, in which what was before
// fades out. It returns false if that is too loud.
func (d *decoder) silence(h *header) bool {
	if h.layer != 3 {
		return d.silence12(h)
	}
	good := true
	d.top = [2]int{}
	for g := range h.samples / granule {
		for ch := range 2 {
			clear(d.x[ch][:])
			d.transform(h, &channelInfo{}, ch)
			d.synth(ch, g, 18)
		}
		good = !mute(d.pcm[g*2*granule:][:2*granule]) && good
	}
	return good
}

// sideInfo reads the side information, 2.4.1.7 of the standard, and
// returns how many bytes before the main data of this frame the data for
// it begins.
func sideInfo(h *header, frame []byte, side *[2][2]channelInfo) (begin int, ok bool) {
	channels, granules := h.counts()
	var b [32 + slack]byte
	copy(b[:], frame[h.sideOffset:h.mainOffset])
	r := bitReader{b[:], 0}
	share := [2]int{}
	if h.version == 1 {
		begin = r.get(9)
		r.get(7 - 2*channels) // private
		for ch := range channels {
			share[ch] = r.get(4)
		}
	} else {
		begin = r.get(8)
		r.get(channels)
	}
	bands := &longBands[h.bands]
	total := 0
	for g := range granules {
		for ch := range channels {
			c := &side[g][ch]
			*c = channelInfo{long: 22, firstShort: 13}
			c.length = r.get(12)
			total += c.length
			c.pairs = r.get(9)
			c.gain = r.get(8)
			if h.version == 1 {
				c.compress = r.get(4)
			} else {
				c.compress = r.get(9)
			}
			if r.get(1) == 1 {
				c.kind = r.get(2)
				c.mixed = r.get(1) == 1
				c.table = [3]int{r.get(5), r.get(5), 0}
				c.blockGain = [3]int{r.get(3), r.get(3), r.get(3)}
				c.region = [2]int{int(bands[8]), granule}
				if c.kind == 0 {
					return 0, false // reserved
				}
				if c.kind == 2 {
					c.long, c.firstShort = 0, 0
					c.region[0] = 36
					if h.bands == bands8000 {
						c.region[0] = 72
					}
					if c.mixed {
						c.long, c.firstShort = 8, 3
						if h.version != 1 {
							c.long = 6
						}
					}
				}
			} else {
				c.table = [3]int{r.get(5), r.get(5), r.get(5)}
				r0 := r.get(4) + 1
				r1 := r0 + r.get(3) + 1
				c.region = [2]int{int(bands[min(r0, 22)]), int(bands[min(r1, 22)])}
			}
			if h.version == 1 {
				c.preflag = r.get(1) == 1
				if g == 1 {
					c.share = share[ch]
				}
			} else {
				c.preflag = c.compress >= 500 && !(h.is && ch == 1)
			}
			c.scale = r.get(1) + 1
			c.quadTable = r.get(1)
			if c.pairs > granule/2 {
				return 0, false
			}
		}
	}
	return begin, total <= (begin+len(frame)-h.mainOffset)*8
}

// channel reads the scale factors and the spectrum of a channel in one
// granule, up to the bit end.
func (d *decoder) channel(h *header, r *bitReader, c *channelInfo, g, ch, end int) bool {
	if h.version == 1 {
		d.factors1(r, c, ch)
	} else {
		d.factors2(h, r, c, ch)
	}
	if r.pos > end {
		return false
	}
	x := &d.x[ch]
	n, ok := d.huffman(r, c, x, end)
	clear(x[n:])
	d.scale(h, c, ch, n)
	d.top[ch] = n
	return ok
}

// factors1 reads the scale factors of MPEG-1.
func (d *decoder) factors1(r *bitReader, c *channelInfo, ch int) {
	// How many bits a factor takes in the lower and in the upper bands.
	size := [16][2]int{{0, 0}, {0, 1}, {0, 2}, {0, 3}, {3, 0}, {1, 1}, {1, 2}, {1, 3},
		{2, 1}, {2, 2}, {2, 3}, {3, 1}, {3, 2}, {3, 3}, {4, 2}, {4, 3}}[c.compress]
	f := &d.factors[ch]
	if c.kind == 2 {
		n := c.long + 3*(6-c.firstShort)
		for i := range n {
			f[i] = uint8(r.get(size[0]))
		}
		for i := n; i < n+18; i++ {
			f[i] = uint8(r.get(size[1]))
		}
		clear(f[n+18:])
		d.place1(ch)
		return
	}
	for i, to := range [4]int{6, 11, 16, 21} {
		from := [4]int{0, 6, 11, 16}[i]
		if c.share>>(3-i)&1 == 1 {
			continue
		}
		for j := from; j < to; j++ {
			f[j] = uint8(r.get(size[i/2]))
		}
	}
	clear(f[21:])
	d.place1(ch)
}

// illegal marks a scale factor that is no intensity position.
const illegal = 0xff

func (d *decoder) place1(ch int) {
	if ch == 1 {
		d.places = d.factors[1]
		for i, v := range d.places {
			if v >= 7 {
				d.places[i] = illegal
			}
		}
	}
}

// factors2 reads the scale factors of MPEG-2 and 2.5, 13818-3 section
// 2.4.3.2. The right channel of an intensity stereo frame has a coding of
// its own.
func (d *decoder) factors2(h *header, r *bitReader, c *channelInfo, ch int) {
	v := c.compress
	var size [4]int
	var row int
	right := h.is && ch == 1
	if right {
		switch v >>= 1; {
		case v < 180:
			size, row = [4]int{v / 36, v % 36 / 6, v % 6, 0}, 3
		case v < 244:
			v -= 180
			size, row = [4]int{v / 16, v % 16 / 4, v % 4, 0}, 4
		default:
			v -= 244
			size, row = [4]int{v / 3, v % 3, 0, 0}, 5
		}
	} else {
		switch {
		case v < 400:
			size, row = [4]int{v / 80, v / 16 % 5, v % 16 / 4, v % 4}, 0
		case v < 500:
			v -= 400
			size, row = [4]int{v / 20, v / 4 % 5, v % 4, 0}, 1
		default:
			v -= 500
			size, row = [4]int{v / 3, v % 3, 0, 0}, 2
		}
	}
	shape := 0
	if c.kind == 2 {
		shape = 1
		if c.mixed {
			shape = 2
		}
	}
	f := &d.factors[ch]
	i := 0
	for part, n := range groups2[row][shape] {
		bits := size[part]
		for range n {
			v := r.get(bits)
			f[i] = uint8(v)
			if right {
				// The largest value is illegal. Without bits it is 0, the
				// middle, as in FFmpeg and minimp3.
				if bits > 0 && v == 1<<bits-1 {
					v = illegal
				}
				d.places[i] = uint8(v)
			}
			i++
		}
	}
	clear(f[i:])
	if right {
		clear(d.places[i:])
	}
}

// groups2 is how many scale factors have the same number of bits, for
// long, short and mixed blocks (13818-3, 2.4.3.2).
var groups2 = [6][3][4]uint8{
	{{6, 5, 5, 5}, {9, 9, 9, 9}, {6, 9, 9, 9}},
	{{6, 5, 7, 3}, {9, 9, 12, 6}, {6, 9, 12, 6}},
	{{11, 10, 0, 0}, {18, 18, 0, 0}, {15, 18, 0, 0}},
	{{7, 7, 7, 0}, {12, 12, 12, 0}, {6, 15, 12, 0}},
	{{6, 6, 6, 3}, {12, 9, 9, 6}, {6, 12, 9, 6}},
	{{8, 8, 5, 0}, {15, 12, 9, 0}, {6, 18, 9, 0}},
}

// huffman reads the spectrum up to the bit end. It returns how many lines
// it read; false means that the codes run past the end.
//
// Most of the time of decoding goes here. The loop over the pairs is in
// functions of its own, so that its variables stay in registers, and sign
// bits are put into the values without branches: they are as random as
// coins, and a branch on each would cost more than the rest of the line.
func (d *decoder) huffman(r *bitReader, c *channelInfo, x *[granule]float32, end int) (int, bool) {
	pow := &d.t.pow43
	b, pos := r.b, r.pos
	n := 0
	for i, to := range [3]int{c.region[0], c.region[1], granule} {
		to = min(to, 2*c.pairs)
		if to <= n {
			continue
		}
		start := int(pairStart[c.table[i]])
		if start == 0 { // no codes, only zeros
			clear(x[n:to])
			n = to
			continue
		}
		var done int
		if extra := uint(linBits[c.table[i]]); extra == 0 {
			done, pos = pairs(x[n:to], pairCodes[start:], pow, b, pos, end)
		} else {
			done, pos = longPairs(x[n:to], pairCodes[start:], pow, b, pos, end, extra)
		}
		n += done
		if n < to-1 {
			return n, false
		}
	}
	if pos > end {
		return n, false
	}
	// Then fours of values up to 1, as far as the bits go.
	for n+4 <= granule && pos < end {
		w := binary.BigEndian.Uint64(b[pos>>3:]) << (pos & 7)
		from := pos
		var e uint
		if c.quadTable == 1 {
			e = uint(w>>60) ^ 15
			w <<= 4
			pos += 4
		} else {
			q := d.t.quad[w>>58]
			e = uint(q & 15)
			w <<= q >> 4
			pos += int(q >> 4)
		}
		q := (*[4]float32)(x[n:])
		for j := range q {
			nz := e >> ((3 - j) & 3) & 1
			one := math.Float32frombits(uint32(-int32(nz)) & math.Float32bits(1))
			q[j] = signed(one, w, nz)
			w <<= nz & 1
			pos += int(nz)
		}
		if pos > end { // not a code but the bits after the last one
			pos = from
			break
		}
		n += 4
	}
	return n, true
}

// signed gives a the sign that the top bit of w states, if nz is 1. A
// value of 0, where nz is 0, has no sign bit and stays as it is.
func signed(a float32, w uint64, nz uint) float32 {
	return math.Float32frombits(math.Float32bits(a) | uint32(w>>32)&(uint32(nz)<<31))
}

// code looks up the pair at the top of w, in a table of pairCodes. It
// returns the entry, what is left of w and where that begins.
func code(codes []int16, w uint64, pos int) (int, uint64, int) {
	used := 5
	e := int(codes[w>>59])
	for e < 0 {
		w <<= uint(used)
		pos += used
		used = e & 7
		e = int(codes[int(w>>1>>(63-uint(used)))-e>>3])
	}
	return e, w << uint(e>>8), pos + e>>8
}

// pairs reads pairs of values up to 15 into x until it is full or the bit
// pos is past end. It returns the lines it filled and the new pos.
func pairs(x []float32, codes []int16, pow *[15 + 1<<13]float32, b []byte, pos, end int) (int, int) {
	n := 0
	for ; n+1 < len(x) && pos <= end; n += 2 {
		// A pair takes at most 19 bits and 2 for the signs.
		e, w, at := code(codes, binary.BigEndian.Uint64(b[pos>>3:])<<(pos&7), pos)
		u, v := uint(e&15), uint(e>>4&15)
		nu, nv := (u+15)>>4, (v+15)>>4 // 1 if the value is not 0
		x[n] = signed(pow[u], w, nu)
		x[n+1] = signed(pow[v], w<<(nu&1), nv)
		pos = at + int(nu+nv)
	}
	return n, pos
}

// longPairs is pairs for the tables whose value 15 goes on in extra bits.
func longPairs(x []float32, codes []int16, pow *[15 + 1<<13]float32, b []byte, pos, end int, extra uint) (int, int) {
	n := 0
	for ; n+1 < len(x) && pos <= end; n += 2 {
		// A pair takes at most 19 bits, and 14 more for each value.
		e, w, at := code(codes, binary.BigEndian.Uint64(b[pos>>3:])<<(pos&7), pos)
		pos = at
		u, v := uint(e&15), uint(e>>4&15)
		nu := (u + 15) >> 4 // 1 if the value is not 0
		if u == 15 {
			u += uint(w >> ((64 - extra) & 63))
			w <<= extra & 63
			pos += int(extra)
		}
		x[n] = signed(pow[u], w, nu)
		w <<= nu & 1
		pos += int(nu)
		nv := (v + 15) >> 4
		if v == 15 {
			v += uint(w >> ((64 - extra) & 63))
			w <<= extra & 63
			pos += int(extra)
		}
		x[n+1] = signed(pow[v], w, nv)
		pos += int(nv)
	}
	return n, pos
}

// quadCodes is table A of 3-B.7: the codes for four values up to 1, whose
// bits make the index. tables.quad finds them by 6 bits, and holds the
// length above the values. Table B is just the values inverted.
var quadCodes = [16]struct{ code, size uint8 }{{1, 1}, {5, 4}, {4, 4}, {5, 5}, {6, 4}, {5, 6}, {4, 5}, {4, 6},
	{7, 4}, {3, 5}, {6, 5}, {0, 6}, {7, 5}, {2, 6}, {3, 6}, {1, 6}}

// preemphasis is added to the factors of long blocks when preflag is set
// (table 3-B.6).
var preemphasis = [22]uint8{11: 1, 1, 1, 1, 2, 2, 3, 3, 3, 2}

// scale multiplies the first n lines of x with their gains and sets the
// bounds of the bands.
func (d *decoder) scale(h *header, c *channelInfo, ch, n int) {
	x := &d.x[ch]
	f := &d.factors[ch]
	long, short := &longBands[h.bands], &shortBands[h.bands]
	base := c.gain - 210 + gainBias
	k, from := 0, 0
	for ; k < c.long; k++ {
		to := int(long[k+1])
		d.bounds[k] = int16(to)
		if from < n {
			s := f[k]
			if c.preflag {
				s += preemphasis[k]
			}
			gain := d.t.gain[base-int(s)<<c.scale]
			for i, v := range x[from:min(to, n)] {
				x[from+i] = v * gain
			}
		}
		from = to
	}
	if c.kind == 2 {
		for sfb := c.firstShort; sfb < 13; sfb++ {
			width := int(short[sfb+1] - short[sfb])
			for w := range 3 {
				to := from + width
				d.bounds[k] = int16(to)
				if from < n {
					s := f[k]
					gain := d.t.gain[base-8*c.blockGain[w]-int(s)<<c.scale]
					for i, v := range x[from:min(to, n)] {
						x[from+i] = v * gain
					}
				}
				from = to
				k++
			}
		}
	}
	d.nbands = k
}
