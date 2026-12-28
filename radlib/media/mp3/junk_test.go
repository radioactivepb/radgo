package mp3

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

// quietPCM returns n bytes of a quiet recording with 16 bits: noise of a
// few steps on a low tone.
func quietPCM(n int, level float64) []byte {
	rng := rand.New(rand.NewPCG(uint64(n), uint64(level)))
	b := make([]byte, 0, n+1)
	for i := 0; len(b) < n; i++ {
		v := level*math.Sin(float64(i)/80) + rng.Float64()*3 - 1.5
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(math.Round(v))))
	}
	return b[:n]
}

// stripes returns the rows of a black and white pattern.
func stripes(n, width int) []byte {
	b := make([]byte, n)
	for i := range b {
		if i/width&1 == 0 {
			b[i] = 0xff
		}
	}
	return b
}

// other returns data that is not MP3, but has bytes in it that look like
// headers of frames.
func other() map[string][]byte {
	m := map[string][]byte{
		"zeros": make([]byte, 400<<10),
		"a square wave with the look of 128 kbit/s": bytes.Repeat(append(bytes.Repeat([]byte("\xff\xfb"), 24), make([]byte, 24)...), 4000),
	}
	for _, level := range []float64{0, 1, 3, 20, 100} {
		m[fmt.Sprintf("PCM of level %v", level)] = quietPCM(100<<10, level)
	}
	for _, width := range []int{1, 2, 3, 4, 8, 16, 100} {
		m[fmt.Sprintf("stripes of %d bytes", width)] = stripes(12000, width)
	}
	// A table as in a font: offsets that go up, and missing ones between.
	var font []byte
	for i := range 6000 {
		v := uint16(0xffff)
		if i%3 > 0 {
			v = uint16(i * 7 % 5000)
		}
		font = binary.BigEndian.AppendUint16(font, v)
	}
	m["font table"] = font
	// Numbers of 32 bits, some of them small and negative.
	var table []byte
	for i := range 6000 {
		table = binary.LittleEndian.AppendUint32(table, uint32(int32(i%8*4-40000+i%5)))
	}
	m["jump table"] = table
	// What a header needs to look like a frame that repeats itself.
	for _, c := range []struct {
		name string
		head string
		size int
	}{
		{"Layer I", "\xff\xff\x10\x00", 32},
		{"free format, Layer I", "\xff\xff\x00\x00", 100},
		{"free format, Layer II", "\xff\xfd\x00\x00", 100},
		{"free format, Layer III", "\xff\xfb\x00\x00", 100},
	} {
		one := make([]byte, c.size)
		copy(one, c.head)
		m[c.name] = append([]byte("junk"), bytes.Repeat(one, 100)...)
	}
	// Two frames of Layer III and then zeros.
	two := make([]byte, 3000)
	copy(two[100:], "\xff\xfb\x90\x00")
	copy(two[517:], "\xff\xfb\x90\x00")
	m["two frames and zeros"] = append([]byte("junk"), two...)
	return m
}

// TestOtherData refuses data that is not MP3, and finds good frames behind
// it.
func TestOtherData(t *testing.T) {
	s := newSynth(1000, 1, 0, 30)
	good := s.encode()
	want, _ := decodeAll(t, open(t, bytes.NewReader(good)))
	for name, b := range other() {
		if _, err := NewReader(bytes.NewReader(b), nil); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
		got, damaged := checkFile(t, append(b[:len(b):len(b)], good...), 5)
		if damaged != 0 {
			t.Errorf("behind %s: %d errors", name, damaged)
		}
		same(t, "behind "+name, got, want)
	}

	// A real WAVE file, with a content that looks like MP3.
	for _, pcm := range [][]byte{quietPCM(100<<10, 2), good} {
		var out bytes.Buffer
		w, err := wav.NewWriter(&out, audio.Format{SampleRate: 44100, Channels: 2, Layout: audio.Stereo, BitsPerSample: 16}, nil)
		if err != nil {
			t.Fatal(err)
		}
		x := make([]int32, len(pcm)/4*2)
		for i := range x {
			x[i] = int32(int16(binary.LittleEndian.Uint16(pcm[2*i:])))
		}
		if err := errors.Join(w.WriteInt32(x), w.Close()); err != nil {
			t.Fatal(err)
		}
		if _, err := NewReader(bytes.NewReader(out.Bytes()), nil); !errors.Is(err, ErrFormat) {
			t.Errorf("WAVE: %v", err)
		}
	}
	// And one that says that it holds MP3.
	head := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x1e\x00\x00\x00\x55\x00\x02\x00\x44\xac\x00\x00\x80\x3e\x00\x00\x01\x00\x00\x00" +
		"\x0c\x00\x01\x00\x02\x00\x00\x00\xa1\x01\x01\x00\x71\x05data\x00\x00\x00\x00")
	got, _ := decodeAll(t, open(t, bytes.NewReader(append(head, good...))))
	same(t, "MP3 in WAVE", got, want)
}

// layer2 returns n empty frames of Layer II.
func layer2(n int) []byte {
	frame := make([]byte, 417)
	copy(frame, "\xff\xfd\x80\x00")
	return bytes.Repeat(frame, n)
}

// TestLayer2 has frames of Layer II, before Layer III and without.
func TestLayer2(t *testing.T) {
	s := newSynth(1010, 1, 0, 30)
	good := s.encode()
	want, _ := decodeAll(t, open(t, bytes.NewReader(good)))
	for _, c := range []struct {
		name    string
		b       []byte
		want    error
		samples int // per channel, of silence
	}{
		{"alone", layer2(20), nil, 20 * 1152},
		{"behind a tag", append(id3(100, false), layer2(20)...), nil, 20 * 1152},
		{"a short file", layer2(3), nil, 3 * 1152},
		{"behind junk", append([]byte("junk"), layer2(20)...), nil, 20 * 1152},
		{"behind junk, a short file", append([]byte("junk"), layer2(3)...), nil, 3 * 1152},
		{"behind junk, not enough", append(append([]byte("junk"), layer2(4)...), "more junk"...), ErrFormat, 0},
		{"a few, and Layer III", append(layer2(4), good...), nil, 0},
	} {
		r, err := NewReader(bytes.NewReader(c.b), nil)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if err != nil {
			continue
		}
		got, _ := decodeAll(t, r)
		switch {
		case c.samples == 0:
			same(t, c.name, got, want)
		case len(got) != 2*c.samples || slices.ContainsFunc(got, func(v float32) bool { return v != 0 }):
			t.Errorf("%s: %d samples, want %d of silence", c.name, len(got), 2*c.samples)
		}
	}
}

// TestWrongID3 has a tag that states a wrong size, or padding behind it.
func TestWrongID3(t *testing.T) {
	s := newSynth(1020, 1, 0, 30)
	good := s.encode()
	want, _ := decodeAll(t, open(t, bytes.NewReader(good)))
	rng := rand.New(rand.NewPCG(1, 1))
	cover := make([]byte, 5<<20)
	for i := range cover {
		if cover[i] = byte(rng.Uint32()); i > 0 && cover[i-1] == 0xff {
			cover[i] = 0 // as in a JPEG file
		}
	}
	for _, c := range []struct {
		name string
		in   [][]byte
	}{
		{"too small", [][]byte{id3(100, false), cover, good}},
		{"too large", [][]byte{[]byte("ID3\x04\x00\x00\x7f\x7f\x7f\x7f"), cover, good}},
		{"zeros behind it", [][]byte{id3(100, false), make([]byte, 300<<10), good}},
		{"more zeros", [][]byte{id3(100, false), make([]byte, 10<<20), cover, good}},
		{"zeros alone", [][]byte{make([]byte, 300<<10), good}},
	} {
		file := bytes.Join(c.in, nil)
		got, damaged := decodeAll(t, open(t, bytes.NewReader(file)))
		if damaged != 0 {
			t.Errorf("%s: %d errors", c.name, damaged)
		}
		same(t, c.name, got, want)
		if c.name == "too small" {
			if _, err := NewReader(bytes.NewReader(file), &Options{MaxJunk: 1 << 20}); !errors.Is(err, ErrFormat) {
				t.Errorf("%s, MaxJunk 1 MiB: %v", c.name, err)
			}
		}
	}
	// Behind zeros a short file counts as it does without them.
	short := newSynth(1020, 1, 0, 3).encode()
	want, _ = decodeAll(t, open(t, bytes.NewReader(short)))
	for _, n := range []int{1, 7, 4096} {
		for _, tag := range [][]byte{nil, id3(100, false)} {
			file := bytes.Join([][]byte{tag, make([]byte, n), short}, nil)
			got, _ := decodeAll(t, open(t, bytes.NewReader(file)))
			same(t, fmt.Sprintf("%d zeros, tag of %d", n, len(tag)), got, want)
		}
	}
	// Both have an end.
	for _, fill := range []byte{0, 1} {
		in := io.MultiReader(bytes.NewReader(id3(100, false)), io.LimitReader(same8(fill), 1<<40))
		c := &counter{r: in, fast: true}
		if _, err := NewReader(c, nil); !errors.Is(err, ErrFormat) || c.n > 2*maxLead+(1<<20) {
			t.Errorf("a stream of %d: %v after %d bytes", fill, err, c.n)
		}
	}
}

// same8 is an endless stream of one byte.
type same8 byte

func (s same8) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(s)
	}
	return len(p), nil
}

// TestHoles takes bytes out of streams with a variable bit rate and
// compares the length of the silence with what is lost.
func TestHoles(t *testing.T) {
	for _, size := range []int{4 << 10, 16 << 10} {
		var sum, top float64
		n := 0
		for i := range few(16) {
			s := newSynth(uint64(1100+i), 1, 0, 300)
			b := s.encode()
			first := 100 + s.rng.IntN(50)
			last := first
			for s.starts[last]-s.starts[first] < size {
				last++
			}
			clear(b[s.starts[first]:s.starts[last]])
			got, damaged := checkFile(t, b, 3)
			if damaged != 1 {
				t.Errorf("%d errors", damaged)
			}
			off := math.Abs(float64(len(got)/2/1152-300)) * 1152 / 44100
			sum += off
			top = max(top, off)
			n++
		}
		t.Logf("holes of %d KB: the length is off by %.2f s, at most %.2f s", size>>10, sum/float64(n), top)
		// The sizes of the frames here are random from 1 to 10, so the last
		// one alone would be off by much more.
		if limit := float64(size) / (16 << 10); sum/float64(n) > 0.2*limit+0.05 || top > 0.6*limit+0.15 {
			t.Errorf("holes of %d KB: the length is off by %.2f s, at most %.2f s", size>>10, sum/float64(n), top)
		}
	}
}

// apeV1 returns an APE tag without a header.
func apeV1(n int, version uint32) []byte {
	b := ape(n)[32:]
	rng := rand.New(rand.NewPCG(uint64(n), 1))
	for i := range b[:n] {
		b[i] = byte(rng.Uint32())
	}
	copy(b[:min(n, 14)], "\x05\x00\x00\x00\x00\x00\x00\x00Title\x00")
	foot := b[n:]
	binary.LittleEndian.PutUint32(foot[8:], version)
	if version == 1000 {
		clear(foot[20:24])
	}
	return b
}

// TestAPEFooter has tags that only their end tells.
func TestAPEFooter(t *testing.T) {
	v1 := append([]byte("TAG"), make([]byte, 125)...)
	s := newSynth(1200, 1, 0, 40)
	b := s.encode()
	want, _ := decodeAll(t, open(t, bytes.NewReader(b)))
	for _, version := range []uint32{1000, 2000} {
		for _, size := range []int{0, 77, 40000, 200000} {
			tag := apeV1(size, version)
			for name, file := range map[string][]byte{
				"at the end":         append(bytes.Clone(b), tag...),
				"before ID3v1":       append(append(bytes.Clone(b), tag...), v1...),
				"behind zeros":       append(append(bytes.Clone(b), make([]byte, 99)...), tag...),
				"in the middle":      bytes.Join([][]byte{b[:s.starts[20]], tag, b[s.starts[20]:]}, nil),
				"with ID3v1 between": bytes.Join([][]byte{b[:s.starts[20]], tag, v1, b[s.starts[20]:]}, nil),
			} {
				name = fmt.Sprintf("version %d, %d bytes, %s", version, size, name)
				got, damaged := checkFile(t, file, 5)
				if damaged != 0 {
					t.Errorf("%s: %d errors", name, damaged)
				}
				same(t, name, got, want)
			}
		}
	}
	// A footer that does not fit is damage like all else.
	tag := apeV1(5000, 2000)
	if _, damaged := checkFile(t, append(bytes.Clone(b), tag[10:]...), 5); damaged != 1 {
		t.Errorf("half a tag: %d errors", damaged)
	}
	if _, damaged := checkFile(t, bytes.Join([][]byte{b, []byte("something"), tag}, nil), 5); damaged != 1 {
		t.Errorf("something before a tag: %d errors", damaged)
	}
}

// TestTooLoud changes the gain in some granules to the highest one.
func TestTooLoud(t *testing.T) {
	for i := range few(20) {
		s := newSynth(uint64(1300+i), 1+i%3, 0, 60)
		s.mono = true
		b := s.encode()
		want, _ := decodeAll(t, open(t, bytes.NewReader(b)))
		at := 0
		for _, hit := range []int{20, 21, 40} {
			// The gain is behind 9+5+4 or 8+1 bits, 12 and 9.
			h, _ := parseHeader(b[s.starts[hit]:])
			side := b[s.starts[hit]+h.sideOffset:]
			bit := 18 + 21
			if h.version != 1 {
				bit = 9 + 21
			}
			for j := bit; j < bit+8; j++ {
				side[j/8] |= 0x80 >> (j % 8)
			}
			at = hit * h.samples
		}
		got, damaged := checkFile(t, b, 60)
		for j, v := range got {
			if v > maxLevel || v < -maxLevel {
				t.Fatalf("stream %d: sample %d is %v", i, j, v)
			}
		}
		if len(got) != len(want) {
			t.Fatalf("%d samples, want %d", len(got), len(want))
		}
		size := s.header().samples
		same(t, "before", got[:20*size], want[:20*size])
		same(t, "behind", got[at+4*size:], want[at+4*size:])
		same(t, "between", got[25*size:40*size], want[25*size:40*size])
		// An empty granule stays silent whatever its gain is.
		changed := 0
		for _, hit := range []int{20, 40} {
			for j := hit * size; j < (hit+1)*size; j++ {
				if got[j] != want[j] {
					changed++
					break
				}
			}
		}
		if damaged > 3 || damaged < changed-1 {
			t.Errorf("stream %d: %d errors, %d places changed", i, damaged, changed)
		}
	}
}

// TestLengthLater has an input that fails while Length counts.
func TestLengthLater(t *testing.T) {
	b := newSynth(1400, 1, 0, 400).encode()
	in := &badSeek{bytes.NewReader(b), 1 << 30}
	r := open(t, in)
	in.n = 1
	if n := r.Length(); n != -1 {
		t.Errorf("length %d", n)
	}
	in.n = 1 << 30
	if n := r.Length(); n != 400*1152 {
		t.Errorf("length %d after an error", n)
	}
	// The end is known when all has been read.
	in = &badSeek{bytes.NewReader(b), 1 << 30}
	r = open(t, in)
	pcm, _ := decodeAll(t, r)
	in.n = 0
	if n := r.Length(); n != int64(len(pcm)/2) {
		t.Errorf("length %d after reading everything", n)
	}
}

// TestFarOff has a long hole. Its end is kept, so that it is searched only
// once.
func TestFarOff(t *testing.T) {
	s := newSynth(1500, 1, 0, 80)
	b := s.encode()
	hole := bytes.Repeat([]byte{0xff}, few(20)<<20)
	c := &countSeek{ReadSeeker: bytes.NewReader(bytes.Join([][]byte{b[:s.starts[10]], hole, b[s.starts[10]:]}, nil))}
	r := open(t, c)
	want, _ := decodeAll(t, r)
	for _, pos := range []int64{70 * 1152, 50 * 1152, 60 * 1152} {
		c.n = 0
		checkSeek(t, r, want, pos)
		if c.n > 2<<20 {
			t.Errorf("SeekFrame(%d) reads %d bytes", pos, c.n)
		}
	}
	checkSeek(t, r, want, 9*1152)
	checkSeek(t, r, want, 12*1152)
}

// countSeek counts the bytes that are read.
type countSeek struct {
	io.ReadSeeker
	n int
}

func (c *countSeek) Read(p []byte) (int, error) {
	n, err := c.ReadSeeker.Read(p)
	c.n += n
	return n, err
}
