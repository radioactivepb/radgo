package mp3

import (
	"math"
	"sync"
)

// Layers I and II (ISO 11172-3, 2.4.2 and 2.4.3.2 to 2.4.3.3; ISO 13818-3,
// 2.4) code the 32 subbands of the synthesis filter directly: a frame says
// for every subband how many bits a sample takes, gives a scale factor, and
// then the samples. Layer I has 12 samples per subband and frame, Layer II
// has 36 in three parts of 12, each with a scale factor of its own, and can
// pack three small values into one code word.
//
// The tables of bits per subband (11172-3, B.2; 13818-3, B.1) are taken
// from minimp3 (https://github.com/lieff/minimp3, CC0 1.0).

// layer12MaxHeader is more than header, checksum, bit allocation,
// selection information and scale factors take, in bytes, with room for the
// bit reader.
const layer12MaxHeader = 256

// A quantizer says how the samples of a subband are stored: 0 for none,
// 2 to 16 for that many bits each, and grouped3, grouped5 and grouped9 for
// three samples of 3, 5 or 9 levels in one code word.
const (
	grouped3 = 17 + iota
	grouped5
	grouped9
)

// allocation holds the quantizers that the values of a bit allocation
// field stand for, table after table.
var allocation = [...]uint8{
	// 0: the lowest subbands of MPEG-1 Layer II at higher bit rates.
	0, grouped3, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16,
	// 16: the next ones.
	0, grouped3, grouped5, 3, grouped9, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 16,
	// 32: the middle ones, with 3 bits.
	0, grouped3, grouped5, 3, grouped9, 4, 5, 16,
	// 40: the highest ones, with 2 bits.
	0, grouped3, grouped5, 16,
	// 44: MPEG-1 at low bit rates, and the middle of MPEG-2.
	0, grouped3, grouped5, grouped9, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15,
	// 60: the lowest subbands of MPEG-2.
	0, grouped3, grouped5, 3, grouped9, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14,
}

// allocRun is a run of subbands with the same table.
type allocRun struct {
	table, bits, bands uint8
}

// The tables of Layer II: for MPEG-1 at higher and at low bit rates per
// channel, and for MPEG-2. The number of subbands cuts them off.
var (
	layer2High = []allocRun{{0, 4, 3}, {16, 4, 8}, {32, 3, 12}, {40, 2, 7}}
	layer2Low  = []allocRun{{44, 4, 2}, {44, 3, 10}}
	layer2LSF  = []allocRun{{60, 4, 4}, {44, 3, 7}, {44, 2, 19}}
)

// layer2Table returns the table of a Layer II frame and how many subbands
// it codes.
func layer2Table(h *header) ([]allocRun, int) {
	if h.version != 1 {
		return layer2LSF, 30
	}
	kbit := int(h.kbit)
	if !h.mono {
		kbit /= 2
	}
	switch {
	case h.free:
		kbit = 192
	case kbit < 56 && h.rate == 32000:
		return layer2Low, 12
	case kbit < 56:
		return layer2Low, 8
	}
	if kbit >= 96 && h.rate != 48000 {
		return layer2High, 30
	}
	return layer2High, 27
}

// subbands is what a frame of Layer I or II says before its samples.
type subbands struct {
	bands int // subbands that can have samples
	bound int // from this one on the channels share their samples
	quant [32][2]uint8
	scale [32][2][3]uint8 // scale factor indices, one for each part
	check int             // the bits that the checksum covers end here
}

// read reads the bit allocation and the scale factors of a frame, from the
// start of b, which has slack bytes more than the header of a frame can
// take. It returns the bit where the frame ends as far as these say, and
// false for values that no frame may have.
func (s *subbands) read(h *header, b []byte) (end int, ok bool) {
	channels, _ := h.counts()
	r := bitReader{b, 8 * h.mainOffset}
	var table []allocRun
	if h.layer == 1 {
		s.bands = 32
	} else {
		table, s.bands = layer2Table(h)
	}
	s.bound = s.bands
	if channels == 2 {
		s.bound = min(int(h.bound), s.bands)
	}
	run, left := allocRun{}, 0
	for sb := range s.bands {
		if h.layer == 2 && left == 0 {
			run, table = table[0], table[1:]
			left = int(run.bands)
		}
		left--
		s.quant[sb] = [2]uint8{}
		for ch := range channels {
			if ch == 1 && sb >= s.bound {
				s.quant[sb][1] = s.quant[sb][0]
				continue
			}
			if h.layer == 2 {
				s.quant[sb][ch] = allocation[int(run.table)+r.get(int(run.bits))]
				continue
			}
			switch v := r.get(4); v {
			case 0:
			case 15:
				return 0, false
			default:
				s.quant[sb][ch] = uint8(v + 1)
			}
		}
	}
	// Layer II says which of the three parts share a scale factor.
	var share [32][2]uint8
	if h.layer == 2 {
		for sb := range s.bands {
			for ch := range channels {
				if s.quant[sb][ch] != 0 {
					share[sb][ch] = uint8(r.get(2))
				}
			}
		}
	}
	s.check = r.pos
	for sb := range s.bands {
		for ch := range channels {
			if s.quant[sb][ch] == 0 {
				continue
			}
			f := &s.scale[sb][ch]
			f[0] = uint8(r.get(6))
			if h.layer == 1 {
				continue
			}
			switch share[sb][ch] {
			case 0:
				f[1] = uint8(r.get(6))
				f[2] = uint8(r.get(6))
			case 1:
				f[1], f[2] = f[0], uint8(r.get(6))
			case 2:
				f[1], f[2] = f[0], f[0]
			case 3:
				f[1] = uint8(r.get(6))
				f[2] = f[1]
			}
		}
	}
	samples := 0 // bits of one group of samples of all subbands
	for sb := range s.bands {
		for ch := range channels {
			if ch == 1 && sb >= s.bound {
				continue
			}
			switch q := int(s.quant[sb][ch]); {
			case h.layer == 1:
				samples += q
			case q == grouped3:
				samples += 5
			case q == grouped5:
				samples += 7
			case q == grouped9:
				samples += 10
			default:
				samples += 3 * q
			}
		}
	}
	return r.pos + 12*samples, true
}

// fits reports whether a frame of Layer I or II can hold what its bit
// allocation asks for.
func fits(h *header, frame []byte) bool {
	var b [layer12MaxHeader]byte
	copy(b[:len(b)-slack], frame)
	var s subbands
	end, ok := s.read(h, b[:])
	return ok && end <= 8*len(frame)
}

// crcBits checks the checksum of a frame of Layer I or II, which covers the
// second half of the header and the bits from behind the checksum up to
// end.
func crcBits(frame []byte, end int) bool {
	const start = 8 * (headerSize + 2)
	if end < start || end > 8*len(frame) {
		return false
	}
	crc := crc16(0xffff, frame[2:headerSize])
	crc = crc16(crc, frame[headerSize+2:end/8])
	if n := end % 8; n != 0 {
		c := frame[end/8]
		for i := range n {
			bit := uint16(c>>(7-i)) & 1
			if crc>>15 != bit {
				crc = crc<<1 ^ 0x8005
			} else {
				crc <<= 1
			}
		}
	}
	return uint16(frame[headerSize])<<8|uint16(frame[headerSize+1]) == crc
}

// layer12Tables holds the factor of each quantizer and of each scale factor
// index.
type layer12Tables struct {
	step  [grouped9 + 1]float64 // 2 divided by the number of levels
	scale [64]float64           // 2 to the power of 1-index/3
}

var getLayer12 = sync.OnceValue(func() *layer12Tables {
	t := new(layer12Tables)
	for q := 2; q <= 16; q++ {
		t.step[q] = 2 / float64(int(1)<<q-1)
	}
	t.step[grouped3], t.step[grouped5], t.step[grouped9] = 2./3, 2./5, 2./9
	for i := range t.scale {
		t.scale[i] = math.Exp2(1 - float64(i)/3)
	}
	return t
})

// frame12 is decoder.frame for Layers I and II.
func (d *decoder) frame12(h *header, frame []byte, checkCRC bool) bool {
	n := copy(d.main[:len(d.main)-slack], frame)
	clear(d.main[n:min(max(n, layer12MaxHeader)+slack, len(d.main))])
	s := &d.sub
	end, ok := s.read(h, d.main[:])
	ok = ok && end <= 8*len(frame)
	if ok && checkCRC && h.crc {
		ok = crcBits(frame, s.check)
	}
	if !ok {
		d.silence12(h)
		return false
	}

	channels, _ := h.counts()
	t := getLayer12()
	// The factor of each subband, channel and part.
	var mul [3][32][2]float32
	for sb := range s.bands {
		for ch := range channels {
			if q := s.quant[sb][ch]; q != 0 {
				for p := range 3 {
					mul[p][sb][ch] = float32(t.step[q] * t.scale[s.scale[sb][ch][p]])
				}
			}
		}
	}

	// Read the bit where the samples begin: behind the scale factors.
	groups := 1 // samples per subband in a group
	if h.layer == 2 {
		groups = 3
	}
	bits := 0
	for sb := range s.bands {
		for ch := range channels {
			if ch == 1 && sb >= s.bound {
				continue
			}
			bits += 12 * groupBits(h.layer, s.quant[sb][ch])
		}
	}
	r := bitReader{d.main[:], end - bits}

	// The synthesis filter takes up to 18 time slots at once: a Layer II
	// frame is two times 18, one of Layer I has 12.
	slots := 12
	if h.layer == 2 {
		slots = 18
	}
	blocks := h.samples / 32 / slots
	loud := false
	for block := range blocks {
		clear(d.x[0][:])
		clear(d.x[1][:])
		for at := 0; at < slots; at += groups {
			part := (block*slots + at) / 12 // of Layer II
			if h.layer == 1 {
				part = 0
			}
			m := &mul[part]
			for sb := range s.bands {
				for ch := range channels {
					if ch == 1 && sb >= s.bound {
						break
					}
					q := int(s.quant[sb][ch])
					if q == 0 {
						continue
					}
					var v [3]int // twice the distance from the middle is what counts
					switch {
					case h.layer == 1:
						v[0] = r.get(q) - (1<<(q-1) - 1)
					case q >= grouped3:
						levels, size := 3, 5
						if q == grouped5 {
							levels, size = 5, 7
						} else if q == grouped9 {
							levels, size = 9, 10
						}
						c := r.get(size)
						for i := range v {
							v[i] = c%levels - levels/2
							c /= levels
						}
					default:
						for i := range v {
							v[i] = r.get(q) - (1<<(q-1) - 1)
						}
					}
					// Above the bound both channels have these samples,
					// each with its own scale factor.
					for c := ch; c < channels; c++ {
						x := d.x[c][18*sb+at:][:groups]
						for i := range x {
							x[i] = float32(v[i]) * m[sb][c]
						}
						if sb < s.bound {
							break
						}
					}
				}
			}
		}
		loud = d.output(channels, block, slots) || loud
	}
	return !loud
}

// groupBits returns the bits that one group of samples of a subband takes.
func groupBits(layer int, q uint8) int {
	switch {
	case layer == 1:
		return int(q)
	case q == grouped3:
		return 5
	case q == grouped5:
		return 7
	case q == grouped9:
		return 10
	}
	return 3 * int(q)
}

// output runs the synthesis filter over slots time slots in d.x and puts
// them in granule g of d.pcm. It returns true if they were too loud.
func (d *decoder) output(channels, g, slots int) bool {
	pcm := d.pcm[g*2*granule:][:2*32*slots]
	for ch := range channels {
		d.synth(ch, g, slots)
	}
	if channels == 1 {
		// As for Layer III, see decoder.frame.
		for i := range d.history[1] {
			clear(d.history[1][i][:15])
		}
		for i := 0; i < len(pcm); i += 2 {
			pcm[i+1] = pcm[i]
		}
	}
	return mute(pcm)
}

// silence12 is decoder.silence for Layers I and II.
func (d *decoder) silence12(h *header) bool {
	slots := 12
	if h.layer == 2 {
		slots = 18
	}
	clear(d.x[0][:])
	clear(d.x[1][:])
	good := true
	for block := range h.samples / 32 / slots {
		good = !d.output(2, block, slots) && good
	}
	return good
}
