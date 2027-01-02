package vorbis

import (
	"bytes"
	"errors"
	"io"
	"math"
	"math/bits"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

// memFile is an io.WriteSeeker in memory.
type memFile struct {
	b   []byte
	pos int
}

func (m *memFile) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += int64(m.pos)
	case io.SeekEnd:
		off += int64(len(m.b))
	}
	m.pos = int(off)
	return off, nil
}

func (m *memFile) Write(p []byte) (int, error) {
	if n := m.pos + len(p); n > len(m.b) {
		m.b = append(m.b, make([]byte, n-len(m.b))...)
	}
	m.pos += copy(m.b[m.pos:], p)
	return len(p), nil
}

// mkvFile writes a Matroska file.
func mkvFile(t testing.TB, track media.Track, ps []media.Packet) []byte {
	t.Helper()
	out := &memFile{}
	w := matroska.NewWriter(out)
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
	return out.b
}

func openMKV(t testing.TB, in io.Reader) *Reader {
	t.Helper()
	d, err := matroska.NewReader(in)
	if err != nil {
		t.Fatal(err)
	}
	return trackReader(t, d, nil)
}

func trackReader(t testing.TB, d media.Demuxer, opt *Options) *Reader {
	t.Helper()
	r, err := NewTrackReader(d, 0, opt)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// packetsOf returns what is in an Ogg file of testdata.
func packetsOf(t testing.TB, name string) (media.Track, []media.Packet) {
	t.Helper()
	d, err := ogg.NewReader(bytes.NewReader(readFile(t, name)))
	if err != nil {
		t.Fatal(err)
	}
	var ps []media.Packet
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return d.Tracks()[0], ps
		}
		if err != nil {
			t.Fatal(err)
		}
		ps = append(ps, p)
	}
}

// shift adds to the times of packets.
func shift(ps []media.Packet, by int64) []media.Packet {
	ps = slices.Clone(ps)
	for i := range ps {
		ps[i].PTS += by
		ps[i].DTS += by
	}
	return ps
}

// checkSeek seeks to a position of a sound and compares some of what
// follows, or all of it.
func checkSeek(t *testing.T, name string, r *Reader, want []float32, pos int64, all bool) {
	t.Helper()
	if err := r.SeekFrame(pos); err != nil {
		t.Fatalf("%s: SeekFrame(%d): %v", name, pos, err)
	}
	channels := r.Format().Channels
	want = want[min(pos, int64(len(want)/channels))*int64(channels):]
	buf := make([]float32, 8192*channels)
	for reads := 0; all || reads < 4; reads++ {
		n, err := r.ReadFloat32(buf)
		if err == io.EOF && len(want) == 0 {
			return
		}
		if err != nil || n > len(want) {
			t.Fatalf("%s: from %d, read %d: %d samples, %v; %d are left", name, pos, reads, n, err, len(want))
		}
		if !slices.Equal(buf[:n], want[:n]) {
			d, at := difference(buf[:n], want[:n], false)
			t.Fatalf("%s: from %d, read %d: other samples, by %v at %d", name, pos, reads, d, at)
		}
		want = want[n:]
	}
}

// checkSeeks seeks to places at the start, at the end and in between.
func checkSeeks(t *testing.T, name string, r *Reader, want []float32) {
	t.Helper()
	n := int64(len(want) / r.Format().Channels)
	s := newSynth(uint64(n), 1)
	for i, pos := range []int64{n - 1, 0, 1, n, n + 1, n / 2, n + 100000, 1 << 50, math.MaxInt64, 0} {
		checkSeek(t, name, r, want, pos, i == 1)
	}
	for range 30 {
		checkSeek(t, name, r, want, s.Int64N(n), false)
	}
	if err := r.SeekFrame(-1); err == nil {
		t.Errorf("%s: a negative position is accepted", name)
	}
}

// TestSeek compares what comes after a seek with a decode from the start.
func TestSeek(t *testing.T) {
	mkv, files := 0, uint64(7)
	if os.Getenv("RADLIB_VORBIS_REF") != "" {
		files = 60
	}
	for seed := range files {
		s := newSynth(5000+seed, 1+int(seed%2))
		s.whole = false // smaller packets
		track, ps := s.stream(t, 150)
		// The time 0 of the file is in the middle of the first packets.
		cut := ps[3].PTS + ps[3].Duration/3
		want, _ := decodeAll(t, open(t, oggFile(t, track, ps, 0)))
		all := int64(len(want) / s.channels)
		if all != ps[149].PTS+ps[149].Duration {
			t.Fatalf("%d samples", all)
		}
		for _, c := range []struct {
			name  string
			file  []byte
			first int64 // the first sample that is given out
		}{
			{"ogg", oggFile(t, track, ps, 0), 0},
			{"small pages", oggFile(t, track, ps, 300), 0},
			{"late start", oggFile(t, track, shift(ps, 100000), 2000), 0},
			{"cut start", oggFile(t, track, shift(ps, -cut), 1000), cut},
		} {
			r := open(t, c.file)
			want := want[c.first*int64(s.channels):]
			if r.Length() != int64(len(want)/s.channels) {
				t.Errorf("seed %d, %s: length %d, want %d", seed, c.name, r.Length(), len(want)/s.channels)
			}
			got, damaged := decodeAll(t, r)
			if damaged != 0 || !slices.Equal(got, want) {
				t.Errorf("seed %d, %s: %d samples, want %d; %d errors", seed, c.name, len(got), len(want), damaged)
				continue
			}
			checkSeeks(t, c.name, r, want)
		}
		// Times in ms say the place when the blocks are not too short.
		if 1<<s.blocks[0]/2 < 2*(s.rate/1000+1) {
			continue
		}
		mkv++
		r := openMKV(t, bytes.NewReader(mkvFile(t, track, ps)))
		if d := r.Length() - all; d < -int64(s.rate/200) || d > int64(s.rate/200) {
			t.Errorf("seed %d, mkv: length %d, want %d", seed, r.Length(), all)
		}
		got, damaged := decodeAll(t, r)
		if damaged != 0 || !slices.Equal(got, want) {
			t.Errorf("seed %d, mkv: %d samples, want %d; %d errors", seed, len(got), len(want), damaged)
			continue
		}
		checkSeeks(t, "mkv", r, want)
	}
	if mkv < 2 {
		t.Errorf("only %d Matroska files", mkv)
	}
}

// TestUnusualModes has setup headers whose modes media/ogg gets wrong, since
// it reads them from the end. Its times are then of no use.
func TestUnusualModes(t *testing.T) {
	for _, seed := range []uint64{26, 64, 87} {
		s := newSynth(seed, 1)
		s.whole = false
		track, ps := s.tryStream(30)
		want, _ := decodeAll(t, trackReader(t, &packets{track: track, ps: ps}, nil))
		r := open(t, oggFile(t, track, ps, 500))
		if !r.blind {
			t.Errorf("seed %d: the modes are right", seed)
		}
		got, damaged := decodeAll(t, r)
		if damaged != 0 || len(want)-len(got) > 1<<s.blocks[1] || !slices.Equal(got, want[:len(got)]) {
			t.Errorf("seed %d: %d samples, want %d; %d errors", seed, len(got), len(want), damaged)
			continue
		}
		checkSeeks(t, "unusual modes", r, got)
	}
}

// TestEncoderFiles seeks in the files of an encoder.
func TestEncoderFiles(t *testing.T) {
	for _, name := range []string{"stereo.ogg", "mono.ogg", "surround.ogg", "random2.ogg"} {
		r := open(t, readFile(t, name))
		want, _ := decodeAll(t, r)
		checkSeeks(t, name, r, want)
	}
	r := openMKV(t, bytes.NewReader(readFile(t, "track.webm")))
	want, damaged := decodeAll(t, r)
	if n := len(want) / 2; damaged != 0 || n < 48000 || n > 48000+2048 || r.Length() < 48000-96 || r.Length() > 48000+2048 {
		t.Errorf("WebM: %d samples, %d errors, length %d", n, damaged, r.Length())
	}
	checkSeeks(t, "WebM", r, want)
	// Its sound is at the right place.
	var signal, noise float64
	for i := range 48000 {
		v := left(float64(i) / 48000)
		d := v - float64(want[2*i])
		signal += v * v
		noise += d * d
	}
	if snr := 10 * math.Log10(signal/noise); snr < 12 {
		t.Errorf("WebM: only %.1f dB over the noise", snr)
	}
}

// TestContainerTimes seeks in files whose times are not those of the samples:
// mkvmerge puts several packets in a block, of which only the first has a
// time, and FFmpeg is wrong for a short block after a long one.
func TestContainerTimes(t *testing.T) {
	plain, _ := decodeAll(t, open(t, readFile(t, "mono.ogg")))
	for _, name := range []string{"laced.mka", "laced-ms.mka", "copied.webm"} {
		r := openMKV(t, bytes.NewReader(readFile(t, name)))
		want, damaged := decodeAll(t, r)
		// They do not say where the last packet is cut.
		if damaged != 0 || len(want) < len(plain) || !slices.Equal(want[:len(plain)], plain) {
			t.Errorf("%s: %d samples, want %d; %d errors", name, len(want), len(plain), damaged)
			continue
		}
		checkSeeks(t, name, r, want)
		checkSeek(t, name, r, want, 9000, true)
		if r.times.laced() != (name != "copied.webm") {
			t.Errorf("%s: laced: %v", name, r.times.laced())
		}
	}
}

// noPos is a Seeker that does not say where a packet was.
type noPos struct{ *matroska.Reader }

func (n noPos) ReadPacket() (media.Packet, error) {
	p, err := n.Reader.ReadPacket()
	p.Pos = -1
	return p, err
}

func TestNoPos(t *testing.T) {
	d, err := matroska.NewReader(bytes.NewReader(readFile(t, "copied.webm")))
	if err != nil {
		t.Fatal(err)
	}
	r := trackReader(t, noPos{d}, nil)
	want, _ := decodeAll(t, r)
	checkSeeks(t, "no Pos", r, want)
	if r.times.laced() {
		t.Error("taken for laced")
	}
}

// chain joins Ogg files of random streams with these setups. A stream has n
// packets.
func chain(t testing.TB, n int, setups ...func(s *synth) []byte) []byte {
	var file []byte
	for i, setup := range setups {
		s := newSynth(1, 1)
		s.channels, s.rate, s.blocks = 1, 48000, [2]int{8, 11}
		var b bytes.Buffer
		w := ogg.NewPageWriter(&b)
		headers := [][]byte{s.ident(), comments(), setup(s)}
		for j, p := range append(headers, make([][]byte, n)...) {
			pg := &ogg.Page{Serial: uint32(i + 1), Sequence: uint32(j), Data: p}
			if j >= len(headers) {
				pg.Data = []byte{0} // silence
				pg.Granule = int64(j-len(headers)) * 128
			}
			if j == 0 {
				pg.Flags = ogg.FlagBOS
			}
			if j == len(headers)+n-1 {
				pg.Flags = ogg.FlagEOS
			}
			pg.Segments = append(bytes.Repeat([]byte{255}, len(pg.Data)/255), byte(len(pg.Data)%255))
			if err := w.WritePage(pg); err != nil {
				t.Fatal(err)
			}
		}
		file = append(file, b.Bytes()...)
	}
	return file
}

// largeSetup is a setup header of 66 bytes with as many codebook entries as
// asked for, and a mark to make it differ.
func largeSetup(entries, mark int) func(*synth) []byte {
	return func(*synth) []byte {
		var w bitWriter
		w.bytes("\x05vorbis")
		w.put(0, 8)
		w.put(0x564342, 24)
		w.put(4, 16) // values in a vector
		w.put(uint64(entries), 24)
		length := bits.Len(uint(entries - 1))
		w.put(1, 1) // ordered: all codewords have the same length
		w.put(uint64(length-1), 5)
		w.put(uint64(entries), bits.Len(uint(entries)))
		w.put(1, 4)
		w.put(uint64(mark), 32)
		w.put(0, 32)
		w.put(0, 4)
		w.put(0, 1)
		w.put(0, lookupValues(entries, 4))
		w.put(0, 6+16)
		w.put(0, 6) // a floor of kind 1 without points between the ends
		w.put(1, 16)
		w.put(0, 5+2)
		w.put(8, 4)
		w.put(0, 6) // a residue
		w.put(2, 16)
		w.put(0, 3*24+6+8+3+1)
		w.put(0, 6+16+1+1+2+3*8) // a mapping
		w.put(0, 6+1+16+16+8)    // a mode
		w.put(1, 1)
		return w.b
	}
}

// TestChainedHeaders: the headers of the streams of a chained file cost
// time, and a read must not take long for a file of nothing else.
func TestChainedHeaders(t *testing.T) {
	read := func(file []byte) (samples, most int, err error) {
		r, err := NewReader(bytes.NewReader(file), &Options{Chained: true})
		if err != nil {
			t.Fatal(err)
		}
		at := maxWork
		for buf := make([]float32, 8192); err == nil; {
			var n int
			n, err = r.ReadFloat32(buf)
			samples += n
			most = max(most, at-r.work)
			at = r.work
		}
		return samples, most, err
	}
	var same, different, small []func(*synth) []byte
	for i := range 300 {
		same = append(same, largeSetup(1<<20, 0))
		different = append(different, largeSetup(1<<16, i))
		small = append(small, largeSetup(1<<10, i))
	}
	// One setup is read once.
	if n, most, err := read(chain(t, 1, same...)); n != 0 || err != io.EOF || most > 0 {
		t.Errorf("the same setup: %d samples, %v, work %d", n, err, most)
	}
	// Others end the file when there is no sound.
	if n, _, err := read(chain(t, 1, different...)); n != 0 || !errors.Is(err, ErrTooLarge) {
		t.Errorf("large setups: %d samples, %v", n, err)
	}
	// So do setups that fail only at their end, after the codebooks.
	var broken []func(*synth) []byte
	for i := range 300 {
		broken = append(broken, func(s *synth) []byte {
			b := largeSetup(1<<16, i)(s)
			b[len(b)-1] = 0 // the framing bit
			return b
		})
	}
	sound := []func(*synth) []byte{largeSetup(1<<10, 0)}
	r, err := NewReader(bytes.NewReader(chain(t, 1, append(sound, broken...)...)), &Options{Chained: true})
	if err != nil {
		t.Fatal(err)
	}
	for buf := make([]float32, 8192); err == nil || errors.Is(err, errDamaged); {
		_, err = r.ReadFloat32(buf)
	}
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("broken setups: %v", err)
	}
	// Short pieces of sound with their own setup are fine.
	if n, _, err := read(chain(t, 41, small...)); n != 300*40*128 || err != io.EOF {
		t.Errorf("small setups: %d samples, %v", n, err)
	}
}

// TestManyStreams: a stream of a chained file cost a look at every one
// before it, which took 18 s here.
func TestManyStreams(t *testing.T) {
	testutil.CheckGrowth(t, 1000, 8000, 1.5, func(streams int) func() {
		setups := make([]func(*synth) []byte, streams)
		for i := range setups {
			setups[i] = largeSetup(4, 0)
		}
		file := chain(t, 2, setups...)
		return func() { readChain(t, file, streams*128) }
	})
}

// readChain reads all of a chained file, which has so many samples.
func readChain(t testing.TB, file []byte, want int) {
	t.Helper()
	r, err := NewReader(bytes.NewReader(file), &Options{Chained: true})
	if err != nil {
		t.Fatal(err)
	}
	samples, buf := 0, make([]float32, 8192)
	for err == nil {
		var n int
		n, err = r.ReadFloat32(buf)
		samples += n
	}
	if err != io.EOF || samples != want {
		t.Fatalf("%d samples, %v; want %d", samples, err, want)
	}
}

// TestOtherStreams has packets of an Opus stream that began long before many
// others in a chained file. Each cost a look at all of those.
func TestOtherStreams(t *testing.T) {
	testutil.CheckGrowth(t, 2000, 16000, 1.5, func(streams int) func() {
		b := bytes.NewBuffer(chain(t, 2, largeSetup(4, 0)))
		w := ogg.NewPageWriter(b)
		page := func(serial, seq, flags int, p string) {
			g := &ogg.Page{Serial: uint32(serial), Sequence: uint32(seq), Flags: uint8(flags), Granule: int64(max(seq-1, 0)) * 120, Segments: []byte{byte(len(p))}, Data: []byte(p)}
			if err := w.WritePage(g); err != nil {
				t.Fatal(err)
			}
		}
		for i := range streams {
			page(i+2, 0, ogg.FlagBOS, "OpusHead\x01\x01\x00\x00\x80\xbb\x00\x00\x00\x00\x00")
			page(i+2, 1, 0, "OpusTags\x00\x00\x00\x00\x00\x00\x00\x00")
			page(2, i+2, 0, "\x80\x00")
		}
		for i := range streams {
			page(2, streams+i+2, 0, "\x80\x00")
		}
		b.Write(chain(t, 3, largeSetup(4, 0)))
		file := b.Bytes()
		return func() { readChain(t, file, 128+2*128) }
	})
}

// TestCodecDelay hides samples at the start.
func TestCodecDelay(t *testing.T) {
	track, ps := newSynth(5100, 2).stream(t, 40)
	want, _ := decodeAll(t, open(t, oggFile(t, track, ps, 0)))
	all := int64(len(want) / 2)
	for _, hide := range []int64{1, 700, all - 1, all, all + 5} {
		track.CodecDelay = hide
		p := &packets{track: track, ps: ps}
		got, damaged := decodeAll(t, trackReader(t, p, nil))
		if rest := want[2*min(hide, all):]; damaged != 0 || !slices.Equal(got, rest) {
			t.Errorf("%d are hidden: %d samples, want %d; %d errors", hide, len(got), len(rest), damaged)
		}
	}
	r := openMKV(t, bytes.NewReader(mkvFile(t, media.Track{Kind: track.Kind, Codec: track.Codec, Channels: 2, SampleRate: track.SampleRate,
		Timescale: track.Timescale, CodecPrivate: track.CodecPrivate, CodecDelay: 700}, ps)))
	checkSeeks(t, "mkv", r, want[2*700:])
}

// inMS gives packets times in milliseconds, as Matroska has them.
func inMS(track media.Track, ps []media.Packet) (media.Track, []media.Packet) {
	ms := func(n int64) int64 { return int64(math.Round(float64(n) * 1000 / float64(track.SampleRate))) }
	ps = slices.Clone(ps)
	for i := range ps {
		ps[i].PTS, ps[i].DTS, ps[i].Duration = ms(ps[i].PTS), ms(ps[i].DTS), ms(ps[i].Duration)
	}
	track.Timescale = 1000
	return track, ps
}

// steady returns a stream whose places can be told from times in
// milliseconds.
func steady(t testing.TB, seed uint64, n int) (*synth, media.Track, []media.Packet) {
	for {
		s := newSynth(seed, 2)
		if 1<<s.blocks[0]/2 >= 4*(s.rate/1000+1) {
			track, ps := s.stream(t, n)
			track.ID = 1
			for i := range ps {
				ps[i].Track = 1
			}
			return s, track, ps
		}
		seed += 1000
	}
}

// TestFirstPacketInDelay has files whose delay counts the first packet,
// which gives no samples, as FFmpeg's own encoder has it.
func TestFirstPacketInDelay(t *testing.T) {
	for seed := range uint64(3) {
		_, track, ps := steady(t, 5110+seed, 40)
		r := trackReader(t, &packets{track: track, ps: ps}, nil)
		want, _ := decodeAll(t, r)
		share := ps[1].Duration
		for _, c := range []struct {
			name  string
			apart int64 // the times of the first two packets
			laced bool  // these two are in one block
			share int64
		}{
			{"not counted", 0, false, 0},
			{"FFmpeg", share, false, share},
			{"mkvmerge", int64(r.dec.first / 4), false, share},
			{"mkvmerge with lacing", 0, true, share},
		} {
			for _, hide := range []int64{0, 1, 700} {
				moved := shift(ps, c.apart)
				moved[0].PTS = 0
				for i := range moved {
					moved[i].Pos = int64(100 * (i + 1))
				}
				if c.laced {
					moved[1].Pos = moved[0].Pos
				}
				p := &packets{}
				p.track, p.ps = inMS(track, moved)
				p.track.CodecDelay = c.share + hide
				got, damaged := decodeAll(t, trackReader(t, p, nil))
				if damaged != 0 || !slices.Equal(got, want[2*hide:]) {
					t.Errorf("seed %d, %s, %d more are hidden: %d samples, want %d; %d errors", seed, c.name, hide, len(got)/2, len(want)/2-int(hide), damaged)
				}
			}
		}
	}
}

// TestSeekLaced has several packets in each block, as mkvmerge writes them.
// Only the first one has a good time after a seek.
func TestSeekLaced(t *testing.T) {
	for seed := range uint64(3) {
		_, track, ps := steady(t, 5130+seed, 100)
		r := trackReader(t, &packets{track: track, ps: ps}, nil)
		want, _ := decodeAll(t, r)
		// It counts a quarter of the first packet as sound, and after a split
		// one of the packet before that as well.
		for _, late := range []int{r.dec.first / 4, (r.dec.first + r.dec.id.blocks[1]) / 4} {
			moved := shift(ps, int64(late))
			moved[0].PTS = 0
			p := &seekable{whole: true}
			p.track, p.ps = inMS(track, moved)
			for i := range p.ps {
				first := &p.ps[i-i%8]
				p.ps[i].Pos = int64(1 + i/8)
				if i%8 > 0 {
					p.ps[i].PTS -= min(first.Duration, p.ps[i].PTS-first.PTS)
				}
				if i == 1 {
					p.ps[i].PTS = 0
				}
			}
			for _, read := range []bool{false, true} { // before the first seek
				r = trackReader(t, p, nil)
				if read {
					if got, damaged := decodeAll(t, r); damaged != 0 || !slices.Equal(got, want) {
						t.Fatalf("seed %d: %d samples, want %d; %d errors", seed, len(got), len(want), damaged)
					}
				}
				checkSeeks(t, "laced", r, want)
				p.at = 0
			}
		}
	}
}

// TestNoTimescale has times that say nothing.
func TestNoTimescale(t *testing.T) {
	_, track, ps := steady(t, 5140, 40)
	want, _ := decodeAll(t, trackReader(t, &packets{track: track, ps: ps}, nil))
	for _, scale := range []int64{0, -1} {
		track.Timescale = scale
		r := trackReader(t, &seekable{packets: packets{track: track, ps: ps}}, nil)
		checkSeek(t, "no timescale", r, want, 0, true)
		if err := r.SeekFrame(1000); err != nil {
			t.Error(err)
		}
	}
}

// TestBeforeZero has rounded times that begin before 0, with the first
// packet at a time of its own.
func TestBeforeZero(t *testing.T) {
	_, track, ps := steady(t, 5120, 40)
	want, _ := decodeAll(t, trackReader(t, &packets{track: track, ps: ps}, nil))
	cut := ps[10].PTS + 77
	moved := shift(ps, -cut)
	moved[0].PTS -= ps[1].Duration
	p := &packets{}
	p.track, p.ps = inMS(track, moved)
	got, damaged := decodeAll(t, trackReader(t, p, nil))
	off := int64(len(want)-len(got))/2 - cut
	if most := int64(track.SampleRate/1000 + 1); damaged != 0 || off < -most || off > most || !slices.Equal(got, want[len(want)-len(got):]) {
		t.Errorf("%d samples too few, %d errors", off, damaged)
	}
}

// TestNotSeekable reads a file as a stream.
func TestNotSeekable(t *testing.T) {
	file := readFile(t, "stereo.ogg")
	want, _ := decodeAll(t, open(t, file))
	r, err := NewReader(io.MultiReader(bytes.NewReader(file)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Length() != -1 {
		t.Errorf("length %d", r.Length())
	}
	if err := r.SeekFrame(5); !errors.Is(err, audio.ErrNotSeekable) {
		t.Errorf("SeekFrame: %v", err)
	}
	if got, damaged := decodeAll(t, r); damaged != 0 || !slices.Equal(got, want) {
		t.Errorf("%d samples, want %d; %d errors", len(got), len(want), damaged)
	}
}

// TestChained has streams one after the other, as radio stations send them.
func TestChained(t *testing.T) {
	a, b := readFile(t, "stereo.ogg"), readFile(t, "mono.ogg")
	first, _ := decodeAll(t, open(t, a))
	file := slices.Concat(a, a, a)
	r := open(t, file)
	if got, _ := decodeAll(t, r); r.Length() != 66150 || !slices.Equal(got, first) {
		t.Errorf("without the option: length %d, %d samples", r.Length(), len(got))
	}
	checkSeeks(t, "chained", r, first)

	on := &Options{Chained: true}
	r, err := NewReader(bytes.NewReader(slices.Concat(a, opusFile(t), a, a)), on)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SeekFrame(5); r.Length() != -1 || !errors.Is(err, audio.ErrNotSeekable) {
		t.Errorf("length %d, SeekFrame: %v", r.Length(), err)
	}
	if got, damaged := decodeAll(t, r); damaged != 0 || !slices.Equal(got, slices.Concat(first, first, first)) {
		t.Errorf("%d samples, want %d; %d errors", len(got), 3*len(first), damaged)
	}

	if r, err = NewReader(bytes.NewReader(slices.Concat(a, b)), on); err != nil {
		t.Fatal(err)
	}
	total, buf := 0, make([]float32, 8192)
	for {
		n, err := r.ReadFloat32(buf)
		if total += n; err == nil {
			continue
		}
		if !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) || total != len(first) {
			t.Errorf("another rate: %d samples, %v", total, err)
		}
		if _, again := r.ReadFloat32(buf); again != err {
			t.Errorf("the next read: %v", again)
		}
		break
	}
}

// TestPadding has a last packet that the container says is shorter, as
// Matroska does with DiscardPadding. A difference that can be from rounding
// cuts nothing.
func TestPadding(t *testing.T) {
	_, track, ps := steady(t, 5230, 30)
	want, _ := decodeAll(t, trackReader(t, &packets{track: track, ps: ps}, nil))
	last := len(ps) - 1
	full := ps[last].Duration
	for _, scale := range []int64{1000, 1e9} {
		for _, c := range []struct{ less, cut int64 }{{0, 0}, {1, 0}, {full / 2, full / 2}, {full - 100, full - 100}, {full, 0}} {
			ps := slices.Clone(ps)
			ps[last].Duration -= c.less
			p := &packets{}
			p.track, p.ps = inMS(track, ps)
			if scale != 1000 {
				p.track.Timescale = scale
				for i, x := range ps {
					p.ps[i].PTS, p.ps[i].Duration = int64(media.ToDuration(x.PTS, int64(track.SampleRate))), int64(media.ToDuration(x.Duration, int64(track.SampleRate)))
				}
			}
			got, damaged := decodeAll(t, trackReader(t, p, nil))
			off := int64(len(want)-len(got))/2 - c.cut
			most := int64(0)
			if c.cut > 0 && scale == 1000 {
				most = int64(track.SampleRate)/2000 + 1 // half a tick
			}
			if damaged != 0 || max(off, -off) > most || !slices.Equal(got, want[:len(got)]) {
				t.Errorf("%d ticks a second, %d of %d less: %d samples, want %d", scale, c.less, full, len(got)/2, int64(len(want)/2)-c.cut)
			}
		}
	}
}

// TestChainedDamage damages the header pages of the second of three streams.
// That is one error, and the third is there.
func TestChainedDamage(t *testing.T) {
	a := readFile(t, "stereo.ogg")
	first, _ := decodeAll(t, open(t, a))
	var parts [][]byte
	for i := range 3 {
		parts = append(parts, withSerial(t, a, uint32(100+i)))
	}
	var pages []int64
	for pr := ogg.NewPageReader(bytes.NewReader(a)); ; {
		pg, err := pr.ReadPage()
		if err != nil {
			break
		}
		pages = append(pages, pg.Pos)
	}
	for _, c := range []struct {
		song, page, songs int
	}{{1, 0, 2}, {1, 1, 2}, {2, 0, 2}, {2, 1, 2}} {
		b := slices.Clone(parts)
		b[c.song] = bytes.Clone(b[c.song])
		b[c.song][pages[c.page]+40] ^= 1
		r, err := NewReader(bytes.NewReader(slices.Concat(b...)), &Options{Chained: true})
		if err != nil {
			t.Fatal(err)
		}
		if got, damaged := decodeAll(t, r); damaged != 1 || len(got) != c.songs*len(first) || !slices.Equal(got[len(got)-len(first):], first) {
			t.Errorf("song %d, page %d: %d samples, want %d; %d errors", c.song, c.page, len(got), c.songs*len(first), damaged)
		}
	}
}

// withSerial gives the stream of an Ogg file another serial number.
func withSerial(t testing.TB, b []byte, serial uint32) []byte {
	var out bytes.Buffer
	w := ogg.NewPageWriter(&out)
	for pr := ogg.NewPageReader(bytes.NewReader(b)); ; {
		pg, err := pr.ReadPage()
		if err != nil {
			return out.Bytes()
		}
		pg.Serial = serial
		if err := w.WritePage(pg); err != nil {
			t.Fatal(err)
		}
	}
}

// TestDamage loses parts of a stream. One read tells it, and the rest stays
// in its place.
func TestDamage(t *testing.T) {
	s := newSynth(5200, 2)
	track, ps := s.stream(t, 60)
	track.ID = 1
	for i := range ps {
		ps[i].Track = 1
	}
	want, _ := decodeAll(t, trackReader(t, &packets{track: track, ps: ps}, nil))
	unreadable := &matroska.TrackError{Track: 1, Err: matroska.ErrTooLarge}
	for _, c := range []struct {
		name    string
		do      func(p *packets)
		from    int // the first packet with other samples
		to      int // and the first after that
		damaged int
	}{
		{"nothing", func(p *packets) {}, 60, 60, 0},
		{"a packet is gone", func(p *packets) { p.ps = slices.Delete(p.ps, 20, 21) }, 20, 22, 1},
		{"five are gone", func(p *packets) { p.ps = slices.Delete(p.ps, 20, 25) }, 20, 26, 1},
		{"twice one is gone", func(p *packets) { p.ps = slices.Delete(slices.Delete(p.ps, 40, 41), 20, 21) }, 20, 42, 2},
		{"an unreadable packet", func(p *packets) { p.errs = map[int]error{20: unreadable} }, 20, 22, 1},
		{"three of them", func(p *packets) { p.errs = map[int]error{20: unreadable, 21: unreadable, 22: unreadable} }, 20, 24, 1},
		{"one of another track", func(p *packets) {
			p.errs = map[int]error{20: &matroska.TrackError{Track: 2, Err: matroska.ErrTooLarge}}
			p.ps = slices.Insert(p.ps, 20, media.Packet{})
		}, 60, 60, 0},
		{"an empty packet", func(p *packets) { p.ps = slices.Insert(p.ps, 20, media.Packet{Track: 1, PTS: p.ps[20].PTS}) }, 60, 60, 0},
		{"a comment", func(p *packets) {
			p.ps = slices.Insert(p.ps, 20, media.Packet{Track: 1, PTS: p.ps[20].PTS, Data: comments()})
		}, 60, 60, 0},
	} {
		p := &packets{track: track, ps: slices.Clone(ps)}
		c.do(p)
		got, damaged := decodeAll(t, trackReader(t, p, nil))
		if damaged != c.damaged || len(got) != len(want) {
			t.Errorf("%s: %d errors, want %d; %d samples, want %d", c.name, damaged, c.damaged, len(got), len(want))
			continue
		}
		from, to := len(want), len(want)
		if c.from < 60 {
			from = int(ps[c.from].PTS) * 2
		}
		if c.to < 60 {
			to = int(ps[c.to].PTS) * 2
		}
		if !slices.Equal(got[:from], want[:from]) || !slices.Equal(got[to:], want[to:]) {
			t.Errorf("%s: the rest changed", c.name)
		}
		if from < to && slices.Equal(got[from:to], want[from:to]) {
			t.Errorf("%s: nothing changed", c.name)
		}
	}

	// A jump of days is not filled, and one back is ignored.
	for _, by := range []int64{1 << 40, -1 << 40, -300} {
		p := &packets{track: track, ps: append(slices.Clone(ps[:30]), shift(ps[30:], by)...)}
		got, _ := decodeAll(t, trackReader(t, p, nil))
		n := len(want)
		if by > 0 {
			n += 2 * (maxGap - int(ps[30].Duration)) // the first packet after it is lost
		}
		if at := int(ps[31].PTS) * 2; len(got) != n || !slices.Equal(got[n-len(want)+at:], want[at:]) {
			t.Errorf("a jump by %d: %d samples, want %d", by, len(got), n)
		}
	}
}

// TestDamageMS loses few and short packets in a container with rounded
// times. What follows has to keep its time all the same.
func TestDamageMS(t *testing.T) {
	for seed := range uint64(3) {
		_, track, ps := steady(t, 5210+seed, 60)
		want, _ := decodeAll(t, trackReader(t, &packets{track: track, ps: ps}, nil))
		for lost := 1; lost <= 3; lost++ {
			p := &packets{errs: map[int]error{}}
			p.track, p.ps = inMS(track, ps)
			for i := range lost {
				p.errs[20+i] = &matroska.TrackError{Track: 1, Err: matroska.ErrTooLarge}
			}
			got, damaged := decodeAll(t, trackReader(t, p, nil))
			from, to := 2*ps[20].PTS, 2*ps[21+lost].PTS // the first good one has nothing to overlap with
			if damaged != 1 || len(got) != len(want) {
				t.Errorf("seed %d, %d lost: %d errors, %d samples, want %d", seed, lost, damaged, len(got), len(want))
				continue
			}
			if !slices.Equal(got[:from], want[:from]) || !slices.Equal(got[to:], want[to:]) {
				t.Errorf("seed %d, %d lost: the rest changed", seed, lost)
			}
			for _, v := range got[from:to] {
				if v != 0 {
					t.Fatalf("seed %d, %d lost: no silence", seed, lost)
				}
			}
		}
	}
}

// seekable is packets with a Seek, to the last packet at or before a time,
// or with whole to the last block with several of them.
type seekable struct {
	packets
	whole bool
}

func (d *seekable) Seek(_ int, at time.Duration) error {
	d.at = 0
	for i, p := range d.ps {
		if d.track.Timescale > 0 && media.ToDuration(p.PTS, d.track.Timescale) <= at {
			d.at = i
		}
	}
	for d.whole && d.at > 0 && d.ps[d.at-1].Pos == d.ps[d.at].Pos {
		d.at--
	}
	return nil
}

// TestSeekToGap seeks around packets that are missing without a word. The
// samples are those of a decode from the start, which has silence there.
func TestSeekToGap(t *testing.T) {
	for seed := range uint64(3) {
		_, track, ps := steady(t, 5250+seed, 60)
		for _, gap := range []int64{0, maxGap * 3 / 4} {
			gone := slices.Concat(ps[:20], shift(ps[25:], gap))
			p := &seekable{packets: packets{track: track, ps: gone}}
			r := trackReader(t, p, nil)
			want, _ := decodeAll(t, r)
			at := gone[20].PTS
			for pos := at - 1500; pos < at+3000; pos += 211 {
				if err := r.SeekFrame(pos); err != nil {
					t.Fatal(err)
				}
				got := make([]float32, 0, 2*8192)
				for err := error(nil); len(got) < cap(got) && (err == nil || isDamage(err)); {
					var n int
					n, err = r.ReadFloat32(got[len(got):cap(got)])
					got = got[:len(got)+n]
				}
				if rest := want[2*pos:]; !slices.Equal(got, rest[:min(len(rest), cap(got))]) {
					t.Fatalf("seed %d, gap of %d: other samples from %d on", seed, gap, pos)
				}
			}
		}
	}
}

// TestEmpty has files without samples.
func TestEmpty(t *testing.T) {
	track, ps := newSynth(5290, 1).stream(t, 1)
	file := oggFile(t, track, ps, 0)
	for _, b := range [][]byte{file, append(bytes.Clone(file), readFile(t, "mono.ogg")...)} {
		r := open(t, b)
		if got, damaged := decodeAll(t, r); len(got) != 0 || damaged != 0 || r.Length() != 0 {
			t.Errorf("%d samples, %d errors, length %d", len(got), damaged, r.Length())
		}
	}
}

// TestLostPage has a wrong checksum in the middle of a file. What follows
// the gap has to keep its time.
func TestLostPage(t *testing.T) {
	track, ps := packetsOf(t, "stereo.ogg")
	file := oggFile(t, track, ps, 900)
	want, _ := decodeAll(t, open(t, file))
	var pages []int
	for at := 0; ; {
		i := bytes.Index(file[at:], []byte("OggS\x00"))
		if i < 0 {
			break
		}
		pages = append(pages, at+i)
		at += i + 4
	}
	if len(pages) < 15 {
		t.Fatalf("%d pages", len(pages))
	}
	b := bytes.Clone(file)
	b[pages[len(pages)/2]+200] ^= 1
	r := open(t, b)
	got, damaged := decodeAll(t, r)
	if damaged == 0 || len(got) != len(want) {
		t.Fatalf("%d errors, %d samples, want %d", damaged, len(got), len(want))
	}
	same := 0
	for same < len(got) && got[len(got)-1-same] == want[len(want)-1-same] {
		same++
	}
	if same < 4096 || same == len(got) {
		t.Errorf("only the last %d samples are right", same)
	}
	checkSeek(t, "after the gap", r, want, int64(len(want)-same)/2+3000, true)
}

func TestTrackErrors(t *testing.T) {
	track, ps := newSynth(5300, 1).stream(t, 10)
	bad := errors.New("bad sector")
	for _, c := range []struct {
		name string
		id   int
		do   func(p *packets)
		open error // from NewTrackReader
		read error // later
	}{
		{"no such track", 2, func(p *packets) {}, ErrFormat, nil},
		{"another codec", 0, func(p *packets) { p.track.Codec = media.CodecAAC }, ErrFormat, nil},
		{"no headers", 0, func(p *packets) { p.track.CodecPrivate = nil }, ErrFormat, nil},
		{"two headers", 0, func(p *packets) { p.track.CodecPrivate = ogg.XiphLace([][]byte{{1}, {2}}) }, ErrFormat, nil},
		{"no packets", 0, func(p *packets) { p.ps = nil }, nil, io.EOF},
		{"one packet", 0, func(p *packets) { p.ps = p.ps[:1] }, nil, io.EOF},
		{"input fails at once", 0, func(p *packets) { p.errs = map[int]error{0: bad} }, bad, nil},
		{"input fails later", 0, func(p *packets) { p.errs = map[int]error{5: bad} }, nil, bad},
	} {
		p := &packets{track: track, ps: slices.Clone(ps)}
		p.track.ID = 1
		for i := range p.ps {
			p.ps[i].Track = 1
		}
		c.do(p)
		r, err := NewTrackReader(p, c.id, nil)
		if !errors.Is(err, c.open) || err != nil && !strings.HasPrefix(err.Error(), "vorbis: ") {
			t.Errorf("%s: %v, want %v", c.name, err, c.open)
		}
		if err != nil {
			continue
		}
		for buf := make([]float32, 5000); err == nil; {
			_, err = r.ReadFloat32(buf)
		}
		if !errors.Is(err, c.read) || err != io.EOF && !strings.HasPrefix(err.Error(), "vorbis: ") {
			t.Errorf("%s: read %v, want %v", c.name, err, c.read)
		}
	}
}

// badSeek fails after n reads.
type badSeek struct {
	io.ReadSeeker
	n int
}

func (b *badSeek) Read(p []byte) (int, error) {
	if b.n--; b.n < 0 {
		return 0, io.ErrClosedPipe
	}
	return b.ReadSeeker.Read(p)
}

// TestFailingSeek has an input that breaks in SeekFrame, and recovers.
func TestFailingSeek(t *testing.T) {
	track, ps := newSynth(5400, 1).stream(t, 1500)
	for i, b := range [][]byte{oggFile(t, track, ps, 0), mkvFile(t, track, ps)} {
		in := &badSeek{bytes.NewReader(b), 1 << 30}
		var r *Reader
		if i == 0 {
			var err error
			if r, err = NewReader(in, nil); err != nil {
				t.Fatal(err)
			}
		} else {
			r = openMKV(t, in)
		}
		want, _ := decodeAll(t, r)
		if err := r.SeekFrame(0); err != nil {
			t.Fatal(err)
		}
		pos := int64(len(want) * 3 / 4)
		in.n = 1
		err := r.SeekFrame(pos)
		if err != nil && (!errors.Is(err, io.ErrClosedPipe) || errors.Is(err, audio.ErrNotSeekable)) {
			t.Errorf("SeekFrame: %v", err)
		}
		for buf := make([]float32, 8192); err == nil; {
			_, err = r.ReadFloat32(buf)
		}
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("a read after a failed seek: %v", err)
		}
		in.n = 1 << 30
		if i == 0 {
			checkSeek(t, "recovered", r, want, pos, true)
		} else if err := r.SeekFrame(pos); err != nil {
			t.Error(err)
		}
	}
}

// noNegative is a Seeker that takes no time before 0.
type noNegative struct{ media.Demuxer }

func (n noNegative) Seek(track int, at time.Duration) error {
	if at < 0 {
		return errors.New("negative time")
	}
	return n.Demuxer.(media.Seeker).Seek(track, at)
}

func TestSeekerRefusesNegative(t *testing.T) {
	file := readFile(t, "stereo.ogg")
	want, _ := decodeAll(t, open(t, file))
	for _, cut := range []int64{0, 100} {
		track, ps := packetsOf(t, "stereo.ogg")
		d, err := ogg.NewReader(bytes.NewReader(oggFile(t, track, shift(ps, -cut), 0)))
		if err != nil {
			t.Fatal(err)
		}
		r := trackReader(t, noNegative{d}, nil)
		for _, pos := range []int64{0, 1, 5000, 0, 60000} {
			checkSeek(t, "no negative times", r, want[2*cut:], pos, true)
		}
	}
}

// countReader counts the bytes read from it.
type countReader struct {
	*bytes.Reader
	n int
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.n += n
	return n, err
}

// TestSeekCost: a seek reads a small part of a long file, also far past its
// end.
func TestSeekCost(t *testing.T) {
	track, some := newSynth(5500, 1).stream(t, 100)
	var ps []media.Packet
	pos := int64(0)
	for range 200 {
		for i, p := range some {
			if i == 0 && len(ps) > 0 {
				continue // its first block would not fit the last one
			}
			p.PTS, p.DTS = pos, pos
			pos += p.Duration
			ps = append(ps, p)
		}
	}
	file := oggFile(t, track, ps, 0)
	c := &countReader{Reader: bytes.NewReader(file)}
	r, err := NewReader(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	n := r.Length()
	for _, at := range []int64{n / 2, n - 1, n, n + 1, 2 * n, 1 << 50, math.MaxInt64} {
		c.n = 0
		if err := r.SeekFrame(at); err != nil {
			t.Fatal(err)
		}
		_, err := r.ReadFloat32(make([]float32, 10))
		if (err == io.EOF) != (at >= n) {
			t.Errorf("position %d: %v", at, err)
		}
		if c.n > 1<<20 {
			t.Errorf("position %d: read %d of %d bytes", at, c.n, len(file))
		}
	}
}

// endless is an Ogg stream whose comment header never ends.
type endless struct {
	buf   bytes.Buffer
	first []byte
	seq   uint32
	read  int
}

func (e *endless) Read(p []byte) (int, error) {
	if e.buf.Len() == 0 {
		pg := &ogg.Page{Serial: 7, Sequence: e.seq}
		if e.seq == 0 {
			pg.Flags, pg.Data, pg.Segments = ogg.FlagBOS, e.first, []byte{byte(len(e.first))}
		} else {
			pg.Segments, pg.Data = bytes.Repeat([]byte{255}, 255), make([]byte, 255*255)
			if e.seq > 1 {
				pg.Flags = ogg.FlagContinued
			}
		}
		if err := ogg.NewPageWriter(&e.buf).WritePage(pg); err != nil {
			return 0, err
		}
		e.seq++
	}
	n, _ := e.buf.Read(p)
	e.read += n
	return n, nil
}

func TestEndlessHeader(t *testing.T) {
	ident := headersOf(t, "stereo.ogg")[0]
	e := &endless{first: ident}
	if _, err := NewReader(e, nil); !errors.Is(err, ErrTooLarge) || e.read > 17<<20 {
		t.Errorf("%v after %d bytes", err, e.read)
	}
	// The same for the next stream of a chained file.
	for _, opt := range []*Options{nil, {Chained: true}} {
		e = &endless{first: ident}
		r, err := NewReader(io.MultiReader(bytes.NewReader(readFile(t, "stereo.ogg")), e), opt)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for buf := make([]float32, 8192); err == nil; {
			var k int
			k, err = r.ReadFloat32(buf)
			n += k
		}
		if n != 2*66150 || !errors.Is(err, ErrTooLarge) || e.read > 17<<20 {
			t.Errorf("chained: %d samples, %v after %d bytes", n, err, e.read)
		}
	}
}
