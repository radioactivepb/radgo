package vorbis

import (
	"bytes"
	"math/bits"
	"math/rand/v2"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/pktdur"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

// bitWriter is the opposite of bitReader.
type bitWriter struct {
	b []byte
	n uint // bits used of the last byte, 0 for all
}

func (w *bitWriter) put(v uint64, k int) {
	for ; k > 0; k-- {
		if w.n == 0 {
			w.b = append(w.b, 0)
		}
		w.b[len(w.b)-1] |= byte(v&1) << w.n
		v >>= 1
		w.n = (w.n + 1) & 7
	}
}

func (w *bitWriter) bytes(s string) {
	for _, c := range []byte(s) {
		w.put(uint64(c), 8)
	}
}

// synth writes streams with random headers that use every feature of the
// format. All codes are complete, so random bits are valid packets.
type synth struct {
	*rand.Rand
	channels int
	rate     int
	blocks   [2]int // as powers of two
	modes    []bool // long or not
	// whole says that packets do not end early. Without it there is no residue
	// of kind 0: libvorbis drops a partition of it that is not complete.
	whole bool

	books []synthBook
}

type synthBook struct {
	entries, dims int
	vectors       bool
}

func newSynth(seed uint64, channels int) *synth {
	s := &synth{Rand: rand.New(rand.NewPCG(seed, 7)), channels: channels, rate: 44100}
	s.blocks[0] = 6 + s.IntN(6)
	s.blocks[1] = s.blocks[0] + s.IntN(14-s.blocks[0])
	if s.whole = seed&1 != 0; s.whole { // smaller, as the packets are long
		s.blocks[0] = min(s.blocks[0], 9)
		s.blocks[1] = min(s.blocks[1], 10)
	}
	return s
}

func (s *synth) ident() []byte {
	var w bitWriter
	w.bytes("\x01vorbis")
	w.put(0, 32)
	w.put(uint64(s.channels), 8)
	w.put(uint64(s.rate), 32)
	w.put(0, 96)
	w.put(uint64(s.blocks[0]), 4)
	w.put(uint64(s.blocks[1]), 4)
	w.put(1, 8)
	return w.b
}

func comments() []byte { return []byte("\x03vorbis\x04\x00\x00\x00test\x00\x00\x00\x00\x01") }

// lengths returns the codeword lengths of a random complete code.
func (s *synth) lengths(n int) []int {
	ls := []int{0}
	for len(ls) < n {
		i := s.IntN(len(ls))
		if s.IntN(3) == 0 {
			i = len(ls) - 1 // long codewords
		}
		if ls[i] < 32 {
			ls[i]++
			ls = append(ls, ls[i])
		}
	}
	s.Shuffle(n, func(i, j int) { ls[i], ls[j] = ls[j], ls[i] })
	if n == 1 {
		ls[0] = 1
	}
	return ls
}

func packFloat(mantissa int, exp int) uint64 {
	v := uint64(0)
	if mantissa < 0 {
		v, mantissa = 1<<31, -mantissa
	}
	return v | uint64(exp+788)<<21 | uint64(mantissa)
}

// book adds a codebook and returns its number. Its values are at most
// about size, a power of two.
func (s *synth) book(w *bitWriter, entries, dims int, vectors bool, size int) int {
	w.put(0x564342, 24)
	w.put(uint64(dims), 16)
	w.put(uint64(entries), 24)
	ls := s.lengths(entries)
	switch s.IntN(3) {
	case 0: // ordered
		w.put(1, 1)
		var count [34]int
		low := 33
		for _, l := range ls {
			count[l]++
			low = min(low, l)
		}
		w.put(uint64(low-1), 5)
		for left := entries; left > 0; low++ {
			w.put(uint64(count[low]), bits.Len(uint(left)))
			left -= count[low]
		}
	case 1:
		w.put(0, 2)
		for _, l := range ls {
			w.put(uint64(l-1), 5)
		}
	default: // sparse, but all are used, or the numbers would not be known
		w.put(2, 2)
		for _, l := range ls {
			w.put(uint64(l-1)<<1|1, 6)
		}
	}
	if !vectors {
		w.put(0, 4)
	} else {
		lookup := 1 + s.IntN(2)
		w.put(uint64(lookup), 4)
		width := 1 + s.IntN(8)
		w.put(packFloat(-(1<<20), size-20), 32)
		w.put(packFloat(1<<20, size-20-width+1), 32)
		w.put(uint64(width-1), 4)
		w.put(uint64(s.IntN(8)/7), 1)
		n := entries * dims
		if lookup == 1 {
			n = lookupValues(entries, dims)
		}
		for range n {
			w.put(s.Uint64(), width)
		}
	}
	s.books = append(s.books, synthBook{entries, dims, vectors})
	return len(s.books) - 1
}

func (s *synth) setup() []byte {
	var books, w bitWriter
	s.books = nil
	numbers := func(top int) int { return s.book(&books, 1+s.IntN(top), 1+s.IntN(3), s.IntN(2) == 0, 0) }

	w.put(uint64(1), 6) // two time domain transforms
	w.put(0, 32)

	floors := 1 + s.IntN(3)
	w.put(uint64(floors-1), 6)
	for range floors {
		if s.IntN(3) == 0 {
			w.put(0, 16)
			order := 1 + s.IntN(12)
			w.put(uint64(order), 8)
			w.put(uint64(s.rate), 16)
			w.put(uint64(20+s.IntN(300)), 16)
			w.put(uint64(1+s.IntN(10)), 6)
			w.put(uint64(1+s.IntN(60)), 8)
			n := 1 + s.IntN(3)
			w.put(uint64(n-1), 4)
			for range n {
				w.put(uint64(s.book(&books, 2+s.IntN(60), 1+s.IntN(4), true, 1)), 8)
			}
			continue
		}
		w.put(1, 16)
		points, classes := 0, 1+s.IntN(4)
		dims := make([]int, classes)
		for i := range dims {
			dims[i] = 1 + s.IntN(8)
		}
		var parts []int
		half := s.blocks[1] - 1
		width := max(half-s.IntN(3), 5)
		if s.IntN(4) == 0 {
			width = min(half+1, 13)
		}
		most := min(63, 1<<width-1)
		for i := 0; len(parts) < 31; i++ {
			c := i
			if i >= classes {
				c = s.IntN(classes)
			}
			if points += dims[c]; points > most || i >= classes && s.IntN(8) == 0 {
				points -= dims[c]
				break
			}
			parts = append(parts, c)
		}
		classes = min(classes, len(parts)) // each of them is in parts
		w.put(uint64(len(parts)), 5)
		for _, c := range parts {
			w.put(uint64(c), 4)
		}
		for i := range classes {
			w.put(uint64(dims[i]-1), 3)
			sub := s.IntN(4)
			w.put(uint64(sub), 2)
			if sub > 0 {
				w.put(uint64(numbers(300)), 8)
			}
			for range 1 << sub {
				if s.IntN(4) == 0 {
					w.put(0, 8)
				} else {
					w.put(uint64(1+numbers(60)), 8)
				}
			}
		}
		w.put(uint64(s.IntN(4)), 2)
		w.put(uint64(width), 4)
		for _, x := range s.Perm(1<<width - 1)[:points] {
			w.put(uint64(x+1), width)
		}
	}

	residues := 1 + s.IntN(4)
	w.put(uint64(residues-1), 6)
	kinds := make([]int, residues)
	for i := range kinds {
		kind := s.IntN(3)
		if !s.whole && kind == 0 {
			kind = 1
		}
		kinds[i] = kind
		w.put(uint64(kind), 16)
		size := []int{1, 2, 4, 8, 12, 16, 32}[s.IntN(7)]
		whole := 1 << (s.blocks[1] - 1)
		unit := 1
		if kind == 2 {
			// The specification allows partitions that do not begin with
			// the first channel, but libvorbis decodes them in another way.
			unit = s.channels
			whole *= unit
			size *= unit
		}
		begin := s.IntN(whole/4+1) / unit * unit
		end := begin + s.IntN(2*whole)
		if s.IntN(2) == 0 {
			begin, end = 0, whole
		}
		w.put(uint64(begin), 24)
		w.put(uint64(end), 24)
		w.put(uint64(size-1), 24)
		classes := 1 + s.IntN(6)
		w.put(uint64(classes-1), 6)
		dims := 1 + s.IntN(3)
		entries := 1
		for range dims {
			entries *= classes
		}
		w.put(uint64(s.book(&books, entries, dims, false, 0)), 8)
		var cascade []int
		for range classes {
			c := s.IntN(8)
			if s.IntN(4) == 0 {
				c |= s.IntN(4) << 3
			}
			cascade = append(cascade, c)
			w.put(uint64(c&7), 3)
			if c>>3 != 0 {
				w.put(1, 1)
				w.put(uint64(c>>3), 5)
			} else {
				w.put(0, 1)
			}
		}
		for _, c := range cascade {
			for ; c != 0; c &= c - 1 {
				dims := 1
				for {
					if dims = 1 + s.IntN(size); size%dims == 0 {
						break
					}
				}
				w.put(uint64(s.book(&books, 1+s.IntN(80), dims, true, -4-s.IntN(4))), 8)
			}
		}
	}

	mappings := 1 + s.IntN(3)
	w.put(uint64(mappings-1), 6)
	for range mappings {
		w.put(0, 16)
		submaps := 1
		if s.IntN(2) == 0 {
			if !slices.Contains(kinds, 2) { // see unit above
				submaps = 1 + s.IntN(3)
			}
			w.put(1, 1)
			w.put(uint64(submaps-1), 4)
		} else {
			w.put(0, 1)
		}
		if s.channels > 1 && s.IntN(3) > 0 {
			steps := 1 + s.IntN(s.channels)
			w.put(1, 1)
			w.put(uint64(steps-1), 8)
			for range steps {
				p := s.Perm(s.channels)
				w.put(uint64(p[0]), bits.Len(uint(s.channels-1)))
				w.put(uint64(p[1]), bits.Len(uint(s.channels-1)))
			}
		} else {
			w.put(0, 1)
		}
		w.put(0, 2)
		if submaps > 1 {
			for range s.channels {
				w.put(uint64(s.IntN(submaps)), 4)
			}
		}
		for range submaps {
			w.put(0, 8)
			w.put(uint64(s.IntN(floors)), 8)
			w.put(uint64(s.IntN(residues)), 8)
		}
	}

	s.modes = make([]bool, 1+s.IntN(5))
	w.put(uint64(len(s.modes)-1), 6)
	for i := range s.modes {
		s.modes[i] = s.IntN(2) == 0
		w.put(uint64(s.IntN(2)), 0)
		if s.modes[i] {
			w.put(1, 1)
		} else {
			w.put(0, 1)
		}
		w.put(0, 32)
		w.put(uint64(s.IntN(mappings)), 8)
	}
	w.put(1, 1)

	if len(s.books) > 256 {
		return s.setup() // too many: try again
	}
	var out bitWriter
	out.bytes("\x05vorbis")
	out.put(uint64(len(s.books)-1), 8)
	for _, part := range []*bitWriter{&books, &w} {
		n := len(part.b) * 8
		if part.n != 0 {
			n -= 8 - int(part.n)
		}
		for i := range n {
			out.put(uint64(part.b[i/8]>>(i%8)), 1)
		}
	}
	return out.b
}

// packets returns audio packets of random bits. The flags for the blocks
// before and after are right.
func (s *synth) packets(n int) (ps [][]byte) {
	mode := make([]int, n+2)
	for i := range mode {
		mode[i] = s.IntN(len(s.modes))
	}
	for i := 1; i <= n; i++ {
		var w bitWriter
		w.put(0, 1)
		w.put(uint64(mode[i]), bits.Len(uint(len(s.modes)-1)))
		if s.modes[mode[i]] {
			for _, j := range []int{i - 1, i + 1} {
				v := uint64(0)
				if s.modes[mode[j]] {
					v = 1
				}
				w.put(v, 1)
			}
		}
		size := 1 + s.IntN(400)
		if s.whole {
			size = 1 << 14 * s.channels
		} else if s.IntN(8) == 0 {
			size = s.IntN(4)
		}
		for range size {
			w.put(s.Uint64(), 8)
		}
		ps = append(ps, w.b)
	}
	return ps
}

// blockOf returns the size of the block in a packet of packets.
func (s *synth) blockOf(p []byte) int {
	mode := int(p[0]>>1) & (1<<bits.Len(uint(len(s.modes)-1)) - 1)
	if s.modes[mode] {
		return 1 << s.blocks[1]
	}
	return 1 << s.blocks[0]
}

// stream returns the track and the packets of a whole random stream.
func (s *synth) stream(t testing.TB, n int) (media.Track, []media.Packet) {
	t.Helper()
	for {
		track, ps := s.tryStream(n)
		// Random coefficients of floor 0 can be the loudest possible sound.
		h, err := ogg.XiphUnlace(track.CodecPrivate)
		if err != nil {
			t.Fatal(err)
		}
		id, err := parseIdent(h[0])
		if err != nil {
			t.Fatal(err)
		}
		x, _, err := parseSetup(h[2], s.channels, limits)
		if err != nil {
			t.Fatal(err)
		}
		d, ok := newDecoder(id, x), true
		for _, p := range ps {
			for len(p.Data) > 2 && !inRange(d, p.Data) {
				for i := range p.Data[2:] { // the mode is in the first two
					p.Data[2+i] = byte(s.Uint32())
				}
				if s.IntN(100) == 0 {
					ok = false
					break
				}
			}
			ok = ok && d.decode(p.Data) == good
		}
		// Containers find the modes from the end of the header, which is
		// not certain.
		sizes := pktdur.NewVorbis(h[0], h[2])
		for _, p := range ps {
			ok = ok && sizes != nil && sizes.Next(p.Data) == p.Duration
		}
		if ok {
			return track, ps
		}
	}
}

// inRange reports whether the first two values of each floor of kind 1 are
// below its range. Random bits can be above when the range is 86, and what a
// decoder makes of that is not defined.
func inRange(d *decoder, p []byte) bool {
	var r bitReader
	r.reset(p)
	r.read(1)
	m := d.setup.modes[r.read(ilog(len(d.setup.modes)-1))]
	if m.long {
		r.read(2)
	}
	for _, mux := range d.setup.mappings[m.mapping].mux {
		f := d.setup.floors[d.setup.mappings[m.mapping].submaps[mux].floor]
		if f, ok := f.(*floor1); ok {
			if peek := r; peek.flag() {
				width := ilog(f.rng - 1)
				if int(peek.read(width)) >= f.rng || int(peek.read(width)) >= f.rng {
					return false
				}
			}
		}
		f.read(&r, &d.floors[0])
	}
	return true
}

func (s *synth) tryStream(n int) (media.Track, []media.Packet) {
	setup := s.setup()
	track := media.Track{
		Kind: media.KindAudio, Codec: media.CodecVorbis, SampleRate: s.rate, Channels: s.channels, Timescale: int64(s.rate),
		CodecPrivate: ogg.XiphLace([][]byte{s.ident(), comments(), setup}),
	}
	var ps []media.Packet
	pos, last := int64(0), 0
	for _, p := range s.packets(n) {
		size := s.blockOf(p)
		d := int64(0)
		if last > 0 {
			d = int64(last/4 + size/4)
		}
		ps = append(ps, media.Packet{PTS: pos, DTS: pos, Duration: d, Key: true, Data: p})
		pos += d
		last = size
	}
	return track, ps
}

// oggFile writes an Ogg file.
func oggFile(t testing.TB, track media.Track, ps []media.Packet, pageSize int) []byte {
	t.Helper()
	var b bytes.Buffer
	w := ogg.NewWriter(&b)
	w.PageSize = pageSize
	id, err := w.AddTrack(track)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		p.Track = id
		if err := w.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
