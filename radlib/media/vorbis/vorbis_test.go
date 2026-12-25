package vorbis

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/flac"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

func isDamage(err error) bool { return errors.Is(err, audio.ErrDamaged) }
func isEOF(err error) bool    { return err == io.EOF }

func readFile(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func open(t testing.TB, file []byte) *Reader {
	t.Helper()
	r, err := NewReader(bytes.NewReader(file), nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// The sound of gen.sh.
func left(t float64) float64 {
	return .3*math.Sin(2*math.Pi*440*t) + .4*math.Sin(2*math.Pi*(3000*t+900*t*t))*math.Exp(-20*math.Mod(t, .17))
}

func right(t float64) float64 {
	return .3*math.Sin(2*math.Pi*550*t) + .4*math.Sin(2*math.Pi*(5000*t-900*t*t))*math.Exp(-30*math.Mod(t, .23))
}

func tone(hz float64) func(float64) float64 {
	return func(t float64) float64 { return .5 * math.Sin(2*math.Pi*hz*t) }
}

// TestGapless compares files of an encoder with the sound that went in:
// the same samples in the same places, no more and no less.
func TestGapless(t *testing.T) {
	for _, c := range []struct {
		name   string
		want   audio.Format
		frames int
		snr    float64 // at least, in dB
		sound  []func(float64) float64
	}{
		{"stereo.ogg", audio.Format{SampleRate: 44100, Channels: 2, Layout: audio.Stereo}, 66150, 17, []func(float64) float64{left, right}},
		{"mono.ogg", audio.Format{SampleRate: 22050, Channels: 1, Layout: audio.Mono}, 22050, 13, []func(float64) float64{left}},
		{"surround.ogg", audio.Format{SampleRate: 48000, Channels: 6, Layout: audio.Surround51}, 9600, 13,
			[]func(float64) float64{tone(300), tone(400), tone(500), tone(60), tone(600), tone(700)}},
	} {
		r := open(t, readFile(t, c.name))
		pcm, damaged := decodeAll(t, r)
		if damaged != 0 || r.Format() != c.want || r.Length() != int64(c.frames) || len(pcm) != c.frames*c.want.Channels {
			t.Errorf("%s: %+v, length %d, %d samples, %d errors", c.name, r.Format(), r.Length(), len(pcm), damaged)
			continue
		}
		for ch, sound := range c.sound {
			var signal, noise float64
			for i := ch; i < len(pcm); i += len(c.sound) {
				v := sound(float64(i/len(c.sound)) / float64(c.want.SampleRate))
				signal += v * v
				noise += (v - float64(pcm[i])) * (v - float64(pcm[i]))
			}
			snr := 10 * math.Log10(signal/noise)
			t.Logf("%s, channel %d: %.1f dB", c.name, ch, snr)
			if snr < c.snr {
				t.Errorf("%s, channel %d: only %.1f dB over the noise", c.name, ch, snr)
			}
		}
	}
}

// randomFiles are the seeds of the random files in testdata.
var randomFiles = []uint64{1069, 2091, 3010, 4057}

// TestRandomFiles compares streams that use the whole format with what
// libvorbis makes of them.
func TestRandomFiles(t *testing.T) {
	seen := map[string]bool{}
	for i, seed := range randomFiles {
		name := fmt.Sprintf("random%d", i+1)
		if os.Getenv("RADLIB_VORBIS_GEN") != "" {
			track, ps := newSynth(seed, i+1).stream(t, 24)
			shorten(t, track, ps)
			if err := os.WriteFile(filepath.Join("testdata", name+".ogg"), oggFile(t, track, ps, 0), 0o666); err != nil {
				t.Fatal(err)
			}
			continue
		}
		r := open(t, readFile(t, name+".ogg"))
		features(r.dec.setup, seen)
		f, err := flac.NewReader(bytes.NewReader(readFile(t, name+".flac")), nil)
		if err != nil {
			t.Fatal(err)
		}
		got, damaged := decodeAll(t, r)
		want, _ := decodeAll(t, f)
		mixed := make([]float32, len(want))
		for j := range want {
			mixed[j] = want[j-j%(i+1)+int(r.order[j%(i+1)])]
		}
		// FFmpeg can lose the last packet.
		most := len(want) + r.dec.id.blocks[1]/2*(i+1)
		if damaged != 0 || len(got) < len(want) || len(got) > most || int64(len(got)) != r.Length()*int64(i+1) {
			t.Errorf("%s: %d samples, want %d; %d errors", name, len(got), len(want), damaged)
			continue
		}
		if d, at := difference(got[:len(mixed)], mixed, true); d > 2.1/32768 {
			t.Errorf("%s: sample %d is %v, want %v", name, at, got[at], mixed[at])
		}
	}
	if os.Getenv("RADLIB_VORBIS_GEN") == "" {
		for _, f := range []string{"floor 0", "floor 1", "residue 0", "residue 1", "residue 2", "lookup 1", "lookup 2", "sums", "coupling", "submaps", "long codewords"} {
			if !seen[f] {
				t.Errorf("no file has %s", f)
			}
		}
	}
}

func features(s *setup, seen map[string]bool) {
	for _, m := range s.modes {
		x := s.mappings[m.mapping]
		seen["coupling"] = seen["coupling"] || len(x.coupling) > 0
		seen["submaps"] = seen["submaps"] || len(x.submaps) > 1
		for _, n := range x.mux {
			switch f := s.floors[x.submaps[n].floor].(type) {
			case *floor0:
				seen["floor 0"] = true
			case *floor1:
				seen["floor 1"] = true
				for _, c := range f.parts {
					for _, b := range c.books {
						seen["long codewords"] = seen["long codewords"] || b != nil && b.long != nil
					}
				}
			}
			r := s.residues[x.submaps[n].residue]
			seen[fmt.Sprint("residue ", r.kind)] = true
			for _, bs := range r.books {
				for _, b := range bs {
					if b != nil {
						seen[fmt.Sprint("lookup ", b.lookup)] = true
						seen["sums"] = seen["sums"] || b.sum
					}
				}
			}
		}
	}
}

// shorten cuts off what a decoder does not read of the packets.
func shorten(t *testing.T, track media.Track, ps []media.Packet) {
	d := &Reader{dm: &packets{track: track}}
	if err := d.open(&track, nil); err != nil {
		t.Fatal(err)
	}
	for i := range ps {
		p := ps[i].Data
		result := func(n int) []float32 {
			d.dec.reset()
			d.dec.decode(p[:n])
			d.dec.decode(p[:n])
			var out []float32
			for _, c := range d.dec.out {
				out = append(out, c[:d.dec.n]...)
			}
			return out
		}
		want := result(len(p))
		lo, hi := 1, len(p)
		for lo < hi {
			if mid := (lo + hi) / 2; reflect.DeepEqual(result(mid), want) {
				hi = mid
			} else {
				lo = mid + 1
			}
		}
		ps[i].Data = p[:min(hi+4, len(p))]
	}
}

// packets is a Demuxer that has them in memory.
type packets struct {
	track media.Track
	ps    []media.Packet
	errs  map[int]error // instead of packets
	at    int
}

func (d *packets) Tracks() []media.Track { return []media.Track{d.track} }

func (d *packets) ReadPacket() (media.Packet, error) {
	if d.at >= len(d.ps) {
		return media.Packet{}, io.EOF
	}
	d.at++
	if err := d.errs[d.at-1]; err != nil {
		return media.Packet{}, err
	}
	return d.ps[d.at-1], nil
}

// TestMDCT compares the transform with its definition.
func TestMDCT(t *testing.T) {
	s := newSynth(1, 1)
	for n := 64; n <= 8192; n *= 2 {
		x := make([]float32, n/2)
		for i := range x {
			x[i] = s.Float32() - .5
		}
		y := make([]float32, n/2)
		newMDCT(n).inverse(y, x)
		for i := 0; i < n/2; i += 1 + n/256 {
			want := 0.0
			for k, v := range x {
				want += float64(v) * math.Cos(2*math.Pi/float64(n)*(float64(i+n/4)+.5+float64(n)/4)*(float64(k)+.5))
			}
			if d := math.Abs(want - float64(y[i])); d > 1e-5 {
				t.Fatalf("size %d, value %d: %v, want %v", n, i, y[i], want)
			}
		}
	}
}

// makeBook writes a codebook with these codeword lengths, 0 for entries
// that are not used, and reads it.
func makeBook(lengths ...int) (*codebook, error) {
	var w bitWriter
	w.put(0x564342, 24)
	w.put(1, 16)
	w.put(uint64(len(lengths)), 24)
	w.put(2, 2)
	for _, l := range lengths {
		if l == 0 {
			w.put(0, 1)
		} else {
			w.put(uint64(l-1)<<1|1, 6)
		}
	}
	w.put(0, 4)
	var r bitReader
	r.reset(w.b)
	return readCodebook(&r, &budget{maxEntries, maxVectors})
}

func TestCodebook(t *testing.T) {
	// The example of section 3.2.1.
	b, err := makeBook(2, 4, 4, 4, 4, 2, 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	for entry, code := range []string{"00", "0100", "0101", "0110", "0111", "10", "110", "111"} {
		var w bitWriter
		for _, c := range code {
			w.put(uint64(c-'0'), 1)
		}
		w.put(5, 3)
		var r bitReader
		r.reset(w.b)
		if got := b.decode(&r); got != entry || r.read(3) != 5 {
			t.Errorf("codeword %s is entry %d, want %d", code, got, entry)
		}
	}
	// A code with every length up to 32.
	lengths := []int{32}
	for l := 32; l > 0; l-- {
		lengths = append(lengths, l)
	}
	if b, err = makeBook(lengths...); err != nil {
		t.Fatal(err)
	}
	for entry := range lengths {
		// The first codeword is all zeros, and each that follows ends its
		// zeros one bit earlier with a one.
		var w bitWriter
		if entry > 0 {
			w.put(1<<(lengths[entry]-1), lengths[entry])
		} else {
			w.put(0, 32)
		}
		var r bitReader
		r.reset(w.b)
		if got := b.decode(&r); got != entry {
			t.Errorf("entry %d is read as %d", entry, got)
		}
		r.reset(w.b[:(lengths[entry]-1)/8])
		if got := b.decode(&r); got != -1 || !r.end {
			t.Errorf("entry %d is read as %d from a part of it", entry, got)
		}
	}
	// One entry has a codeword of either value.
	if b, err = makeBook(0, 0, 1, 0); err != nil {
		t.Fatal(err)
	}
	var r bitReader
	r.reset([]byte{0b10})
	if x, y := b.decode(&r), b.decode(&r); x != 2 || y != 2 {
		t.Errorf("a code of one entry gives %d and %d", x, y)
	}
	if b, err = makeBook(0, 0); err != nil {
		t.Error(err)
	} else if r.reset([]byte{1}); b.decode(&r) != -1 {
		t.Error("a code without entries gives one")
	}
	for _, bad := range [][]int{{1, 1, 1}, {1, 2}, {2, 2, 2}, {2}, {1, 1, 32}, {3, 3, 2, 1, 1}} {
		if _, err := makeBook(bad...); !errors.Is(err, ErrFormat) {
			t.Errorf("lengths %v: %v", bad, err)
		}
	}
}

func TestHelpers(t *testing.T) {
	for _, c := range [][3]int{{8, 3, 2}, {7, 3, 1}, {27, 3, 3}, {1 << 20, 65535, 1}, {1 << 20, 20, 2}, {1<<20 - 1, 20, 1}, {1 << 20, 1, 1 << 20}, {1, 1, 1}, {6561, 8, 3}} {
		if got := lookupValues(c[0], c[1]); got != c[2] {
			t.Errorf("lookup1_values(%d, %d) = %d, want %d", c[0], c[1], got, c[2])
		}
	}
	for _, c := range []struct {
		x    uint32
		want float64
	}{{0x60000000 | 20<<21 | 1, 1}, {0xe0000000 | 21<<21 | 3, -6}, {0, 0}} {
		if got := unpackFloat(c.x); got != c.want {
			t.Errorf("float32_unpack(%#x) = %v, want %v", c.x, got, c.want)
		}
	}
	for x, want := range []uint{0, 1, 2, 2, 3, 3, 3, 3, 4} {
		if ilog(x) != want {
			t.Errorf("ilog(%d) = %d", x, ilog(x))
		}
	}
}

// file returns headers and packets as an Ogg file. It does not go through
// ogg.Writer.AddTrack, which checks some of them.
func rawFile(t testing.TB, headers [][]byte, ps ...[]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := ogg.NewPageWriter(&b)
	for i, p := range append(headers[:len(headers):len(headers)], ps...) {
		pg := &ogg.Page{Serial: 1, Sequence: uint32(i), Data: p}
		if i == 0 {
			pg.Flags = ogg.FlagBOS
		}
		for {
			n := min(len(pg.Data), 255*255)
			rest := pg.Data[n:]
			pg.Data, pg.Segments = pg.Data[:n], bytes.Repeat([]byte{255}, n/255)
			if len(rest) == 0 && n < 255*255 {
				pg.Segments = append(pg.Segments, byte(n%255))
			}
			if err := w.WritePage(pg); err != nil {
				t.Fatal(err)
			}
			if len(rest) == 0 && n < 255*255 {
				break
			}
			pg.Data, pg.Flags = rest, ogg.FlagContinued
		}
	}
	return b.Bytes()
}

func headersOf(t testing.TB, name string) [][]byte {
	t.Helper()
	o, err := ogg.NewReader(bytes.NewReader(readFile(t, name)))
	if err != nil {
		t.Fatal(err)
	}
	h, err := ogg.XiphUnlace(o.Tracks()[0].CodecPrivate)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestBadHeaders(t *testing.T) {
	good := headersOf(t, "stereo.ogg")
	change := func(h, at int, v ...byte) [][]byte {
		c := [][]byte{bytes.Clone(good[0]), good[1], bytes.Clone(good[2])}
		copy(c[h][at:], v)
		return c
	}
	if _, err := NewReader(bytes.NewReader(rawFile(t, good)), nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name    string
		headers [][]byte
		want    error
	}{
		{"version", change(0, 7, 1), ErrUnsupported},
		{"no channels", change(0, 11, 0), ErrFormat},
		{"no rate", change(0, 12, 0, 0, 0, 0), ErrFormat},
		{"rate over 31 bits", change(0, 12, 0, 0, 0, 0x80), ErrFormat},
		{"small blocks", change(0, 28, 0xb5), ErrFormat},
		{"large blocks", change(0, 28, 0xe8), ErrFormat},
		{"blocks in the wrong order", change(0, 28, 0x89), ErrFormat},
		{"framing", change(0, 29, 0), ErrFormat},
		{"setup type", change(2, 0, 7), ErrFormat},
		{"no codebook", change(2, 8, 0), ErrFormat},
		{"255 channels, 2 in the setup", change(0, 11, 255), ErrFormat},
		{"large setup", [][]byte{good[0], good[1], append(bytes.Clone(good[2]), make([]byte, maxSetup)...)}, ErrTooLarge},
	} {
		if _, err := NewReader(bytes.NewReader(rawFile(t, c.headers)), nil); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	for n := range good[2] {
		if _, _, err := parseSetup(good[2][:n], 2, limits); !errors.Is(err, ErrFormat) {
			t.Fatalf("%d bytes of the setup: %v", n, err)
		}
	}
	for _, c := range []struct {
		name string
		file []byte
		want string
	}{
		{"empty", nil, "not a valid"},
		{"text", []byte(strings.Repeat("hello ", 1000)), "not a valid"},
		{"opus", opusFile(t), "codec opus"},
	} {
		if _, err := NewReader(bytes.NewReader(c.file), nil); !errors.Is(err, ErrFormat) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	failed := errors.New("no such luck")
	if _, err := NewReader(io.MultiReader(bytes.NewReader(rawFile(t, good)[:200]), failing{failed}), nil); !errors.Is(err, failed) {
		t.Errorf("an error of the input: %v", err)
	}
}

type failing struct{ err error }

func (f failing) Read([]byte) (int, error) { return 0, f.err }

func opusFile(t testing.TB) []byte {
	return oggFile(t, media.Track{Kind: media.KindAudio, Codec: media.CodecOpus, Channels: 1, SampleRate: 48000, Timescale: 48000},
		[]media.Packet{{Data: []byte{0xf8, 0xff, 0xfe}, Duration: 960}}, 0)
}

// TestLimits has headers that are small but stand for a lot.
func TestLimits(t *testing.T) {
	good := headersOf(t, "stereo.ogg")
	var w bitWriter
	w.bytes("\x05vorbis")
	w.put(255, 8)
	for range 256 {
		w.put(0x564342, 24)
		w.put(65535, 16)
		w.put(1<<24-1, 24)
		w.put(1, 1)
		w.put(23, 5)
		w.put(1<<24-1, 24)
		w.put(0, 4)
	}
	if _, err := NewReader(bytes.NewReader(rawFile(t, [][]byte{good[0], good[1], w.b})), nil); !errors.Is(err, ErrTooLarge) || !errors.Is(err, media.ErrTooLarge) {
		t.Errorf("many entries: %v", err)
	}
	// Vectors of 65,535 values are not unpacked in advance, but as far as
	// they are needed.
	w = bitWriter{}
	w.put(0x564342, 24)
	w.put(65535, 16)
	w.put(1<<19, 24)
	w.put(1, 1)
	w.put(18, 5)
	w.put(1<<19, 20)
	w.put(1, 4)
	w.put(packFloat(3, 0), 32)
	w.put(packFloat(1, 0), 32)
	w.put(0, 5)
	w.put(1, 1)
	var r bitReader
	r.reset(w.b)
	b, err := readCodebook(&r, &budget{maxEntries, maxVectors})
	if err != nil {
		t.Fatal(err)
	}
	if v := b.vector(1000, 3, make([]float32, 3)); b.vectors != nil || !reflect.DeepEqual(v, []float32{4, 4, 4}) {
		t.Errorf("vector %v", v)
	}
}

func TestReads(t *testing.T) {
	file := readFile(t, "stereo.ogg")
	want, _ := decodeAll(t, open(t, file))
	r := open(t, file)
	if n, err := r.ReadFloat32(make([]float32, 1)); n != 0 || err != io.ErrShortBuffer {
		t.Errorf("room for half a frame: %d, %v", n, err)
	}
	var got []float32
	for size := 2; ; size = size*7%401 + 2 {
		buf := make([]float32, size)
		n, err := r.ReadFloat32(buf)
		if err == io.EOF {
			break
		}
		if err != nil || n == 0 || n%2 != 0 {
			t.Fatal(n, err)
		}
		got = append(got, buf[:n]...)
	}
	if !reflect.DeepEqual(got, want) {
		t.Error("small reads give other samples")
	}
	if n, err := r.ReadFloat32(make([]float32, 2)); n != 0 || err != io.EOF {
		t.Errorf("after the end: %d, %v", n, err)
	}
	buf := make([]float32, 8192)
	if r.SeekFrame(1000) != nil {
		t.Fatal()
	}
	r.ReadFloat32(buf)
	if n := testing.AllocsPerRun(20, func() { r.ReadFloat32(buf) }); n > 4 {
		t.Errorf("%v allocations for a packet", n) // those of media/ogg
	}
}

func FuzzReader(f *testing.F) {
	for _, name := range []string{"stereo.ogg", "mono.ogg", "random1.ogg", "random2.ogg", "random3.ogg"} {
		file := readFile(f, name)
		f.Add(file[:min(len(file), 12<<10)])
	}
	f.Fuzz(func(t *testing.T, file []byte) {
		r, err := NewReader(bytes.NewReader(file), nil)
		if err != nil {
			return
		}
		fuzzRead(t, r)
	})
}

// FuzzPackets changes headers and packets, without the checksums of Ogg in
// the way. In data each has its size before it.
func FuzzPackets(f *testing.F) {
	for _, name := range []string{"stereo.ogg", "surround.ogg", "random1.ogg", "random2.ogg", "random3.ogg", "random4.ogg"} {
		o, err := ogg.NewReader(bytes.NewReader(readFile(f, name)))
		if err != nil {
			f.Fatal(err)
		}
		h, _ := ogg.XiphUnlace(o.Tracks()[0].CodecPrivate)
		var data []byte
		add := func(p []byte) { data = append(binary.LittleEndian.AppendUint16(data, uint16(len(p))), p...) }
		add(h[0])
		add(h[2])
		for range 8 {
			p, err := o.ReadPacket()
			if err != nil {
				break
			}
			add(p.Data)
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var parts [][]byte
		for len(data) >= 2 {
			n := min(int(binary.LittleEndian.Uint16(data)), len(data)-2)
			parts = append(parts, data[2:2+n])
			data = data[2+n:]
		}
		if len(parts) < 2 {
			return
		}
		d := &packets{track: media.Track{ID: 1, Codec: media.CodecVorbis, Timescale: 1000, CodecPrivate: ogg.XiphLace([][]byte{parts[0], comments(), parts[1]})}}
		for i, p := range parts[2:] {
			d.ps = append(d.ps, media.Packet{Track: 1, PTS: int64(i) * 20, Data: p})
		}
		r, err := NewTrackReader(d, 0, nil)
		if err != nil {
			return
		}
		fuzzRead(t, r)
	})
}

func fuzzRead(t *testing.T, r *Reader) {
	buf := make([]float32, 4096*r.Format().Channels)
	for total := 0; total < 1<<24; {
		n, err := r.ReadFloat32(buf)
		if n%r.Format().Channels != 0 || n == 0 && err == nil || n != 0 && err != nil {
			t.Fatalf("%d samples and %v", n, err)
		}
		for _, v := range buf[:n] {
			if v != v || v > 1e7 || v < -1e7 {
				t.Fatalf("a sample is %v", v)
			}
		}
		total += n
		if err != nil && !isDamage(err) {
			break
		}
	}
	if err := r.SeekFrame(100); err != nil && errors.Is(err, audio.ErrNotSeekable) {
		return
	}
	r.ReadFloat32(buf)
}

func BenchmarkDecode(b *testing.B) {
	file := readFile(b, "stereo.ogg")
	r := open(b, file)
	buf := make([]float32, 8192)
	b.ReportAllocs()
	for b.Loop() {
		if err := r.SeekFrame(0); err != nil {
			b.Fatal(err)
		}
		for {
			if _, err := r.ReadFloat32(buf); err != nil {
				break
			}
		}
	}
	b.ReportMetric(1.5*float64(b.N)/b.Elapsed().Seconds(), "x-realtime")
}

func BenchmarkOpen(b *testing.B) {
	file := readFile(b, "stereo.ogg")
	b.ReportAllocs()
	for b.Loop() {
		open(b, file)
	}
}
