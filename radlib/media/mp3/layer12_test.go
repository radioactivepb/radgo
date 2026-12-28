package mp3

// An encoder for Layers I and II, which nothing else here writes for Layer
// I: frames with random content, and what they decode to by the formulas of
// ISO 11172-3 sections 2.4.3.2 and 2.4.3.3. Its tables are typed from the
// standard by their numbers of levels, independent of those of the decoder.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"strconv"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/matroska"
)

// levels12 holds the numbers of levels that the values 1 and up of a bit
// allocation field stand for.
var (
	levelsA = []int{3, 7, 15, 31, 63, 127, 255, 511, 1023, 2047, 4095, 8191, 16383, 32767, 65535}
	levelsB = []int{3, 5, 7, 9, 15, 31, 63, 127, 255, 511, 1023, 2047, 4095, 8191, 65535}
	levelsC = []int{3, 5, 7, 9, 15, 31, 65535}
	levelsD = []int{3, 5, 65535}
	levelsE = []int{3, 5, 9, 15, 31, 63, 127, 255, 511, 1023, 2047, 4095, 8191, 16383, 32767}
	levelsF = []int{3, 5, 9, 15, 31, 63, 127}
	levelsG = []int{3, 5, 9}
	levelsH = []int{3, 5, 7, 9, 15, 31, 63, 127, 255, 511, 1023, 2047, 4095, 8191, 16383}
)

// stream12 is a stream of Layer I or II.
type stream12 struct {
	rng                  *rand.Rand
	layer, version, rate int
	mono, crc            bool
	noJoint              bool
	free                 int // the frame size of a free format without padding, or 0
	kbit                 int // index of the bit rate, or 0 for a random one
	frames               int

	out    []byte
	starts []int
	want   []float64
	used   map[int]bool // levels
}

func newStream12(seed uint64, layer, version, rate, frames int) *stream12 {
	return &stream12{rng: rand.New(rand.NewPCG(seed, 12)), layer: layer, version: version, rate: rate, frames: frames, used: map[int]bool{}}
}

// levels returns the field sizes and levels of each subband.
func (s *stream12) levels(hz, kbit, channels int) (bits []int, levels [][]int) {
	add := func(n, b int, l []int) {
		for range n {
			bits, levels = append(bits, b), append(levels, l)
		}
	}
	if s.layer == 1 {
		var all []int
		for b := 2; b <= 15; b++ {
			all = append(all, 1<<b-1)
		}
		add(32, 4, all)
		return
	}
	if s.version != 1 {
		add(4, 4, levelsH)
		add(7, 3, levelsF)
		add(19, 2, levelsG)
		return
	}
	per := kbit / channels
	if s.free != 0 {
		per = 192
	}
	limit := 30
	switch {
	case per <= 48 && hz != 32000:
		limit = 8
	case per <= 48:
		limit = 12
	case hz == 48000 || per <= 80:
		limit = 27
	}
	if limit <= 12 {
		add(2, 4, levelsE)
		add(limit-2, 3, levelsF)
		return
	}
	add(3, 4, levelsA)
	add(8, 4, levelsB)
	add(12, 3, levelsC)
	add(limit-23, 2, levelsD)
	return
}

// content is what a frame holds for one subband and channel.
type content struct {
	code    int // of the bit allocation
	levels  int
	share   int
	factor  [3]int
	samples [36]int // codes, 0 to levels-1
}

// sampleBits is what the samples of one subband take in a frame.
func (s *stream12) sampleBits(levels int) int {
	switch {
	case levels == 0:
		return 0
	case s.layer == 2 && levels == 3:
		return 12 * 5
	case s.layer == 2 && levels == 5:
		return 12 * 7
	case s.layer == 2 && levels == 9:
		return 12 * 10
	}
	n := 0
	for 1<<n <= levels {
		n++
	}
	if s.layer == 1 {
		return 12 * n
	}
	return 36 * n
}

// factorBits is what the scale factors of one subband and channel take.
func (s *stream12) factorBits(share int) int {
	if s.layer == 1 {
		return 6
	}
	return 2 + []int{18, 12, 6, 12}[share]
}

// encode makes the frames.
func (s *stream12) encode() []byte {
	hz := []int{44100, 48000, 32000}[s.rate] >> (s.version - 1)
	channels := 2
	if s.mono {
		channels = 1
	}
	samples := 384
	if s.layer == 2 {
		samples = 1152
	}
	var v [2][1024]float64
	s.out, s.starts, s.want = nil, nil, nil
	for range s.frames {
		br, pad := s.kbit, s.rng.IntN(2)
		if br == 0 && s.free == 0 {
			br = 1 + s.rng.IntN(14)
		}
		kbit := bitRates[min(s.version, 2)-1][s.layer-1][br]
		var size int
		switch {
		case s.free != 0:
			size = s.free + pad
			if s.layer == 1 {
				size = s.free + 4*pad
			}
		case s.layer == 1:
			size = (12000*kbit/hz + pad) * 4
		default:
			size = 144000*kbit/hz + pad
		}
		mode, ext := 3, 0
		if !s.mono {
			mode, ext = s.rng.IntN(3), s.rng.IntN(4)
			if s.noJoint && mode == 1 {
				mode = 0
			}
		}
		bits, levels := s.levels(hz, kbit, channels)
		bound := len(bits)
		if mode == 1 {
			bound = min(4*ext+4, bound)
		}

		// Choose the allocation: subbands until the frame is full.
		var c [32][2]content
		used := 32
		if s.crc {
			used += 16
		}
		for sb, b := range bits {
			used += b * channels
			if sb >= bound {
				used -= b
			}
		}
		if used > 8*size { // the bit rate is too low to be of use
			panic("frame too small")
		}
		greed := s.rng.IntN(100)
		for range 200 {
			if s.rng.IntN(100) > greed+20 {
				continue
			}
			sb, ch := s.rng.IntN(len(bits)), s.rng.IntN(channels)
			if sb >= bound {
				ch = 0
			}
			if c[sb][ch].code != 0 {
				continue
			}
			x := content{code: 1 + s.rng.IntN(len(levels[sb])), share: s.rng.IntN(4)}
			x.levels = levels[sb][x.code-1]
			more := s.sampleBits(x.levels) + s.factorBits(x.share)
			if sb >= bound {
				more += s.factorBits(x.share) // the second channel
			}
			if used+more <= 8*size {
				used += more
				c[sb][ch] = x
				s.used[x.levels] = true
				if sb >= bound {
					c[sb][1] = x
				}
			}
		}

		// The values.
		parts := 1
		if s.layer == 2 {
			parts = 3
		}
		for sb := range bits {
			for ch := range channels {
				x := &c[sb][ch]
				if x.levels == 0 {
					continue
				}
				for p := range 3 {
					x.factor[p] = 6 + s.rng.IntN(57)
				}
				if s.layer == 1 {
					x.share = 2
				}
				switch x.share {
				case 1:
					x.factor[1] = x.factor[0]
				case 2:
					x.factor[1], x.factor[2] = x.factor[0], x.factor[0]
				case 3:
					x.factor[2] = x.factor[1]
				}
				if ch == 1 && sb >= bound {
					x.samples = c[sb][0].samples
					continue
				}
				for i := range x.samples {
					x.samples[i] = s.rng.IntN(x.levels)
				}
			}
		}

		// Write the frame.
		w := &bitWriter{}
		b1 := byte(0xf1) | byte(4-s.layer)<<1
		if s.version == 1 {
			b1 |= 8
		}
		if s.crc {
			b1 &^= 1
		}
		head := []byte{0xff, b1, byte(br)<<4 | byte(s.rate)<<2 | byte(pad)<<1, byte(mode<<6 | ext<<4)}
		for sb, b := range bits {
			for ch := range channels {
				if ch == 1 && sb >= bound {
					continue
				}
				w.put(c[sb][ch].code, b)
			}
		}
		if s.layer == 2 {
			for sb := range bits {
				for ch := range channels {
					if c[sb][ch].levels != 0 {
						w.put(c[sb][ch].share, 2)
					}
				}
			}
		}
		protected := len(w.b)
		for sb := range bits {
			for ch := range channels {
				x := &c[sb][ch]
				if x.levels == 0 {
					continue
				}
				switch {
				case s.layer == 1 || x.share == 2:
					w.put(x.factor[0], 6)
				case x.share == 0:
					w.put(x.factor[0], 6)
					w.put(x.factor[1], 6)
					w.put(x.factor[2], 6)
				case x.share == 1:
					w.put(x.factor[0], 6)
					w.put(x.factor[2], 6)
				default:
					w.put(x.factor[0], 6)
					w.put(x.factor[1], 6)
				}
			}
		}
		group := 1
		if s.layer == 2 {
			group = 3
		}
		for at := 0; at < 12*group; at += group {
			for sb := range bits {
				for ch := range channels {
					x := &c[sb][ch]
					if x.levels == 0 || ch == 1 && sb >= bound {
						continue
					}
					if group == 3 && (x.levels == 3 || x.levels == 5 || x.levels == 9) {
						code := x.samples[at] + x.levels*x.samples[at+1] + x.levels*x.levels*x.samples[at+2]
						w.put(code, map[int]int{3: 5, 5: 7, 9: 10}[x.levels])
						continue
					}
					for i := range group {
						w.put(x.samples[at+i], s.sampleBits(x.levels)/(12*group))
					}
				}
			}
		}
		if s.crc {
			// The checksum, bit by bit, of bytes 2 and 3 and the protected
			// bits.
			crc := uint16(0xffff)
			all := &bitWriter{}
			all.put(int(head[2]), 8)
			all.put(int(head[3]), 8)
			all.b = append(all.b, w.b[:protected]...)
			for _, bit := range all.b {
				if byte(crc>>15) != bit {
					crc = crc<<1 ^ 0x8005
				} else {
					crc <<= 1
				}
			}
			head = binary.BigEndian.AppendUint16(head, crc)
		}
		frame := append(head, w.bytes()...)
		if len(frame) > size {
			panic("frame too long")
		}
		s.starts = append(s.starts, len(s.out))
		s.out = append(s.out, frame...)
		s.out = append(s.out, make([]byte, size-len(frame))...)

		// Decode it by the formulas.
		start := len(s.want)
		s.want = append(s.want, make([]float64, samples*channels)...)
		for t := range samples / 32 {
			for ch := range channels {
				var sub [32]float64
				for sb := range bits {
					x := &c[sb][ch]
					if x.levels == 0 {
						continue
					}
					// The code, with its first bit turned around, as a
					// fraction, then C*(s+D) of table B.4 or 2.4.3.2.
					nb := 0
					for 1<<nb < x.levels {
						nb++
					}
					frac := float64(x.samples[t])/float64(int(1)<<(nb-1)) - 1
					var mul, add float64
					switch {
					case x.levels == 1<<nb-1:
						mul, add = float64(int(1)<<nb)/float64(x.levels), 1/float64(int(1)<<(nb-1))
					case x.levels == 5:
						mul, add = 8./5, 0.5
					case x.levels == 9:
						mul, add = 16./9, 0.5
					default:
						panic("levels")
					}
					sub[sb] = mul * (frac + add) * math.Pow(2, 1-float64(x.factor[t/12*(parts/3)])/3)
				}
				copy(v[ch][64:], v[ch][:960])
				for i := range 64 {
					v[ch][i] = 0
					for k := range 32 {
						v[ch][i] += cosines[(16+i)*(2*k+1)&127] * sub[k]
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
					s.want[start+(32*t+j)*channels+ch] = sum
				}
			}
		}
	}
	s.starts = append(s.starts, len(s.out))
	return s.out
}

// goodKbit returns an index of the bit rate at which random frames of the
// stream have room.
func goodKbit(rng *rand.Rand, layer, version int, mono bool) int {
	for {
		br := 1 + rng.IntN(14)
		kbit := bitRates[min(version, 2)-1][layer-1][br]
		switch {
		case layer == 2 && !mono && kbit < 64, layer == 2 && mono && kbit > 192 && version == 1:
		case layer == 1 && version == 1 && !mono && kbit < 64:
		default:
			return br
		}
	}
}

// compare12 decodes the stream and compares it with what it must give.
func compare12(t *testing.T, name string, s *stream12, b []byte) []float32 {
	t.Helper()
	got, errs := decodeAll(t, open(t, bytes.NewReader(b)))
	if errs != 0 || len(got) != len(s.want) {
		t.Fatalf("%s: %d errors, %d samples, want %d", name, errs, len(got), len(s.want))
	}
	peak, top, at := 1.0, 0.0, 0
	for j, v := range s.want {
		peak = max(peak, math.Abs(v))
		if d := math.Abs(float64(got[j]) - v); d > top {
			top, at = d, j
		}
	}
	if top > 4e-6*peak {
		t.Errorf("%s: sample %d of %d is %v, want %v (peak %v)", name, at, len(s.want), got[at], s.want[at], peak)
	}
	return got
}

// matroska12 puts the frames in a Matroska file, one in each packet.
func matroska12(t *testing.T, s *stream12) []byte {
	t.Helper()
	var out bytes.Buffer
	w := matroska.NewWriter(&out)
	hz := []int{44100, 48000, 32000}[s.rate] >> (s.version - 1)
	channels := 2
	if s.mono {
		channels = 1
	}
	id, err := w.AddTrack(media.Track{Kind: media.KindAudio, Codec: "A_MPEG/L" + strconv.Itoa(s.layer), Timescale: int64(hz), SampleRate: hz, Channels: channels})
	if err != nil {
		t.Fatal(err)
	}
	samples := int64(384)
	if s.layer == 2 {
		samples = 1152
	}
	for i := range s.frames {
		if err := w.WritePacket(media.Packet{Track: id, PTS: int64(i) * samples, DTS: int64(i) * samples, Duration: samples, Key: true, Data: s.out[s.starts[i]:s.starts[i+1]]}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// TestLayer12Decode compares streams with random content with the formulas
// of the standard, and seeks in them.
func TestLayer12Decode(t *testing.T) {
	used := [2]map[int]bool{{}, {}}
	for layer := 1; layer <= 2; layer++ {
		for version := 1; version <= 2; version++ {
			for rate := range 3 {
				for i := range 6 {
					name := fmt.Sprintf("layer %d, MPEG %d, rate %d, stream %d", layer, version, rate, i)
					s := newStream12(uint64(layer*1000+version*100+rate*10+i), layer, version, rate, few(40))
					s.mono = i%3 == 0
					s.crc = i%2 == 1
					s.kbit = goodKbit(s.rng, layer, version, s.mono)
					if i == 5 {
						s.kbit, s.free = 0, 900+4*rate
					}
					b := s.encode()
					pcm := compare12(t, name, s, b)
					for l := range s.used {
						used[layer-1][l] = true
					}
					if i < 4 || i == 5 {
						got, damaged := checkFile(t, b, 8)
						same(t, name, got, pcm)
						if damaged != 0 {
							t.Errorf("%s: %d errors", name, damaged)
						}
					}
				}
			}
		}
	}
	if !testing.Short() && !slow && (len(used[0]) != 14 || len(used[1]) != 17) {
		t.Errorf("only %d and %d numbers of levels were used", len(used[0]), len(used[1]))
	}
}

// TestLayer12Damage changes bits that the checksum covers, and takes frames
// apart.
func TestLayer12Damage(t *testing.T) {
	for layer := 1; layer <= 2; layer++ {
		s := newStream12(uint64(layer), layer, 1, 0, 40)
		s.crc, s.kbit = true, 12
		b := s.encode()
		want := compare12(t, "whole", s, b)
		size := 384 * 2
		if layer == 2 {
			size = 1152 * 2
		}
		for _, at := range []int{2*8 + 6, 6 * 8, 7*8 + 3, 4 * 8} { // header, allocation, checksum
			bad := bytes.Clone(b)
			bad[s.starts[20]+at/8] ^= 0x80 >> (at % 8)
			got, damaged := decodeAll(t, open(t, bytes.NewReader(bad)))
			if damaged == 0 || len(got) != len(want) && at >= 4*8 {
				t.Errorf("layer %d, bit %d: %d errors, %d samples of %d", layer, at, damaged, len(got), len(want))
				continue
			}
			if at < 4*8 {
				continue
			}
			same(t, "before", got[:20*size], want[:20*size])
			same(t, "behind", got[23*size:], want[23*size:])
		}
		// Cut anywhere.
		for n := s.starts[8]; n < s.starts[10]; n += 7 {
			got, _ := decodeAll(t, open(t, bytes.NewReader(b[:n])))
			if len(got) != min(9, len(got)/size)*size || len(got) < 8*size {
				t.Fatalf("layer %d cut at %d: %d samples", layer, n, len(got))
			}
		}
		// A frame that asks for more than it has.
		bad := bytes.Clone(b)
		for i := s.starts[20] + 6; i < s.starts[20]+20; i++ {
			bad[i] = 0xff
		}
		bad[s.starts[20]+1] |= 1 // no checksum
		if _, damaged := decodeAll(t, open(t, bytes.NewReader(bad))); damaged == 0 {
			t.Errorf("layer %d: too much in a frame and no error", layer)
		}
	}
}

// TestLayer12Refused has what is left that is refused.
func TestLayer12Refused(t *testing.T) {
	// MPEG-2.5 has no Layer II.
	frame := make([]byte, 144000*64/11025)
	copy(frame, "\xff\xe5\x80\x00") // 64 kbit/s at 11025 Hz
	file := bytes.Repeat(frame, 10)
	for _, b := range [][]byte{file, append([]byte("junk"), file...)} {
		if _, err := NewReader(bytes.NewReader(b), nil); !errors.Is(err, ErrUnsupported) || !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("MPEG-2.5: %v", err)
		}
	}
	p := &packets{track: media.Track{ID: 1, Codec: media.CodecMP3}}
	p.list = []media.Packet{{Track: 1, Data: file[:835]}}
	if _, err := NewTrackReader(p, 0, nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("MPEG-2.5 track: %v", err)
	}

	// Another layer later ends the stream.
	two := newStream12(5, 2, 1, 0, 20)
	two.kbit = 8
	one := newStream12(6, 1, 1, 0, 20)
	one.kbit = 8
	three := newSynth(7, 1, 0, 20).encode()
	a, c := two.encode(), one.encode()
	for name, b := range map[string][]byte{"II then III": append(bytes.Clone(a), three...), "III then II": append(bytes.Clone(three), a...), "II then I": append(bytes.Clone(a), c...)} {
		r := open(t, bytes.NewReader(b))
		buf := make([]float32, 4096)
		n := 0
		for {
			k, err := r.ReadFloat32(buf)
			if n += k; err != nil {
				if name == "II then I" {
					// Layer I is not looked for behind other data.
					if err != io.EOF && !errors.Is(err, audio.ErrDamaged) {
						t.Errorf("%s: %v", name, err)
					}
					if errors.Is(err, audio.ErrDamaged) {
						continue
					}
				} else if !errors.Is(err, ErrUnsupported) {
					t.Errorf("%s: %v", name, err)
				}
				break
			}
		}
		if n != 20*1152*2 {
			t.Errorf("%s: %d samples", name, n)
		}
	}
}

// TestLayer12Track reads Layer II from the packets of a container, with
// the names that media/mp4 and media/matroska give such tracks.
func TestLayer12Track(t *testing.T) {
	s := newStream12(30, 2, 2, 1, 30)
	s.kbit = 12
	b := s.encode()
	want, _ := decodeAll(t, open(t, bytes.NewReader(b)))
	for _, codec := range []string{media.CodecMP3, "A_MPEG/L2"} {
		p := &packets{track: media.Track{ID: 3, Kind: media.KindAudio, Codec: codec, Timescale: 24000}}
		for i := range 30 {
			p.list = append(p.list, media.Packet{Track: 3, PTS: int64(i) * 1152, Data: b[s.starts[i]:s.starts[i+1]]})
		}
		r, err := NewTrackReader(p, 0, nil)
		if err != nil {
			t.Fatal(codec, err)
		}
		got, damaged := decodeAll(t, r)
		if damaged != 0 {
			t.Errorf("%s: %d errors", codec, damaged)
		}
		same(t, codec, got, want)
	}
	// Id 0 is the MP3 track if there is one.
	tracks := []media.Track{{ID: 1, Codec: "A_MPEG/L1"}, {ID: 2, Codec: media.CodecMP3}, {ID: 3, Codec: "A_MPEG/L2"}}
	for id, want := range []int{2, 1, 2, 3} {
		if got, ok := pickTrack(tracks, id); !ok || got.ID != want {
			t.Errorf("track %d: %d", id, got.ID)
		}
	}
	if got, ok := pickTrack(tracks[:1], 0); !ok || got.ID != 1 {
		t.Errorf("only Layer I: %d", got.ID)
	}
}

// TestLayer2File compares a file of FFmpeg's encoder, and a track of one,
// with what was encoded.
func TestLayer2File(t *testing.T) {
	const delay = 481 // of an encoder and a decoder of Layer II together
	file := testFile(t, "layer2.mp2")
	r := open(t, bytes.NewReader(file))
	if f := r.Format(); f.SampleRate != 44100 || f.Channels != 2 {
		t.Errorf("format %+v", f)
	}
	pcm, damaged := checkFile(t, file, 40)
	if len(pcm) != 2*39*1152 || damaged != 0 {
		t.Fatalf("%d samples, %d errors", len(pcm)/2, damaged)
	}
	lineUp(t, pcm[2*delay:][:2*44100-2*delay], 44100, 2, 0.02)

	d, err := matroska.NewReader(bytes.NewReader(testFile(t, "layer2.mka")))
	if err != nil {
		t.Fatal(err)
	}
	if c := d.Tracks()[0].Codec; c != "A_MPEG/L2" {
		t.Fatalf("codec %q", c)
	}
	tr, err := NewTrackReader(d, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	// FFmpeg hides the delay in Matroska.
	all, damaged := decodeAll(t, tr)
	if len(all) != 2*(21*1152-delay) || damaged != 0 {
		t.Fatalf("track: %d samples, %d errors", len(all)/2, damaged)
	}
	lineUp(t, all[:2*24000], 48000, 2, 0.02)
	for _, pos := range []int64{20000, 0, 1151, 1152, 5000} {
		checkSeek(t, tr, all, pos)
	}
}

// seeds12 are streams of Layers I and II for the fuzz tests.
func seeds12() (all [][]byte) {
	for layer := 1; layer <= 2; layer++ {
		for _, mono := range []bool{false, true} {
			s := newStream12(uint64(layer), layer, 1, 0, 8)
			s.mono, s.crc, s.kbit = mono, mono, 8
			all = append(all, s.encode())
		}
	}
	free := newStream12(9, 2, 1, 1, 8)
	free.free = 500
	return append(all, free.encode())
}
