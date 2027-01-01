package aac

import (
	"bytes"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/caf"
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

// decoded returns what FFmpeg makes of a test file.
func decoded(t testing.TB, name string) []float32 {
	t.Helper()
	r, err := flac.NewReader(bytes.NewReader(testFile(t, name)), nil)
	if err != nil {
		t.Fatal(err)
	}
	x := make([]float32, r.Length()*int64(r.Format().Channels))
	if n, err := audio.ReadFull(r, x); n != len(x) {
		t.Fatal(n, err)
	}
	return x
}

func TestFilesOfOthers(t *testing.T) {
	for _, tt := range []struct {
		name   string
		format audio.Format
		length int64
	}{
		{"lc.m4a", audio.Format{SampleRate: 44100, Channels: 2, Layout: audio.Stereo}, 30870},
		{"he.m4a", audio.Format{SampleRate: 44100, Channels: 2, Layout: audio.Stereo}, -1},
		{"hev2.m4a", audio.Format{SampleRate: 44100, Channels: 2, Layout: audio.Stereo}, -1},
		{"surround.aac", audio.Format{SampleRate: 48000, Channels: 6, Layout: audio.DefaultLayout(6)}, -1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if !highEfficiency && strings.HasPrefix(tt.name, "he") {
				t.Skip("built without HE-AAC") // see TestCoreOnly
			}
			want := decoded(t, tt.name[:len(tt.name)-4]+".flac")
			r := open(t, testFile(t, tt.name))
			r.dec.noise0 = steadyNoise()
			if r.Format() != tt.format {
				t.Errorf("format %+v", r.Format())
			}
			ch := int64(tt.format.Channels)
			if tt.length < 0 {
				tt.length = int64(len(want)) / ch
			}
			got := readAll(t, r)
			if r.Length() != tt.length || int64(len(got)) != tt.length*ch {
				t.Errorf("length %d, %d values, want %d frames", r.Length(), len(got), tt.length)
			}
			// The file has 16 bits, so it is cut off at 1.
			for i, v := range got {
				got[i] = min(v, 32767./32768)
			}
			if q := snr(got, want); q < 72 {
				t.Errorf("%.1f dB", q)
			}
		})
	}
}

func TestSeek(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, name := range []string{"lc.m4a", "he.m4a", "hev2.m4a", "surround.aac"} {
		x := open(t, testFile(t, name))
		all := readAll(t, x)
		ch := x.f.Channels
		for range 60 {
			at := r.IntN(len(all)/ch + 10)
			if err := x.SeekFrame(int64(at)); err != nil {
				t.Fatal(name, err)
			}
			got, want := readAll(t, x), all[min(at*ch, len(all)):]
			if len(got) != len(want) {
				t.Fatalf("%s from %d: %d values, want %d", name, at, len(got), len(want))
			}
			if len(want) > 0 && snr(got, want) < 100 {
				t.Errorf("%s from %d: %.1f dB", name, at, snr(got, want))
			}
		}
		if err := x.SeekFrame(-1); err == nil {
			t.Error("a seek to -1")
		}
	}
	x, err := NewReader(io.MultiReader(bytes.NewReader(testFile(t, "surround.aac"))), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.SeekFrame(5); !errors.Is(err, audio.ErrNotSeekable) || x.Length() != -1 {
		t.Error(err, x.Length())
	}
	if n := len(readAll(t, x)); n != len(decoded(t, "surround.flac")) {
		t.Error(n, "values")
	}
}

// TestContainers puts the packets of a file in others.
func TestContainers(t *testing.T) {
	want := readAll(t, open(t, testFile(t, "lc.m4a")))
	for name, tt := range map[string]struct {
		make func(io.WriteSeeker) media.Muxer
		read func(io.Reader) (media.Demuxer, error)
	}{
		"matroska": {func(w io.WriteSeeker) media.Muxer { return matroska.NewWriter(w) }, func(r io.Reader) (media.Demuxer, error) { return matroska.NewReader(r) }},
		"mp4":      {func(w io.WriteSeeker) media.Muxer { return mp4.NewWriter(w) }, func(r io.Reader) (media.Demuxer, error) { return mp4.NewReader(r) }},
	} {
		d, err := mp4.NewReader(bytes.NewReader(testFile(t, "lc.m4a")))
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(t.TempDir(), "a"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		w := tt.make(f)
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
		d2, err := tt.read(f)
		if err != nil {
			t.Fatal(name, err)
		}
		r, err := NewTrackReader(d2, 0, nil)
		if err != nil {
			t.Fatal(name, err)
		}
		got := readAll(t, r)
		if n := min(len(got), len(want)); max(len(got), len(want))-n > 4096 || !slices.Equal(got[:n], want[:n]) {
			t.Errorf("%s: %d values, want %d, or others", name, len(got), len(want))
		}
	}
	if _, err := caf.NewReader(bytes.NewReader(nil)); err == nil {
		t.Error("an empty file")
	}
}

// adtsPackets splits a file without a container.
func adtsPackets(b []byte) (packets [][]byte) {
	for len(b) > 7 {
		n := int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5]>>5)
		packets = append(packets, b[7:n])
		b = b[n:]
	}
	return packets
}

func TestADTS(t *testing.T) {
	file := testFile(t, "surround.aac")
	want := readAll(t, open(t, file))
	packets := adtsPackets(file)
	tag := []byte("ID3\x04\x00\x00\x00\x00\x01\x05")
	tag = append(tag, make([]byte, 133)...)
	// 10 and 2 have a bit in common: the length is a sum.
	short := append([]byte("ID3\x04\x00\x00\x00\x00\x00\x02"), 0xff, 0)
	frame := func(i int) []byte { return adtsFile(packets[i:i+1], 48000, 6) }
	half := len(file) - len(adtsFile(packets[5:], 48000, 6))

	joined := func(crc bool, sizes ...int) []byte {
		var b []byte
		at := 0
		for _, n := range sizes {
			var w bitWriter
			body := []byte{}
			var starts []int
			for _, p := range packets[at : at+n] {
				starts = append(starts, len(body))
				body = append(body, p...)
				if crc {
					body = append(body, 1, 2)
				}
			}
			head := adtsFile([][]byte{nil}, 48000, 6)
			head[6] |= byte(n - 1)
			if crc {
				head[1] &^= 1
				if n == 1 {
					body = append([]byte{1, 2}, body[:len(body)-2]...)
				} else {
					for _, s := range starts[1:] {
						w.write(s, 16)
					}
					w.write(77, 16)
					body = append(w.b, body...)
				}
			}
			size := 7 + len(body)
			head[3] = head[3]&^3 | byte(size>>11)
			head[4], head[5] = byte(size>>3), head[5]&31|byte(size<<5)
			b = append(append(b, head...), body...)
			at += n
		}
		return b
	}
	all := []int{1, 3, 2, 1, 4}
	for n := len(packets) - 11; n > 0; n-- {
		all = append(all, 1)
	}
	for name, b := range map[string][]byte{
		"tags":           slices.Concat(tag, tag, file[:half], tag, file[half:], []byte("TAG"), make([]byte, 125)),
		"short tags":     slices.Concat(short, file[:half], short, file[half:]),
		"junk in front":  slices.Concat([]byte{1, 2, 0xff, 0xf1, 3, 4}, make([]byte, 1000), file),
		"a cut end":      slices.Concat(file, frame(3)[:50]),
		"joined":         joined(false, all...),
		"with checksums": joined(true, all...),
	} {
		r := open(t, b)
		n := r.Length()
		got := readAll(t, r)
		if !slices.Equal(got, want) || n != int64(len(want)/6) {
			t.Errorf("%s: %d values, length %d, want %d", name, len(got), n, len(want))
		}
		for _, at := range []int{3000, 100, 6 * 1024, 9999} {
			if err := r.SeekFrame(int64(at)); err != nil {
				t.Fatal(err)
			}
			if got := readAll(t, r); !slices.Equal(got, want[at*6:]) {
				t.Errorf("%s: a seek to %d gives other samples", name, at)
			}
		}
	}

	// A frame whose header is damaged.
	b := slices.Clone(file)
	b[half] = 0
	r := open(t, b)
	got, damaged := readDamaged(t, r)
	from, to := 5*1024*6, 7*1024*6
	if damaged != 1 || len(got) != len(want) || !slices.Equal(got[:from], want[:from]) || !slices.Equal(got[to:], want[to:]) {
		t.Errorf("damage reported %d times, %d values, want %d", damaged, len(got), len(want))
	}
	for _, v := range got[from : from+6*1024] {
		if v != 0 {
			t.Error("no silence for a lost packet")
			break
		}
	}

	for name, b := range map[string][]byte{
		"empty": nil, "text": bytes.Repeat([]byte("hello "), 5000), "ones": bytes.Repeat([]byte{0xff}, 5000),
		"one tag": tag, "far behind junk": append(make([]byte, 100<<10), file...),
	} {
		if _, err := NewReader(bytes.NewReader(b), nil); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
	main := slices.Clone(file)
	for at := 0; at < len(main); {
		n := int(main[at+3]&3)<<11 | int(main[at+4])<<3 | int(main[at+5]>>5)
		main[at+2] &^= 0xc0
		at += n
	}
	if _, err := NewReader(bytes.NewReader(main), nil); !errors.Is(err, ErrUnsupported) {
		t.Error(err)
	}
}

// readDamaged reads the rest of a file and counts the reports of damage.
func readDamaged(t *testing.T, r *Reader) (got []float32, damaged int) {
	t.Helper()
	buf := make([]float32, 3000*r.f.Channels)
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

// TestDamagedPackets checks that damage in HE-AAC gives no wild samples.
func TestDamagedPackets(t *testing.T) {
	s := rand.New(rand.NewPCG(4, 4))
	for _, name := range []string{"lc.m4a", "he.m4a", "hev2.m4a"} {
		d, err := mp4.NewReader(bytes.NewReader(testFile(t, name)))
		if err != nil {
			t.Fatal(err)
		}
		c, err := parseConfig(d.Tracks()[0].CodecPrivate)
		if err != nil {
			t.Fatal(err)
		}
		if name != "lc.m4a" {
			c.sbr, c.ps = 1, b2i(name == "hev2.m4a")
		}
		x := newDecoder(c)
		var packets [][]byte
		for {
			p, err := d.ReadPacket()
			if err != nil {
				break
			}
			packets = append(packets, slices.Clone(p.Data))
		}
		for range 3000 {
			p := slices.Clone(packets[s.IntN(len(packets))])
			for range 1 + s.IntN(3) {
				p[s.IntN(len(p))] ^= 1 << s.IntN(8)
			}
			n, _ := x.Decode(p)
			for _, v := range x.pcm[:n] {
				if v != v || math.IsInf(float64(v), 0) {
					t.Fatal(name, "gives", v)
				}
			}
		}
	}
}

func TestConfig(t *testing.T) {
	for _, tt := range []struct {
		b    []byte
		want error
	}{
		{[]byte{0x12, 0x10}, nil},
		{nil, ErrFormat},
		{[]byte{0x12}, ErrFormat},
		{[]byte{0x02, 0x10}, ErrFormat},             // no object type
		{[]byte{0x0a, 0x10}, ErrUnsupported},        // Main
		{[]byte{0x12, 0x14}, ErrUnsupported},        // 960 samples
		{[]byte{0x12, 0x00}, ErrUnsupported},        // no channels
		{[]byte{0x12, 0x40}, ErrUnsupported},        // channels 8
		{[]byte{0x17, 0x80, 0, 0, 0x10}, ErrFormat}, // rate 0
		{[]byte{0xf9, 0x48, 0x40}, ErrUnsupported},  // xHE-AAC
	} {
		if _, err := parseConfig(tt.b); !errors.Is(err, tt.want) {
			t.Errorf("% x: %v, want %v", tt.b, err, tt.want)
		}
	}
	// HE-AAC v2 in both ways to say it.
	for _, b := range [][]byte{{0xeb, 0x8a, 0x08, 0x00}, {0x13, 0x88, 0x56, 0xe5, 0xa5, 0x48, 0x80}} {
		c, err := parseConfig(b)
		if err != nil || c.sbr != 1 || c.ps != 1 || c.rate != 22050 || c.layout.channels != 1 {
			t.Errorf("% x: %+v, %v", b, c, err)
		}
	}
}

func FuzzPacket(f *testing.F) {
	for _, p := range adtsPackets(testFile(f, "surround.aac")) {
		f.Add([]byte{0x11, 0xb0}, p, p)
	}
	for _, name := range []string{"lc.m4a", "he.m4a", "hev2.m4a"} {
		d, err := mp4.NewReader(bytes.NewReader(testFile(f, name)))
		if err != nil {
			f.Fatal(err)
		}
		setup := d.Tracks()[0].CodecPrivate
		if name == "hev2.m4a" {
			setup = []byte{0xeb, 0x8a, 0x08, 0x00}
		}
		for {
			p, err := d.ReadPacket()
			if err != nil {
				break
			}
			b := slices.Clone(p.Data)
			f.Add(setup, b, b)
		}
	}
	f.Fuzz(func(t *testing.T, setup, p, q []byte) {
		c, err := parseConfig(setup)
		if err != nil {
			return
		}
		d := newDecoder(c)
		d.probe(p)
		for _, p := range [][]byte{p, q, p} {
			n, err := d.Decode(p)
			if err == nil && n != 1024 && n != 2048 {
				t.Fatal(n)
			}
			for _, v := range d.pcm[:n] {
				if v != v {
					t.Fatal("NaN")
				}
			}
		}
	})
}

func FuzzFile(f *testing.F) {
	for _, name := range []string{"lc.m4a", "hev2.m4a", "surround.aac"} {
		b := testFile(f, name)
		f.Add(b[:min(len(b), 6000)], int64(5000))
	}
	f.Fuzz(func(t *testing.T, b []byte, at int64) {
		r, err := NewReader(bytes.NewReader(b), nil)
		if err != nil {
			return
		}
		buf := make([]float32, 2048*r.f.Channels)
		for range 2 {
			for range 200 {
				n, err := r.ReadFloat32(buf)
				if err == nil && n == 0 || n%r.f.Channels != 0 {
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
