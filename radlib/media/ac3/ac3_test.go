package ac3

import (
	"bytes"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/flac"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp4"
)

func testFile(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func open(t testing.TB, b []byte) *Reader {
	t.Helper()
	r, err := NewReader(bytes.NewReader(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestFilesOfOthers(t *testing.T) {
	const surround = audio.Surround51
	for _, tt := range []struct {
		name   string
		format audio.Format
		length int64
		snr    float64
	}{
		{"stereo.ac3", audio.Format{SampleRate: 44100, Channels: 2, Layout: audio.Stereo}, 12 * 1536, 80},
		{"surround.ac3", audio.Format{SampleRate: 48000, Channels: 6, Layout: surround}, 8 * 1536, 80},
		// FFmpeg's encoder asks for noise, which is another one here. Its
		// decoder doesn't cut the end off.
		{"surround.mp4", audio.Format{SampleRate: 48000, Channels: 6, Layout: surround}, 11744, 25},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, err := flac.NewReader(bytes.NewReader(testFile(t, tt.name+".flac")), nil)
			if err != nil {
				t.Fatal(err)
			}
			want := make([]float32, f.Length()*int64(f.Format().Channels))
			if n, err := audio.ReadFull(f, want); n != len(want) {
				t.Fatal(n, err)
			}
			r := open(t, testFile(t, tt.name))
			if r.Format() != tt.format {
				t.Errorf("format %+v", r.Format())
			}
			got := readAll(t, r)
			if r.Length() != tt.length || int64(len(got)) != tt.length*int64(tt.format.Channels) {
				t.Errorf("length %d, %d values, want %d frames", r.Length(), len(got), tt.length)
			}
			if q := snr(got, want); q < tt.snr {
				t.Errorf("%.1f dB", q)
			}
		})
	}
}

// someFiles returns files of all kinds.
func someFiles(t *testing.T) map[string][]byte {
	files := map[string][]byte{}
	for _, name := range []string{"stereo.ac3", "surround.ac3", "surround.mp4"} {
		files[name] = testFile(t, name)
	}
	for _, s := range append(randomStreams(), otherStreams()...) {
		switch s.name {
		case "ac3 mode 0 1", "eac3 mode 1 blocks 1 0", "eac3 mode 7 blocks 6 7", "eac3 7.1", "ac3 low rate 1", "eac3 own 7":
			files[s.name] = s.file(t, 9)
		}
	}
	return files
}

func TestSeek(t *testing.T) {
	s := rand.New(rand.NewPCG(1, 2))
	for name, b := range someFiles(t) {
		x := open(t, b)
		all := readAll(t, x)
		ch := x.Format().Channels
		for range 40 {
			at := s.IntN(len(all)/ch + 10)
			if err := x.SeekFrame(int64(at)); err != nil {
				t.Fatal(name, err)
			}
			if got, want := readAll(t, x), all[min(at*ch, len(all)):]; !slices.Equal(got, want) {
				t.Errorf("%s from %d: %d values, want %d, or others", name, at, len(got), len(want))
			}
		}
		if err := x.SeekFrame(-1); err == nil {
			t.Error("a seek to -1")
		}
		if err := x.SeekFrame(1 << 62); err != nil {
			t.Error(name, err)
		}
		if n := readAll(t, x); len(n) != 0 {
			t.Error(name, len(n), "values after the end")
		}
	}
	b := testFile(t, "surround.ac3")
	x, err := NewReader(io.MultiReader(bytes.NewReader(b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.SeekFrame(5); !errors.Is(err, audio.ErrNotSeekable) || x.Length() != -1 {
		t.Error(err, x.Length())
	}
	if !slices.Equal(readAll(t, x), readAll(t, open(t, b))) {
		t.Error("other samples without a seeker")
	}
}

// split returns the frames of a file.
func split(t testing.TB, b []byte) (list [][]byte) {
	t.Helper()
	for len(b) > 0 {
		h, err := parseHeader(b)
		if err != nil {
			t.Fatal(err)
		}
		list = append(list, b[:h.size:h.size])
		b = b[h.size:]
	}
	return list
}

// TestContainers puts the packets of a file in others.
func TestContainers(t *testing.T) {
	open2 := func() media.Demuxer {
		d, err := mp4.NewReader(bytes.NewReader(testFile(t, "surround.mp4")))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	want := readAll(t, open(t, testFile(t, "surround.mp4")))
	d := open2()
	f, err := os.Create(filepath.Join(t.TempDir(), "a"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := matroska.NewWriter(f)
	id, err := w.AddTrack(d.Tracks()[0])
	if err != nil {
		t.Fatal(err)
	}
	for {
		p, err := d.ReadPacket()
		if err != nil {
			break
		}
		p.Track = id
		if err := w.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Seek(0, io.SeekStart)
	m, err := matroska.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewTrackReader(m, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, r); !slices.Equal(got[:len(want)], want) || len(got)-len(want) > 6*1536 {
		t.Errorf("%d values, want %d, or others", len(got), len(want))
	}
	if _, err := NewTrackReader(open2(), 99, nil); !errors.Is(err, ErrFormat) {
		t.Error(err)
	}
}

func TestFile(t *testing.T) {
	file := testFile(t, "surround.ac3")
	want := readAll(t, open(t, file))
	frames := split(t, file)
	const size = 1536 * 6
	half := len(slices.Concat(frames[:4]...))
	tag := append([]byte("ID3\x04\x00\x00\x00\x00\x01\x05"), make([]byte, 133)...)
	for name, b := range map[string][]byte{
		"tags":          slices.Concat(tag, tag, file[:half], tag, file[half:], []byte("TAG"), make([]byte, 125)),
		"junk in front": slices.Concat([]byte{1, 2, 0x0b, 0x77, 3, 4}, make([]byte, 1000), file),
		"a cut end":     slices.Concat(file, frames[3][:500]),
	} {
		r := open(t, b)
		n := r.Length()
		if got := readAll(t, r); !slices.Equal(got, want) || n != int64(len(want)/6) {
			t.Errorf("%s: %d values, length %d, want %d", name, len(got), n, len(want))
		}
	}

	for name, b := range map[string][]byte{
		"empty": nil, "text": bytes.Repeat([]byte("hello "), 5000), "sync words": bytes.Repeat(syncWord, 5000),
		"one tag": tag, "far behind junk": append(make([]byte, 100<<10), file...),
	} {
		if _, err := NewReader(bytes.NewReader(b), nil); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
	later := slices.Clone(file)
	later[5] = 17<<3 | later[5]&7
	if _, err := NewReader(bytes.NewReader(later), nil); !errors.Is(err, ErrUnsupported) {
		t.Error(err)
	}

	half2 := randomStream{"eac3 mode 2 0", []writer{{enhanced: true, blocks: 6, mode: 2}}}.file(t, 4)
	for f := range slices.Chunk(half2, len(half2)/4) {
		f[4] |= 0xc0
		f[4] &^= 0x30
	}
	if _, err := NewReader(bytes.NewReader(half2), nil); !errors.Is(err, ErrUnsupported) {
		t.Error("half the rate:", err)
	}

	// Damage: silence for the frame, and the next one begins from nothing.
	for name, change := range map[string]func(f []byte){
		"a header":   func(f []byte) { f[0] = 0 },
		"the inside": func(f []byte) { f[700] ^= 16 },
	} {
		b := slices.Clone(file)
		change(b[half : half+len(frames[4])])
		r := open(t, b)
		got, damaged := readDamaged(t, r)
		if damaged != 1 || len(got) != len(want) || !slices.Equal(got[:4*size], want[:4*size]) || !slices.Equal(got[5*size+256*6:], want[5*size+256*6:]) {
			t.Errorf("%s: damage reported %d times, %d values, want %d", name, damaged, len(got), len(want))
		}
		for _, v := range got[4*size : 5*size] {
			if v != 0 {
				t.Errorf("%s: no silence for a lost packet", name)
				break
			}
		}
	}

	// Wrong checksums in all frames are a habit of the encoder.
	b := slices.Clone(file)
	for f := range slices.Chunk(b, len(frames[0])) {
		f[len(f)-1] ^= 1
	}
	if got := readAll(t, open(t, b)); !slices.Equal(got, want) {
		t.Error("other samples with wrong checksums")
	}
}

// readDamaged reads the rest of a file and counts the reports of damage.
func readDamaged(t *testing.T, r *Reader) (got []float32, damaged int) {
	t.Helper()
	buf := make([]float32, 3000*r.Format().Channels)
	for {
		n, err := r.ReadFloat32(buf)
		got = append(got, buf[:n]...)
		switch {
		case err == io.EOF:
			return got, damaged
		case errors.Is(err, audio.ErrDamaged):
			damaged++
		case err != nil:
			t.Fatal(err)
		}
	}
}

// TestPrograms puts frames of a second program between those of the first.
func TestPrograms(t *testing.T) {
	make := func(seed uint64, id int) [][]byte {
		w := writer{Rand: rand.New(rand.NewPCG(seed, 1)), enhanced: true, blocks: 6, mode: 2, id: id}
		return [][]byte{w.frame(t), w.frame(t), w.frame(t)}
	}
	first, second := make(1, 0), make(2, 1)
	var b []byte
	for i := range first {
		b = append(append(b, first[i]...), second[i]...)
	}
	if got, want := readAll(t, open(t, b)), readAll(t, open(t, slices.Concat(first...))); !slices.Equal(got, want) {
		t.Errorf("%d values, want %d, or others", len(got), len(want))
	}
}

func TestFullRange(t *testing.T) {
	b := testFile(t, "stereo.ac3")
	s := randomStream{"ac3 mode 2 0", []writer{{blocks: 6, mode: 2}}}
	loud := func(b []byte, full bool) float64 {
		r, err := NewReader(bytes.NewReader(b), &Options{FullRange: full})
		if err != nil {
			t.Fatal(err)
		}
		sum := 0.0
		for _, v := range readAll(t, r) {
			sum += float64(v) * float64(v)
		}
		return sum
	}
	if x := loud(b, false) / loud(b, true); math.Abs(x-1) > 1e-6 {
		t.Error("a file without changes of the volume differs by", x)
	}
	if b := s.file(t, 4); loud(b, false) == loud(b, true) {
		t.Error("no changes of the volume")
	}
}

// TestChange has a file whose channels change.
func TestChange(t *testing.T) {
	make := func(mode int, lfe bool) (b []byte) {
		w := writer{Rand: rand.New(rand.NewPCG(1, 1)), blocks: 6, mode: mode, lfe: lfe}
		return append(w.frame(t), w.frame(t)...)
	}
	peak := func(x []float32) (p float32) {
		for _, v := range x {
			p = max(p, v, -v)
		}
		return p
	}
	for first := range 8 {
		for then := range 8 {
			r := open(t, append(make(first, false), make(then, true)...))
			ch := r.Format().Channels
			x := readAll(t, r)
			if len(x) != 4*1536*ch {
				t.Fatalf("mode %d, then %d: %d values", first, then, len(x))
			}
			if p := peak(x[3*1536*ch:]); p == 0 || p > 100 {
				t.Errorf("mode %d, then %d: peak %g", first, then, p)
			}
		}
	}
	other := writer{Rand: rand.New(rand.NewPCG(1, 1)), blocks: 6, mode: 2, rate: 1}
	d := newDecoder(false)
	if _, err := d.probe(make(2, false)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Decode(other.frame(t)); err == nil {
		t.Error("another sample rate")
	}
}

// TestDamagedPackets checks that damage gives no wild samples and no panic.
func TestDamagedPackets(t *testing.T) {
	s := rand.New(rand.NewPCG(4, 4))
	n := 30000
	if testing.Short() {
		n = 3000
	}
	var frames [][]byte
	for name, b := range someFiles(t) {
		if name != "surround.mp4" {
			frames = append(frames, split(t, b)...)
		}
	}
	slices.SortFunc(frames, bytes.Compare)
	d := newDecoder(false)
	bad := 0
	for range n {
		p := slices.Clone(frames[s.IntN(len(frames))])
		for range 1 + s.IntN(3) {
			p[5+s.IntN(min(len(p)-5, 1+s.IntN(len(p))))] ^= 1 << s.IntN(8)
		}
		h, err := parseHeader(p)
		if err != nil {
			continue
		}
		d.checked = false // it would refuse them all
		if h.rate != d.format.SampleRate {
			d.speakers = 0
			if _, err := d.probe(p); err != nil {
				continue
			}
		}
		if _, err := d.Decode(p); err != nil {
			bad++
			continue
		}
		for _, v := range d.pcm {
			if v != v || math.Abs(float64(v)) > 1e6 {
				t.Fatal("a sample of", v)
			}
		}
	}
	if bad == 0 {
		t.Error("no damage was found")
	}
}

func FuzzPacket(f *testing.F) {
	for _, name := range []string{"stereo.ac3", "surround.ac3"} {
		list := split(f, testFile(f, name))
		f.Add(list[0], list[1])
	}
	for _, s := range append(randomStreams(), otherStreams()...) {
		b := s.file(&testing.T{}, 2)
		f.Add(b[:len(b)/2], b[len(b)/2:])
	}
	f.Fuzz(func(t *testing.T, p, q []byte) {
		d := newDecoder(false)
		if _, err := d.probe(p); err != nil {
			return
		}
		for _, p := range [][]byte{p, q, p} {
			d.checked = false
			n, err := d.Decode(p)
			if err == nil && n*d.format.Channels != len(d.pcm) { // 0 if it has only frames of other programs
				t.Fatal(n, len(d.pcm))
			}
			for _, v := range d.pcm {
				if v != v {
					t.Fatal("NaN")
				}
			}
		}
	})
}

func FuzzFile(f *testing.F) {
	for _, name := range []string{"stereo.ac3", "surround.ac3", "surround.mp4"} {
		b := testFile(f, name)
		f.Add(b[:min(len(b), 6000)], int64(2000))
	}
	f.Fuzz(func(t *testing.T, b []byte, at int64) {
		r, err := NewReader(bytes.NewReader(b), nil)
		if err != nil {
			return
		}
		ch := r.Format().Channels
		buf := make([]float32, 1536*ch)
		for range 2 {
			for range 200 {
				n, err := r.ReadFloat32(buf)
				if err == nil && n == 0 || n%ch != 0 {
					t.Fatal(n, err)
				}
				if err != nil && !errors.Is(err, audio.ErrDamaged) {
					break
				}
			}
			r.Length()
			r.SeekFrame(at)
		}
	})
}

// BenchmarkFiles decodes the files of the folder RADLIB_AC3_FILES. "x" is how
// many times faster than they play.
func BenchmarkFiles(b *testing.B) {
	if os.Getenv("RADLIB_AC3_FILES") == "" {
		b.Skip("RADLIB_AC3_FILES is not set")
	}
	names, _ := filepath.Glob(filepath.Join(os.Getenv("RADLIB_AC3_FILES"), "*"))
	for _, name := range names {
		b.Run(filepath.Base(name), func(b *testing.B) {
			data, err := os.ReadFile(name)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			frames, rate := 0, 0
			buf := make([]float32, 1<<16)
			for b.Loop() {
				r, err := NewReader(bytes.NewReader(data), nil)
				if err != nil {
					b.Fatal(err)
				}
				rate = r.Format().SampleRate
				for {
					n, err := r.ReadFloat32(buf)
					frames += n / r.Format().Channels
					if err != nil {
						break
					}
				}
			}
			b.ReportMetric(float64(frames)/float64(rate)/b.Elapsed().Seconds(), "x")
		})
	}
}
