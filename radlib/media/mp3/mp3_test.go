package mp3

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// slow is set under the race detector.
var slow bool

// few returns n, or a quarter of it when the tests have to be short.
func few(n int) int {
	if slow || testing.Short() {
		return (n + 3) / 4
	}
	return n
}

// noSeek hides the Seek method of a reader.
type noSeek struct{ io.Reader }

func open(t testing.TB, r io.Reader) *Reader {
	t.Helper()
	d, err := NewReader(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func testFile(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// decodeAll reads to the end and returns the samples and how many times
// damage was reported.
func decodeAll(t testing.TB, r *Reader) (out []float32, damaged int) {
	t.Helper()
	ch := r.Format().Channels
	buf := make([]float32, 1000*ch+ch/2)
	for {
		n, err := r.ReadFloat32(buf)
		if n%ch != 0 || (err != nil) != (n == 0) {
			t.Fatalf("read gave %d samples and %v", n, err)
		}
		out = append(out, buf[:n]...)
		switch {
		case errors.Is(err, audio.ErrDamaged):
			damaged++
		case err != nil:
			if n, again := r.ReadFloat32(buf); n != 0 || again != err {
				t.Fatalf("after %v: %d, %v", err, n, again)
			}
			if err != io.EOF && !errors.Is(err, ErrUnsupported) {
				t.Fatal(err)
			}
			return out, damaged
		}
	}
}

// same fails unless the samples are the same bit for bit.
func same(t testing.TB, what string, got, want []float32) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d samples, want %d", what, len(got), len(want))
	}
	for i, v := range want {
		if math.Float32bits(got[i]) != math.Float32bits(v) {
			t.Fatalf("%s: sample %d of %d is %v, want %v", what, i, len(want), got[i], v)
		}
	}
}

// checkSeek goes to pos and compares what follows with want, the output of
// a reader that went straight through.
func checkSeek(t testing.TB, r *Reader, want []float32, pos int64) {
	t.Helper()
	if err := r.SeekFrame(pos); err != nil {
		t.Fatalf("position %d: %v", pos, err)
	}
	ch := r.Format().Channels
	want = want[min(pos*int64(ch), int64(len(want))):]
	want = want[:min(len(want), 2500*ch)]
	got := make([]float32, 0, 2500*ch)
	for len(got) < cap(got) {
		n, err := r.ReadFloat32(got[len(got):cap(got)])
		got = got[:len(got)+n]
		if err != nil && !errors.Is(err, audio.ErrDamaged) {
			if err != io.EOF && !errors.Is(err, ErrUnsupported) {
				t.Fatal(err)
			}
			break
		}
	}
	same(t, fmt.Sprintf("position %d", pos), got, want)
}

// checkFile decodes a file, compares the length and seeks around in it,
// with the Reader that has read all and with a new one.
func checkFile(t testing.TB, file []byte, seeks int) (pcm []float32, damaged int) {
	t.Helper()
	r := open(t, bytes.NewReader(file))
	pcm, damaged = decodeAll(t, r)
	total := int64(len(pcm) / r.Format().Channels)
	fresh := open(t, bytes.NewReader(file))
	rng := rand.New(rand.NewPCG(uint64(len(file)), 2))
	for i := range few(seeks) {
		pos := rng.Int64N(total + 1)
		switch i {
		case 0:
			pos = total - 1
		case 1:
			pos = 0
		case 2:
			pos = total + 1000
		}
		checkSeek(t, r, pcm, max(pos, 0))
		if i&1 == 0 {
			checkSeek(t, fresh, pcm, max(pos, 0))
		}
	}
	if n := r.Length(); n != total {
		t.Errorf("length %d, want %d", n, total)
	}
	if n := fresh.Length(); n != total {
		t.Errorf("length %d, want %d", n, total)
	}
	stream, again := decodeAll(t, open(t, noSeek{bytes.NewReader(file)}))
	if same(t, "without seeking", stream, pcm); again != damaged {
		t.Errorf("without seeking: %d errors, want %d", again, damaged)
	}
	return pcm, damaged
}

// TestDecode compares streams with random content with the formulas of the
// standard.
func TestDecode(t *testing.T) {
	for version := 1; version <= 3; version++ {
		for rate := range 3 {
			for i := range 4 {
				s := newSynth(uint64(version*100+rate*10+i), version, rate, few(30))
				s.mono = i == 0
				s.joint = i != 1
				s.crc = i&1 == 1
				s.wild = i == 2
				if i == 3 {
					s.free = 900 + rate
				}
				b := s.encode()
				r := open(t, bytes.NewReader(b))
				got, errs := decodeAll(t, r)
				want := s.expect()
				if errs != 0 || len(got) != len(want) {
					t.Fatalf("MPEG %d, rate %d, stream %d: %d errors, %d samples, want %d", version, rate, i, errs, len(got), len(want))
				}
				peak, top, at := 0.0, 0.0, 0
				for j, v := range want {
					peak = max(peak, math.Abs(v))
					if d := math.Abs(float64(got[j]) - v); d > top {
						top, at = d, j
					}
				}
				if t.Logf("MPEG %d, rate %d, stream %d: peak %.2g, difference %.1e of it", version, rate, i, peak, top/peak); top > 4e-6*peak {
					t.Errorf("MPEG %d, rate %d, stream %d: sample %d of %d is %v, want %v", version, rate, i, at, len(want), got[at], want[at])
				}
			}
		}
	}
}

// sound is what testdata/gen.sh encodes.
func sound(ch int, t float64) float64 {
	if ch == 0 {
		return 0.3*math.Sin(2*math.Pi*440*t) + 0.4*math.Sin(2*math.Pi*(3000*t+900*t*t))*math.Exp(-20*math.Mod(t, 0.17))
	}
	return 0.3*math.Sin(2*math.Pi*550*t) + 0.4*math.Sin(2*math.Pi*(5000*t-900*t*t))*math.Exp(-30*math.Mod(t, 0.23))
}

// TestGapless compares files from LAME with what was encoded.
func TestGapless(t *testing.T) {
	for _, c := range []struct {
		name     string
		rate, ch int
		length   int
		noise    float64 // allowed, in parts of the power of the sound
	}{
		{"stereo.mp3", 44100, 2, 66150, 0.01},
		{"vbr.mp3", 48000, 1, 48000, 0.01},
		{"mpeg2.mp3", 22050, 2, 22050, 0.02},
		{"mpeg25.mp3", 11025, 1, 11025, 0.02},
	} {
		t.Run(c.name, func(t *testing.T) {
			file := testFile(t, c.name)
			r := open(t, bytes.NewReader(file))
			if f := r.Format(); f.SampleRate != c.rate || f.Channels != c.ch || f.Layout != audio.DefaultLayout(c.ch) || f.BitsPerSample != 0 {
				t.Errorf("format %+v", f)
			}
			if r.Length() != int64(c.length) || r.ended {
				t.Errorf("length %d, want %d from the header", r.Length(), c.length)
			}
			pcm, damaged := checkFile(t, file, 40)
			if len(pcm) != c.length*c.ch || damaged != 0 {
				t.Fatalf("%d samples, want %d; %d errors", len(pcm)/c.ch, c.length, damaged)
			}
			lineUp(t, pcm[:c.length*c.ch], c.rate, c.ch, c.noise)
		})
	}
	// What FFmpeg writes to Matroska begins at the first sample too. The
	// padding at the end stays.
	r := containers[0].reader(t, bytes.NewReader(testFile(t, "track.mka")))
	pcm, damaged := decodeAll(t, r)
	if len(pcm) < 2*22050 || damaged != 0 {
		t.Fatalf("Matroska: %d samples, %d errors", len(pcm)/2, damaged)
	}
	lineUp(t, pcm[:2*22050], 44100, 2, 0.02)
}

// lineUp fails unless pcm is sound with little noise. That is lowest where
// the samples line up.
func lineUp(t *testing.T, pcm []float32, rate, ch int, limit float64) {
	t.Helper()
	noise := func(shift int) float64 {
		var sum, all float64
		for i := 10; i < len(pcm)/ch-10; i++ {
			v := sound(0, float64(i)/float64(rate))
			sum += math.Pow(float64(pcm[(i+shift)*ch])-v, 2)
			all += v * v
		}
		return sum / all
	}
	n := noise(0)
	t.Logf("noise %.4f", n)
	if n > limit || noise(1) < n || noise(-1) < n {
		t.Errorf("noise %.4f, one sample later %.4f, one earlier %.4f", n, noise(1), noise(-1))
	}
}

// TestSeek seeks in random streams with every feature. The output has to
// be that of a straight decode bit for bit.
func TestSeek(t *testing.T) {
	for i := range few(12) {
		s := newSynth(uint64(300+i), 1+i%3, i/3%3, 150)
		s.mono = i%4 == 0
		s.crc = i%5 == 0
		s.kbit = i % 3 // 0 is variable, and 1 makes the longest reservoir
		if i%6 == 5 {
			s.free = 300
		}
		b := s.encode()
		if _, damaged := checkFile(t, b, 40); damaged != 0 {
			t.Errorf("stream %d: %d errors", i, damaged)
		}
		// Not from the start of the file.
		in := bytes.NewReader(append([]byte("something else"), b...))
		in.Seek(14, io.SeekStart)
		r := open(t, in)
		pcm, _ := decodeAll(t, r)
		checkSeek(t, r, pcm, 12345)
	}
}

func TestSeekErrors(t *testing.T) {
	b := testFile(t, "vbr.mp3")
	want, _ := decodeAll(t, open(t, bytes.NewReader(b)))
	r := open(t, noSeek{bytes.NewReader(b)})
	if err := r.SeekFrame(10); !errors.Is(err, audio.ErrNotSeekable) {
		t.Errorf("a stream: %v", err)
	}
	if r.Length() != 48000 {
		t.Errorf("length %d", r.Length())
	}
	got, _ := decodeAll(t, r)
	same(t, "after SeekFrame", got, want)

	r = open(t, bytes.NewReader(b))
	if err := r.SeekFrame(-1); err == nil || !strings.HasPrefix(err.Error(), "mp3: ") {
		t.Errorf("negative: %v", err)
	}
	got, _ = decodeAll(t, r)
	same(t, "after a negative position", got, want)
	if err := r.SeekFrame(math.MaxInt64); err != nil {
		t.Error(err)
	}
	if n, err := r.ReadFloat32(make([]float32, 10)); n != 0 || err != io.EOF {
		t.Errorf("past the end: %d, %v", n, err)
	}
}

// TestIndex thins out a full index.
func TestIndex(t *testing.T) {
	x := index{}
	const units = 32*maxIndex*5 + 17
	for i := int64(0); i < units; i++ {
		x.add(place{unit: i, pos: 10 * i})
		if len(x.places) > maxIndex {
			t.Fatal("too long")
		}
	}
	for _, v := range []int64{0, 1, 5000, units - 1} {
		p := x.last(unitOf, v)
		if q := x.last(posOf, 10*v+9); p.unit > v || v-p.unit > x.every || q != p {
			t.Errorf("unit %d: %d and %d, every %d", v, p.unit, q.unit, x.every)
		}
	}
	if x.places[0].unit != 0 || x.every != 32*8 {
		t.Errorf("first %d, every %d", x.places[0].unit, x.every)
	}
}

// infoFrame returns a frame for the start of s with a header that has the
// given fields.
func infoFrame(s *synth, name string, frames, size, delay, pad int) []byte {
	h := s.header()
	f := make([]byte, 400)
	copy(f, []byte{0xff, [4]byte{0, 0xfb, 0xf3, 0xe3}[s.version], 0, 0})
	for br := 1; br < 15; br++ {
		f[2] = byte(br)<<4 | byte(s.rate)<<2
		if s.mono {
			f[3] = 0xc0
		}
		if h, _ = parseHeader(f); h.size > 200 {
			break
		}
	}
	f = append(f, make([]byte, h.size)...)[:h.size]
	if name == "VBRI" {
		copy(f[36:], name)
		binary.BigEndian.PutUint32(f[46:], uint32(size))
		binary.BigEndian.PutUint32(f[50:], uint32(frames))
		return f
	}
	b := f[h.mainOffset:]
	copy(b, name)
	b[7] = 3 // frames and bytes
	binary.BigEndian.PutUint32(b[8:], uint32(frames))
	binary.BigEndian.PutUint32(b[12:], uint32(size))
	if delay > 0 {
		copy(b[16:], "LAME3.100")
		b[37], b[38], b[39] = byte(delay>>4), byte(delay<<4)|byte(pad>>8), byte(pad)
	}
	return f
}

// TestLength tries the headers that state the length, right and wrong.
func TestLength(t *testing.T) {
	const frames = 50
	for version := 1; version <= 3; version++ {
		s := newSynth(uint64(400+version), version, 0, frames)
		s.mono = version == 2
		b := s.encode()
		n := s.header().samples
		all, _ := checkFile(t, b, 5)
		ch := len(all) / n / frames
		size := len(b) + len(infoFrame(s, "Info", 0, 0, 0, 0))
		for _, c := range []struct {
			name                     string
			frames, size, delay, pad int
			length                   int   // of the output
			stated                   int64 // Length without counting, or -1
		}{
			{"Xing", frames, size, 0, 0, frames * n, frames * int64(n)},
			{"Info", frames, size, 0, 0, frames * n, frames * int64(n)},
			{"VBRI", frames, size, 0, 0, frames * n, frames * int64(n)},
			{"Xing", frames, size, 576, 1000, frames*n - 1576, frames*int64(n) - 1576},
			{"Xing", frames, size, 1105, 4095, frames*n - 5200, frames*int64(n) - 5200}, // whole frames are cut
			{"Xing", frames, size, 576, 100, frames*n - 676, frames*int64(n) - 676},     // more is in the decoder
			{"Xing", frames, size, 1, 0, frames*n - 1, frames*int64(n) - 1},
			{"Xing", 0, size, 576, 1000, frames*n - 1105, -1},
			{"Xing", frames + 1, size, 576, 1000, frames*n - 1105, frames*int64(n) + int64(n) - 1576}, // a wrong count
			{"Xing", frames - 9, size, 576, 1000, frames*n - 1105, (frames-9)*int64(n) - 1576},
			{"Xing", frames, size + 5000, 0, 0, frames * n, -1}, // cut off, or so it seems
			{"Xing", frames, size - 5000, 0, 0, frames * n, -1}, // something was added
			{"Xing", 1<<31 - 1, size, 0, 0, frames * n, -1},     // impossible
			{"Xing", frames, size, 4095, 4095, frames*n - 8190, frames*int64(n) - 8190},
		} {
			what := fmt.Sprintf("version %d, %+v", version, c)
			file := append(infoFrame(s, c.name, c.frames, c.size, c.delay, c.pad), b...)
			r := open(t, bytes.NewReader(file))
			if r.length != c.stated {
				t.Errorf("%s: length %d", what, r.length)
			}
			if c.stated < 0 && r.Length() != int64(c.length) {
				t.Errorf("%s: counted %d", what, r.Length())
			}
			got, damaged := decodeAll(t, r)
			if damaged != 0 || len(got) != c.length*ch {
				t.Fatalf("%s: %d errors, %d samples", what, damaged, len(got)/ch)
			}
			from := 0
			if c.delay > 0 {
				from = (c.delay + decoderDelay) * ch
			}
			k := min(len(got), len(all)-from)
			same(t, what, got[:k], all[from:][:k])
			for range few(20) {
				checkSeek(t, r, got, s.rng.Int64N(int64(c.length)))
			}
			checkSeek(t, r, got, int64(c.length-1))
			checkSeek(t, r, got, int64(c.length))
		}
	}
}

// TestInfoOnly opens a file that has a header but no sound.
func TestInfoOnly(t *testing.T) {
	s := newSynth(1, 1, 0, 0)
	f := infoFrame(s, "Info", 0, 0, 576, 0)
	r := open(t, bytes.NewReader(f))
	if n, err := r.ReadFloat32(make([]float32, 10)); n != 0 || err != io.EOF || r.Length() != 0 || r.Format().Channels != 2 {
		t.Errorf("%d, %v, length %d, %+v", n, err, r.Length(), r.Format())
	}
	if err := r.SeekFrame(0); err != nil {
		t.Error(err)
	}
	if n, err := r.ReadFloat32(make([]float32, 10)); n != 0 || err != io.EOF {
		t.Errorf("after SeekFrame: %d, %v", n, err)
	}
}

// id3 returns an ID3v2 tag with n bytes, among them false frame headers.
func id3(n int, footer bool) []byte {
	b := append([]byte("ID3\x04\x00\x00"), byte(n>>21&127), byte(n>>14&127), byte(n>>7&127), byte(n&127))
	b = append(b, bytes.Repeat([]byte("\xff\xfb\x90\x00\x00"), n/5+1)[:n]...)
	if footer {
		b[5] = 0x10
		b = append(b, "3DI\x04\x00\x10    "...)
	}
	return b
}

// ape returns an APE tag with a header and n bytes of items.
func ape(n int) []byte {
	b := make([]byte, 32, 64+n)
	copy(b, "APETAGEX\xd0\x07\x00\x00")
	binary.LittleEndian.PutUint32(b[12:], uint32(n+32))
	foot := bytes.Clone(b)
	binary.LittleEndian.PutUint32(b[20:], 0xa0000000)
	binary.LittleEndian.PutUint32(foot[20:], 0x80000000)
	b = append(b, bytes.Repeat([]byte("\xff\xfb\x90\x00\x00"), n/5+1)[:n]...)
	return append(b, foot...)
}

// TestTags puts tags and other things around the frames. None of them is
// damage.
func TestTags(t *testing.T) {
	v1 := append([]byte("TAG"), make([]byte, 125)...)
	extended := append([]byte("TAG+"), make([]byte, 223)...)
	for i, c := range []struct{ before, after [][]byte }{
		{[][]byte{id3(1000, false)}, [][]byte{v1}},
		{[][]byte{id3(1000, true), id3(0, false), id3(300000, false)}, [][]byte{ape(500), v1}},
		{nil, [][]byte{extended, v1}},
		{nil, [][]byte{ape(200000)}},
		{[][]byte{ape(77)}, [][]byte{id3(50, true)}},
		{nil, [][]byte{make([]byte, 5000)}},
		{[][]byte{make([]byte, 5000)}, [][]byte{[]byte("LYRICSBEGININD0000200000008LYRICS200"), v1}},
		{[][]byte{bytes.Repeat([]byte("\xff\xfa\x00 junk \xff"), 1000)}, nil},
	} {
		s := newSynth(uint64(500+i), 1+i%3, 0, 20)
		s.mono = i&1 == 0
		b := s.encode()
		want, _ := decodeAll(t, open(t, bytes.NewReader(b)))
		file := append(bytes.Join(c.before, nil), b...)
		file = append(file, bytes.Join(c.after, nil)...)
		got, damaged := checkFile(t, file, 10)
		if damaged != 0 {
			t.Errorf("%d: %d errors", i, damaged)
		}
		same(t, fmt.Sprint(i), got, want)
	}

	// A tag in the middle, as where files were put together.
	s := newSynth(520, 1, 0, 20)
	b := s.encode()
	want, _ := decodeAll(t, open(t, bytes.NewReader(b)))
	got, damaged := checkFile(t, bytes.Join([][]byte{b[:s.starts[9]], v1, id3(3000, false), b[s.starts[9]:]}, nil), 10)
	if damaged != 0 {
		t.Errorf("a tag in the middle: %d errors", damaged)
	}
	same(t, "a tag in the middle", got, want)
}

// TestJoinedFiles plays files that were put one behind another. Each is
// cut as its own header says.
func TestJoinedFiles(t *testing.T) {
	a := testFile(t, "stereo.mp3")
	want, _ := decodeAll(t, open(t, bytes.NewReader(a)))
	got, damaged := checkFile(t, bytes.Join([][]byte{a, a, a}, nil), 60)
	if damaged != 0 || len(got) != 3*len(want) {
		t.Fatalf("%d errors, %d samples, want 3 times %d", damaged, len(got), len(want))
	}
	for i := range 3 {
		// The first samples have a rest of the file before in them.
		part := got[i*len(want):][:len(want)]
		same(t, fmt.Sprint("file ", i), part[4000:], want[4000:])
	}
}

// TestDamage breaks a stream in one place. What is not hit has to stay as
// it is, at the same time.
func TestDamage(t *testing.T) {
	const frames, hit = 60, 20
	for seed := range uint64(few(8)) {
		for _, c := range []struct {
			name   string
			errs   int
			frames int // that can change: the reservoir spreads the damage
			gone   int // frames that are missing in the output
			crc    bool
			break_ func(s *synth, b []byte) []byte
		}{
			{"a frame without sync", 1, 4, 0, false, func(s *synth, b []byte) []byte {
				b[s.starts[hit]] = 0
				return b
			}},
			{"a frame is gone in part", 1, 4, 1, false, func(s *synth, b []byte) []byte {
				return append(b[:s.starts[hit]+50], b[s.starts[hit+1]-20:]...)
			}},
			{"zeros for two frames", 1, 5, 0, false, func(s *synth, b []byte) []byte {
				clear(b[s.starts[hit]:s.starts[hit+2]])
				return b
			}},
			{"a wrong checksum", 1, 1, 0, true, func(s *synth, b []byte) []byte {
				b[s.starts[hit]+12] ^= 1
				return b
			}},
			{"too many pairs", 1, 1, 0, false, func(s *synth, b []byte) []byte {
				w := &bitWriter{}
				h, _ := parseHeader(b[s.starts[hit]:])
				at := s.starts[hit] + h.sideOffset
				for _, v := range b[at:][:32] {
					w.put(int(v), 8)
				}
				copy(w.b[32:], []byte{1, 1, 1, 1, 1, 1, 1, 1, 1})
				copy(b[at:], w.bytes())
				return b
			}},
			{"the end is missing", 1, frames, 0, false, func(s *synth, b []byte) []byte {
				return b[:len(b)-30]
			}},
		} {
			s := newSynth(600+seed, 1, int(seed%3), frames)
			s.kbit = 9
			s.crc = c.crc
			b := s.encode()
			want, _ := decodeAll(t, open(t, bytes.NewReader(b)))
			got, damaged := checkFile(t, c.break_(s, bytes.Clone(b)), 20)
			if damaged != c.errs {
				t.Errorf("%s, stream %d: %d errors", c.name, seed, damaged)
			}
			const size = 2 * 1152
			if c.frames == frames {
				same(t, c.name, got, want[:len(want)-size])
				continue
			}
			// The bytes tell how much time is lost, so here it is one frame.
			gone := c.gone * size
			if len(got) != len(want)-gone {
				t.Errorf("%s, stream %d: %d samples, want %d", c.name, seed, len(got), len(want)-gone)
				continue
			}
			same(t, c.name, got[:hit*size], want[:hit*size])
			// One frame more for the overlap.
			end := (hit + c.frames + 1) * size
			same(t, c.name, got[end-gone:], want[end:])
		}
	}
}

// TestSilence checks that a lost frame fades out what was before and is
// silent then.
func TestSilence(t *testing.T) {
	s := newSynth(650, 1, 0, 40)
	b := s.encode()
	r := open(t, bytes.NewReader(append(b[:s.starts[10]:s.starts[10]], append(make([]byte, 20000), b[s.starts[10]:]...)...)))
	got, damaged := decodeAll(t, r)
	if damaged != 1 {
		t.Errorf("%d errors", damaged)
	}
	const size = 2 * 1152
	loud := func(pcm []float32) (n int) {
		for _, v := range pcm {
			if v != 0 {
				n++
			}
		}
		return n
	}
	if n := loud(got[10*size:][:size]); n == 0 {
		t.Error("the sound stops at once")
	}
	if n := loud(got[11*size:][:20000]); n != 0 {
		t.Errorf("%d samples in a gap are not 0", n)
	}
	if n := loud(got[len(got)-size:]); n == 0 {
		t.Error("the end is silent")
	}
}

// TestCutStart begins in the middle of a stream, where the first frames
// need main data from before.
func TestCutStart(t *testing.T) {
	s := newSynth(660, 1, 0, 60)
	s.kbit = 5
	b := s.encode()
	want, _ := decodeAll(t, open(t, bytes.NewReader(b)))
	for _, at := range []int{s.starts[20], s.starts[23] + 7} {
		first := 20
		if at != s.starts[20] {
			first = 24
		}
		got, damaged := checkFile(t, b[at:], 10)
		if damaged != 0 {
			t.Errorf("%d errors", damaged)
		}
		const size = 2 * 1152
		if len(got) != (60-first)*size {
			t.Fatalf("%d frames", len(got)/size)
		}
		same(t, "after the start", got[10*size:], want[(first+10)*size:])
	}
}

// TestWrongChecksums decodes a stream whose checksums are all wrong.
func TestWrongChecksums(t *testing.T) {
	s := newSynth(670, 1, 0, 30)
	s.crc = true
	b := s.encode()
	want, _ := decodeAll(t, open(t, bytes.NewReader(b)))
	for _, at := range s.starts[:30] {
		b[at+4] ^= 0x55
	}
	got, damaged := decodeAll(t, open(t, bytes.NewReader(b)))
	if damaged != 0 {
		t.Errorf("%d errors", damaged)
	}
	same(t, "wrong checksums", got, want)
}

// TestChannels mixes mono and stereo frames.
func TestChannels(t *testing.T) {
	mono, stereo := newSynth(680, 1, 0, 12), newSynth(681, 1, 0, 12)
	mono.mono = true
	mono.rng, stereo.rng = rand.New(rand.NewPCG(1, 1)), rand.New(rand.NewPCG(2, 2))
	a, b := mono.encode(), stereo.encode()
	const size = 1152
	one, _ := decodeAll(t, open(t, bytes.NewReader(a)))
	two, _ := decodeAll(t, open(t, bytes.NewReader(b)))

	got, damaged := checkFile(t, append(bytes.Clone(b), a...), 10)
	if damaged != 0 || len(got) != 24*2*size {
		t.Fatalf("stereo first: %d errors, %d samples", damaged, len(got))
	}
	same(t, "stereo first", got[:12*2*size], two)
	for i, v := range one[size:] {
		if at := 13*2*size + 2*i; got[at] != v || got[at+1] != v {
			t.Fatalf("mono sample %d is %v, want %v", i, got[at:at+2], v)
		}
	}

	got, damaged = checkFile(t, append(bytes.Clone(a), b...), 10)
	if damaged != 0 || len(got) != 24*size {
		t.Fatalf("mono first: %d errors, %d samples", damaged, len(got))
	}
	same(t, "mono first", got[:12*size], one)
	for i := size; i < 12*size; i++ {
		if want := two[2*i]*0.5 + two[2*i+1]*0.5; math.Abs(float64(got[12*size+i]-want)) > 1e-5 {
			t.Fatalf("mixed sample %d is %v, want %v", i, got[12*size+i], want)
		}
	}
}

// TestNotMP3 checks that other files are refused, and soon.
func TestNotMP3(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 3))
	noise := make([]byte, 4<<20)
	for i := range noise {
		noise[i] = byte(rng.Uint32())
	}
	s := newSynth(690, 1, 0, 40)
	good := s.encode()
	other := newSynth(691, 1, 1, 40).encode()
	var apart []byte // frames that do not follow each other
	for i, at := range s.starts[:40] {
		apart = append(append(apart, good[at:s.starts[i+1]]...), "gap"...)
	}
	layer2 := make([]byte, 5000)
	layer1 := make([]byte, 5000)
	for i := 0; i+418 < 5000; i += 417 {
		copy(layer2[i:], "\xff\xfd\x80\x00") // 128 kbit/s, 417 bytes
	}
	for i := 0; i+418 < 5000; i += 416 {
		copy(layer1[i:], "\xff\xff\xc0\x00") // 384 kbit/s
	}
	sync := bytes.Repeat([]byte("\xff\xfb"), 1<<20)
	free := bytes.Repeat([]byte("\xff\xfb\x00\x00"), 1<<18)
	for i := range free { // free format headers without order
		if rng.IntN(20) == 0 {
			free[i] = byte(rng.Uint32())
		}
	}
	for _, c := range []struct {
		name string
		in   []byte
		want error
	}{
		{"nothing", nil, ErrFormat},
		{"three bytes", []byte("\xff\xfb\x90"), ErrFormat},
		{"half a frame", good[:s.starts[1]/2], ErrFormat},
		{"noise", noise, ErrFormat},
		{"zeros", make([]byte, 1<<20), ErrFormat},
		{"ones", bytes.Repeat([]byte{0xff}, 1<<20), ErrFormat},
		{"sync words", sync, ErrFormat},
		{"free headers", free, ErrFormat},
		{"text", bytes.Repeat([]byte("MP3 is not dead. "), 1<<16), ErrFormat},
		{"only a tag", id3(300, false), ErrFormat},
		{"frames with gaps", apart, ErrFormat},
		{"noise before", append(bytes.Clone(noise[:DefaultMaxJunk+DefaultMaxJunk/100]), good...), ErrFormat},
		{"MP4", append([]byte("\x00\x00\x00\x18ftypM4A "), good...), ErrFormat},
		{"Matroska", testFile(t, "track.mka"), ErrFormat},
		{"AVI", append([]byte("RIFF\x00\x00\x00\x00AVI "), good...), ErrFormat},
		{"Layer I", layer1, ErrUnsupported},
		{"Layer II", layer2, ErrUnsupported},
	} {
		if slow && c.name == "free headers" {
			continue
		}
		in := bytes.NewReader(c.in)
		start := time.Now()
		_, err := NewReader(noSeek{in}, nil)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s: takes %v", c.name, d)
		}
		if read := len(c.in) - in.Len(); read > 2*DefaultMaxJunk && c.name != "zeros" {
			t.Errorf("%s: reads %d bytes", c.name, read)
		}
	}
	if !errors.Is(ErrUnsupported, errors.ErrUnsupported) {
		t.Error("ErrUnsupported")
	}

	// MaxJunk, and a WAV file around the frames.
	junk := bytes.Repeat([]byte("junk\x00"), 25)
	junk = append(junk, 1)
	if _, err := NewReader(bytes.NewReader(append(junk, good...)), &Options{MaxJunk: 100}); !errors.Is(err, ErrFormat) {
		t.Errorf("MaxJunk 100: %v", err)
	}
	if _, err := NewReader(bytes.NewReader(append(junk, good...)), &Options{MaxJunk: 101}); err != nil {
		t.Errorf("MaxJunk 101: %v", err)
	}
	if _, err := NewReader(bytes.NewReader(append([]byte("RIFF\x00\x00\x00\x00WAVEfmt "), good...)), nil); err != nil {
		t.Errorf("WAV: %v", err)
	}

	// Another sample rate later.
	r := open(t, bytes.NewReader(append(bytes.Clone(good), other...)))
	n := 0
	buf := make([]float32, 5000)
	for {
		k, err := r.ReadFloat32(buf)
		if n += k; err != nil {
			if !errors.Is(err, ErrUnsupported) {
				t.Errorf("change of the rate: %v", err)
			}
			break
		}
	}
	if n != 40*2*1152 || r.Length() != 40*1152 {
		t.Errorf("%d samples before the change, length %d", n, r.Length())
	}
	if err := r.SeekFrame(1000); err != nil {
		t.Error(err)
	}
	if err := r.SeekFrame(41 * 1152); !errors.Is(err, ErrUnsupported) {
		t.Errorf("SeekFrame past the change: %v", err)
	}
}

// TestLatency checks that a frame of a live stream can be read as soon as
// its last byte is there.
func TestLatency(t *testing.T) {
	s := newSynth(700, 1, 0, 50)
	b := s.encode()
	c := &counter{r: bytes.NewReader(b)}
	r := open(t, c)
	if c.n > s.starts[4] {
		t.Errorf("NewReader reads %d bytes, 4 frames are %d", c.n, s.starts[4])
	}
	buf := make([]float32, 2*1152)
	for i := range 50 {
		if n, err := r.ReadFloat32(buf); n != len(buf) || err != nil {
			t.Fatal(n, err)
		}
		if i >= 4 && c.n != s.starts[i+1] {
			t.Fatalf("frame %d ends at %d, %d bytes were read", i, s.starts[i+1], c.n)
		}
	}
}

// counter reads one byte at a time, unless it is fast, and counts them.
type counter struct {
	r    io.Reader
	n    int
	fast bool
}

func (c *counter) Read(p []byte) (int, error) {
	if !c.fast {
		p = p[:min(len(p), 1)]
	}
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// TestReadErrors reads from an input that fails.
func TestReadErrors(t *testing.T) {
	s := newSynth(710, 1, 0, 20)
	b := s.encode()
	bad := errors.New("bad sector")
	for _, n := range []int{0, 2, 100, s.starts[10], s.starts[10] + 60} {
		in := io.MultiReader(bytes.NewReader(b[:n]), iotest.ErrReader(bad))
		r, err := NewReader(in, nil)
		if n > 1000 && err != nil {
			t.Fatal(err)
		}
		buf := make([]float32, 5000)
		for err == nil {
			_, err = r.ReadFloat32(buf)
		}
		if !errors.Is(err, bad) || !strings.HasPrefix(err.Error(), "mp3: ") {
			t.Errorf("after %d bytes: %v", n, err)
		}
	}
	if _, err := NewReader(iotest.ErrReader(nil), nil); !errors.Is(err, io.ErrNoProgress) {
		t.Errorf("an input that gives nothing: %v", err)
	}
	r := open(t, bytes.NewReader(b))
	for range 2 {
		if n, err := r.ReadFloat32(make([]float32, 1)); n != 0 || err != io.ErrShortBuffer {
			t.Errorf("short buffer: %d, %v", n, err)
		}
	}
	if n, err := r.ReadFloat32(make([]float32, 5)); n != 4 || err != nil {
		t.Errorf("after a short buffer: %d, %v", n, err)
	}
}

// sparse is a file of zeros with parts in it.
type sparse struct {
	size, pos int64
	parts     map[int64][]byte
	read      int64
}

func (s *sparse) Read(p []byte) (int, error) {
	if s.pos >= s.size {
		return 0, io.EOF
	}
	p = p[:min(int64(len(p)), s.size-s.pos)]
	clear(p)
	for at, b := range s.parts {
		if at < s.pos+int64(len(p)) && s.pos < at+int64(len(b)) {
			if at >= s.pos {
				copy(p[at-s.pos:], b)
			} else {
				copy(p, b[s.pos-at:])
			}
		}
	}
	s.pos += int64(len(p))
	s.read += int64(len(p))
	return len(p), nil
}

func (s *sparse) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += s.pos
	case io.SeekEnd:
		off += s.size
	}
	s.pos = off
	return off, nil
}

// TestSparseFile has little sound in a very large file.
func TestSparseFile(t *testing.T) {
	b := newSynth(720, 1, 0, 20).encode()
	var in *sparse
	var r *Reader
	if few(4) == 4 { // it reads 256 MiB
		in = &sparse{size: 1 << 40, parts: map[int64][]byte{0: b}}
		r = open(t, in)
		if n := r.Length(); n != 20*1152 {
			t.Errorf("length %d", n)
		}
		if err := r.SeekFrame(1 << 40); err != nil {
			t.Error(err)
		}
		if in.read > 2*maxLost+(10<<20) {
			t.Errorf("reads %d MB", in.read>>20)
		}
	}
	// Tags are jumped over.
	tag := []byte("ID3\x04\x00\x00\x7f\x7f\x7f\x7f")
	in = &sparse{size: 1<<28 + 9 + int64(len(b)), parts: map[int64][]byte{0: tag, 1<<28 + 9: b}}
	r = open(t, in)
	if n := r.Length(); n != 20*1152 {
		t.Errorf("length behind a tag: %d", n)
	}
	if in.read > 1<<20 {
		t.Errorf("reads %d bytes", in.read)
	}
}

// TestDamagedAlways has damage in every frame. Time and output are in
// proportion to the input.
func TestDamagedAlways(t *testing.T) {
	s := newSynth(730, 3, 0, 300)
	s.mono = true
	s.kbit = 1
	b := s.encode()
	for i := range b {
		if s.rng.IntN(60) == 0 {
			b[i] = byte(s.rng.Uint32())
		}
	}
	r, err := NewReader(bytes.NewReader(append(s.encode()[:s.starts[4]], b...)), nil)
	if err != nil {
		t.Fatal(err)
	}
	got, damaged := decodeAll(t, r)
	if damaged < 10 || len(got) < 200*576 || len(got) > 400*576 {
		t.Errorf("%d errors, %d frames", damaged, len(got)/576)
	}
}

func TestNoAllocs(t *testing.T) {
	r := open(t, bytes.NewReader(testFile(t, "stereo.mp3")))
	buf := make([]float32, 2*1152)
	if n := testing.AllocsPerRun(40, func() {
		if _, err := r.ReadFloat32(buf); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Errorf("%v allocations for a read", n)
	}
}

// BenchmarkDecode reports how many times faster than real time a file
// decodes.
func BenchmarkDecode(b *testing.B) {
	for _, name := range []string{"stereo.mp3", "vbr.mp3", "mpeg2.mp3"} {
		b.Run(name, func(b *testing.B) {
			file := testFile(b, name)
			buf := make([]float32, 4096)
			r := open(b, bytes.NewReader(file))
			seconds := float64(r.Length()) / float64(r.f.SampleRate)
			b.ReportAllocs()
			for b.Loop() {
				if err := r.SeekFrame(0); err != nil {
					b.Fatal(err)
				}
				for {
					if _, err := r.ReadFloat32(buf); err == io.EOF {
						break
					} else if err != nil {
						b.Fatal(err)
					}
				}
			}
			b.ReportMetric(seconds*float64(b.N)/b.Elapsed().Seconds(), "x-real-time")
		})
	}
}

func BenchmarkSeek(b *testing.B) {
	s := newSynth(740, 1, 0, 2000)
	r := open(b, bytes.NewReader(s.encode()))
	buf := make([]float32, 2)
	b.ReportAllocs()
	for b.Loop() {
		if err := r.SeekFrame(s.rng.Int64N(2000 * 1152)); err != nil {
			b.Fatal(err)
		}
		if _, err := r.ReadFloat32(buf); err != nil {
			b.Fatal(err)
		}
	}
}
