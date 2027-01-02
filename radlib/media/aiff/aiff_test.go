package aiff

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"testing/iotest"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
)

// onlyReader hides Seek.
type onlyReader struct{ io.Reader }

// chunk returns a chunk with its padding.
func chunk(id string, body []byte) []byte {
	b := binary.BigEndian.AppendUint32([]byte(id), uint32(len(body)))
	b = append(b, body...)
	if len(body)&1 != 0 {
		b = append(b, 0)
	}
	return b
}

// extendedBytes returns an 80-bit floating-point number.
func extendedBytes(v float64) []byte {
	frac, exp := math.Frexp(math.Abs(v))
	e := uint16(0)
	if v != 0 {
		e = uint16(exp - 1 + 16383)
	}
	if v < 0 {
		e |= 0x8000
	}
	b := binary.BigEndian.AppendUint16(nil, e)
	return binary.BigEndian.AppendUint64(b, uint64(math.Ldexp(frac, 64)))
}

// comm returns the COMM chunk; with a compression type that of AIFF-C.
func comm(channels, frames, bits int, rate float64, kind string) []byte {
	be := binary.BigEndian
	b := be.AppendUint16(nil, uint16(channels))
	b = be.AppendUint32(b, uint32(frames))
	b = be.AppendUint16(b, uint16(bits))
	b = append(b, extendedBytes(rate)...)
	if kind != "" {
		b = append(append(b, kind...), 0, 0)
	}
	return chunk("COMM", b)
}

// ssnd returns the SSND chunk, with offset bytes before the samples.
func ssnd(offset int, data []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(offset))
	b = binary.BigEndian.AppendUint32(b, 0)
	b = append(b, make([]byte, offset)...)
	return chunk("SSND", append(b, data...))
}

// form puts chunks in a file; compressed says AIFF-C.
func form(compressed bool, chunks ...[]byte) []byte {
	kind := "AIFF"
	if compressed {
		kind = "AIFC"
		chunks = append([][]byte{chunk("FVER", []byte{0xa2, 0x80, 0x51, 0x40})}, chunks...)
	}
	return chunk("FORM", append([]byte(kind), bytes.Join(chunks, nil)...))
}

// store writes samples of bits bits in their compression type, as the
// format does: at the top of whole bytes.
func store(samples []int32, bits int, kind string) (data []byte, stored int) {
	width := (bits + 7) / 8
	for _, v := range samples {
		u := uint32(v) << (width*8 - bits)
		for i := range width {
			at := width - 1 - i
			if kind == "sowt" {
				at = i
			}
			x := byte(u >> (8 * at))
			if kind == "raw " {
				x ^= 0x80
			}
			data = append(data, x)
		}
	}
	return data, width * 8
}

// read reads everything with a buffer of an odd size.
func read[T int32 | float32](t testing.TB, f func([]T) (int, error), ch int) []T {
	t.Helper()
	var out []T
	buf := make([]T, 7*ch+ch/2)
	for {
		n, err := f(buf)
		if n%ch != 0 || (err != nil) != (n == 0) {
			t.Fatalf("read gave %d samples and %v", n, err)
		}
		out = append(out, buf[:n]...)
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func open(t testing.TB, r io.Reader) *Reader {
	t.Helper()
	d, err := NewReader(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestIntegers has every size of integer samples in every way of storing
// them, with seeks, with and without Seek of the input.
func TestIntegers(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for bits := 1; bits <= 32; bits++ {
		for _, kind := range []string{"", "NONE", "twos", "sowt", "in24", "in32", "raw "} {
			if kind == "in24" && bits != 24 || kind == "in32" && bits != 32 || kind == "raw " && bits > 8 {
				continue
			}
			for _, ch := range []int{1, 2, 3, 6} {
				const frames = 301
				src := make([]int32, frames*ch)
				for i := range src {
					src[i] = int32(rng.Uint32()) >> (32 - bits)
				}
				data, stored := store(src, bits, kind)
				file := form(kind != "", comm(ch, frames, bits, 44100, kind), ssnd(bits%3*2, data), chunk("NAME", []byte("after")))
				want := make([]int32, len(src))
				for i, v := range src {
					want[i] = v << (stored - bits)
				}
				layout := audio.Layout(0)
				if ch <= 4 {
					layout = audio.DefaultLayout(ch)
				}
				format := audio.Format{SampleRate: 44100, Channels: ch, BitsPerSample: stored, Layout: layout}
				for _, in := range []io.Reader{bytes.NewReader(file), onlyReader{bytes.NewReader(file)}, iotest.OneByteReader(bytes.NewReader(file))} {
					r := open(t, in)
					if r.Format() != format || r.Length() != frames {
						t.Fatalf("%d bits %q: %+v, length %d", bits, kind, r.Format(), r.Length())
					}
					if got := read(t, r.ReadInt32, ch); !slices.Equal(got, want) {
						t.Fatalf("%d bits %q, %d channels: other integers", bits, kind, ch)
					}
				}
				r := open(t, bytes.NewReader(file))
				floats := read(t, r.ReadFloat32, ch)
				for i, v := range floats {
					if v != float32(float64(want[i])/float64(int64(1)<<(stored-1))) {
						t.Fatalf("%d bits %q: sample %d is %v for %d", bits, kind, i, v, want[i])
					}
				}
				for _, pos := range []int64{300, 0, 17, 301, 1000} {
					if err := r.SeekFrame(pos); err != nil {
						t.Fatal(err)
					}
					from := int(min(pos, frames)) * ch
					var rest []int32
					if from < len(want) {
						rest = read(t, r.ReadInt32, ch)
					} else if _, err := r.ReadInt32(make([]int32, ch)); err != io.EOF {
						t.Fatalf("a read at %d: %v", pos, err)
					}
					if !slices.Equal(rest, want[from:]) {
						t.Fatalf("%d bits %q: other samples at %d", bits, kind, pos)
					}
				}
			}
		}
	}
}

// TestFloatsAndLaws has floating-point and G.711 samples.
func TestFloatsAndLaws(t *testing.T) {
	src := []float32{0, 1, -1, 0.1, 3.5, float32(math.Inf(-1)), 1e-30, -0.25}
	for _, kind := range []string{"fl32", "FL32", "fl64", "FL64"} {
		var data []byte
		for _, v := range src {
			if kind[2] == '3' {
				data = binary.BigEndian.AppendUint32(data, math.Float32bits(v))
			} else {
				data = binary.BigEndian.AppendUint64(data, math.Float64bits(float64(v)))
			}
		}
		bits := 32
		if kind[2] == '6' {
			bits = 64
		}
		r := open(t, bytes.NewReader(form(true, comm(2, 4, bits, 96000, kind), ssnd(0, data))))
		if f := r.Format(); !f.Float || f.BitsPerSample != bits || f.SampleRate != 96000 {
			t.Errorf("%s: %+v", kind, f)
		}
		if _, err := r.ReadInt32(make([]int32, 2)); !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%s: ReadInt32: %v", kind, err)
		}
		if got := read(t, r.ReadFloat32, 2); !slices.Equal(got, src) {
			t.Errorf("%s: %v", kind, got)
		}
	}
	codes := make([]byte, 256)
	for i := range codes {
		codes[i] = byte(i)
	}
	for _, c := range []struct {
		kind  string
		table *[256]int16
		// Values of G.711: the first and the last code.
		first, last int32
	}{
		{"ulaw", &muLaw, -32124, 0}, {"ULAW", &muLaw, -32124, 0},
		{"alaw", &aLaw, -5504, 848}, {"ALAW", &aLaw, -5504, 848},
	} {
		// Apple writes 16 for the sample size, others 8.
		for _, bits := range []int{8, 16} {
			r := open(t, bytes.NewReader(form(true, comm(1, 256, bits, 8000, c.kind), ssnd(0, codes))))
			if f := r.Format(); f.BitsPerSample != 16 || f.Float {
				t.Errorf("%s: %+v", c.kind, f)
			}
			got := read(t, r.ReadInt32, 1)
			if len(got) != 256 || got[0] != c.first || got[255] != c.last {
				t.Fatalf("%s: %d, %d", c.kind, got[0], got[255])
			}
			for i, v := range got {
				if v != int32(c.table[i]) {
					t.Fatalf("%s: code %d", c.kind, i)
				}
			}
			r.SeekFrame(0)
			for i, v := range read(t, r.ReadFloat32, 1) {
				if v != float32(got[i])/32768 {
					t.Fatalf("%s: code %d is %v", c.kind, i, v)
				}
			}
		}
	}
}

// TestHeaders has headers that are unusual, broken or refused.
func TestHeaders(t *testing.T) {
	data := []byte{0, 1, 0, 2, 0, 3, 0, 4}
	c := comm(1, 4, 16, 8000, "")
	s := ssnd(0, data)
	want := []int32{1, 2, 3, 4}
	check := func(name string, file []byte, frames int, seekOnly bool) {
		t.Helper()
		for i, in := range []io.Reader{bytes.NewReader(file), onlyReader{bytes.NewReader(file)}} {
			r, err := NewReader(in, nil)
			if seekOnly && i == 1 {
				if !errors.Is(err, ErrUnsupported) {
					t.Errorf("%s without Seek: %v", name, err)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			var got []int32
			if frames > 0 {
				got = read(t, r.ReadInt32, 1)
			}
			if !slices.Equal(got, want[:frames]) {
				t.Errorf("%s: %v", name, got)
			}
			if n := r.Length(); n != int64(frames) && (i == 0 || n != -1) {
				t.Errorf("%s: length %d", name, n)
			}
		}
	}
	check("plain", form(false, c, s), 4, false)
	check("the description behind", form(false, s, c), 4, true)
	check("behind, and more chunks", form(false, chunk("ANNO", []byte("odd")), s, chunk("MARK", make([]byte, 5)), c, chunk("ID3 ", make([]byte, 100))), 4, true)
	check("behind, with an offset", form(false, ssnd(6, data), c), 4, true)
	check("fewer frames than bytes", form(false, comm(1, 3, 16, 8000, ""), s), 3, false)
	check("more frames than bytes", form(false, comm(1, 100, 16, 8000, ""), s), 4, false)
	check("half a frame at the end", form(false, comm(1, 100, 16, 8000, ""), ssnd(0, append(data[:8:8], 9))), 4, false)
	check("no samples", form(false, comm(1, 0, 16, 8000, ""), ssnd(0, nil)), 0, false)
	check("twice", form(false, c, comm(2, 1, 8, 1, ""), s), 4, false)

	// A program that writes into a pipe leaves the sizes 0, or all ones.
	for _, size := range []uint32{0, math.MaxUint32} {
		file := form(false, comm(1, 0, 16, 8000, ""), s)
		binary.BigEndian.PutUint32(file[4:], size)
		binary.BigEndian.PutUint32(file[bytes.Index(file, []byte("SSND"))+4:], size)
		check("sizes never filled in", file, 4, false)
	}
	// A size of 0 in a finished file is what it says.
	file := form(false, comm(1, 0, 16, 8000, ""), s)
	binary.BigEndian.PutUint32(file[bytes.Index(file, []byte("SSND"))+4:], 0)
	if _, err := NewReader(bytes.NewReader(file), nil); !errors.Is(err, ErrFormat) {
		t.Errorf("an SSND size of 0: %v", err)
	}
	// IgnoreSize takes all there is.
	file = append(form(false, comm(1, 2, 16, 8000, ""), ssnd(0, data[:4])), data[4:]...)
	for _, in := range []io.Reader{bytes.NewReader(file), onlyReader{bytes.NewReader(file)}} {
		r, err := NewReader(in, &Options{IgnoreSize: true})
		if err != nil {
			t.Fatal(err)
		}
		if got := read(t, r.ReadInt32, 1); !slices.Equal(got, want) {
			t.Errorf("IgnoreSize: %v", got)
		}
	}

	for _, c := range []struct {
		name string
		file []byte
		want error
	}{
		{"nothing", nil, ErrFormat},
		{"text", []byte("this is not an AIFF file"), ErrFormat},
		{"another form", chunk("FORM", []byte("8SVXBODY")), ErrFormat},
		{"no chunks", form(false), ErrFormat},
		{"no samples", form(false, c), ErrFormat},
		{"no description", form(false, s), ErrFormat},
		{"short COMM", form(false, chunk("COMM", make([]byte, 17)), s), ErrFormat},
		{"AIFF-C without a type", form(true, c, s), ErrFormat},
		{"short SSND", form(false, c, chunk("SSND", make([]byte, 7))), ErrFormat},
		{"offset behind the chunk", form(false, c, chunk("SSND", []byte{1, 0, 0, 0, 0, 0, 0, 0, 1, 2})), ErrFormat},
		{"no channels", form(false, comm(0, 4, 16, 8000, ""), s), ErrFormat},
		{"no rate", form(false, comm(1, 4, 16, 0, ""), s), ErrFormat},
		{"a huge rate", form(false, comm(1, 4, 16, 1e12, ""), s), ErrFormat},
		{"a negative rate", form(false, comm(1, 4, 16, -8000, ""), s), ErrFormat},
		{"too many channels", form(false, comm(MaxChannels+1, 4, 16, 8000, ""), s), ErrTooLarge},
		{"no bits", form(false, comm(1, 4, 0, 8000, ""), s), ErrUnsupported},
		{"33 bits", form(false, comm(1, 4, 33, 8000, ""), s), ErrUnsupported},
		{"raw of 16 bits", form(true, comm(1, 4, 16, 8000, "raw "), s), ErrUnsupported},
		{"G.722 in stereo", form(true, comm(2, 4, 16, 8000, "G722"), s), ErrUnsupported},
		{"MACE", form(true, comm(1, 4, 8, 8000, "MAC3"), s), ErrUnsupported},
		{"too many chunks", form(false, c, bytes.Repeat(chunk("JUNK", nil), maxChunks)), ErrTooLarge},
	} {
		for _, in := range []io.Reader{bytes.NewReader(c.file), onlyReader{bytes.NewReader(c.file)}} {
			_, err := NewReader(in, nil)
			// Without Seek the samples have to wait for their description.
			if c.name == "no description" && errors.Is(err, ErrUnsupported) {
				continue
			}
			if !errors.Is(err, c.want) {
				t.Errorf("%s: %v, want %v", c.name, err, c.want)
			}
		}
	}
	if !errors.Is(ErrUnsupported, media.ErrUnsupported) || !errors.Is(ErrTooLarge, media.ErrTooLarge) {
		t.Error("errors of package media")
	}
	// An error of the input while the header is read.
	broken := errors.New("broken")
	for n := range 40 {
		in := io.MultiReader(bytes.NewReader(form(false, c, s)[:n]), iotest.ErrReader(broken))
		if _, err := NewReader(in, nil); !errors.Is(err, broken) {
			t.Errorf("an error after %d bytes: %v", n, err)
		}
	}
}

// TestRateAndLayout has sample rates that are not whole numbers, and CHAN
// chunks.
func TestRateAndLayout(t *testing.T) {
	for rate, want := range map[float64]int{8000: 8000, 44100: 44100, 22254.545454545: 22255, 11127.27: 11127, 1: 1, 192000: 192000, math.MaxInt32: math.MaxInt32} {
		r := open(t, bytes.NewReader(form(false, comm(1, 0, 16, rate, ""), ssnd(0, nil))))
		if got := r.Format().SampleRate; got != want {
			t.Errorf("rate %v gives %d", rate, got)
		}
	}
	chanChunk := func(words ...uint32) []byte {
		var b []byte
		for _, w := range words {
			b = binary.BigEndian.AppendUint32(b, w)
		}
		return chunk("CHAN", b)
	}
	descriptions := func(labels ...uint32) []byte {
		words := []uint32{0, 0, uint32(len(labels))}
		for _, l := range labels {
			words = append(words, l, 0, 0, 0, 0)
		}
		return chanChunk(words...)
	}
	for _, c := range []struct {
		name     string
		channels int
		chunk    []byte
		want     audio.Layout
	}{
		{"5.1 by tag", 6, chanChunk(121<<16|6, 0, 0), audio.Surround51},
		{"5.0 by tag", 5, chanChunk(117<<16|5, 0, 0), audio.Surround50},
		{"mono", 1, chanChunk(100<<16|1, 0, 0), audio.Mono},
		{"a bitmap", 3, chanChunk(1<<16, 0xb, 0), audio.Stereo | audio.LowFrequency},
		{"a bitmap for other channels", 2, chanChunk(1<<16, 0xb, 0), audio.Stereo},
		{"descriptions", 3, descriptions(1, 2, 4), audio.Stereo | audio.LowFrequency},
		{"descriptions in another order", 6, descriptions(3, 1, 2, 5, 6, 4), 0},
		{"an unknown label", 6, descriptions(1, 2, 3, 4, 5, 200), 0},
		{"an unknown tag", 6, chanChunk(999<<16|6, 0, 0), 0},
		{"a tag for other channels", 6, chanChunk(101<<16|2, 0, 0), 0},
		{"short", 6, chunk("CHAN", make([]byte, 11)), 0},
		{"huge", 6, chunk("CHAN", make([]byte, 10000)), 0},
	} {
		r := open(t, bytes.NewReader(form(false, c.chunk, comm(c.channels, 0, 16, 8000, ""), ssnd(0, nil))))
		if got := r.Format().Layout; got != c.want {
			t.Errorf("%s: layout %#x, want %#x", c.name, got, c.want)
		}
	}
}

// formula is what testdata/gen.sh encodes.
func formula(ch int, t float64) float64 {
	if ch&1 == 0 {
		return 0.5 * math.Sin(2*math.Pi*440*t)
	}
	return 0.25 * math.Sin(2*math.Pi*1000*t)
}

// TestFiles decodes files that FFmpeg wrote and compares them with what
// they were made of.
func TestFiles(t *testing.T) {
	for _, c := range []struct {
		name     string
		channels int
		bits     int
		float    bool
		limit    float64
	}{
		{"s16.aiff", 2, 16, false, 2.0 / (1 << 15)},
		{"s24.aiff", 2, 24, false, 2.0 / (1 << 23)},
		{"sowt.aifc", 2, 16, false, 2.0 / (1 << 15)},
		{"f32.aifc", 2, 32, true, 1e-7},
		{"ulaw.aifc", 2, 16, false, 0.02},
		{"surround.aiff", 6, 16, false, 2.0 / (1 << 15)},
	} {
		file, err := os.ReadFile("testdata/" + c.name)
		if err != nil {
			t.Fatal(err)
		}
		r := open(t, bytes.NewReader(file))
		layout := audio.DefaultLayout(c.channels)
		want := audio.Format{SampleRate: 8000, Channels: c.channels, Layout: layout, BitsPerSample: c.bits, Float: c.float}
		if r.Format() != want || r.Length() != 2000 {
			t.Errorf("%s: %+v, length %d", c.name, r.Format(), r.Length())
		}
		pcm := read(t, r.ReadFloat32, c.channels)
		if len(pcm) != 2000*c.channels {
			t.Fatalf("%s: %d samples", c.name, len(pcm))
		}
		for i, v := range pcm {
			ch, at := i%c.channels, float64(i/c.channels)/8000
			if d := math.Abs(float64(v) - formula(ch, at)); d > c.limit {
				t.Fatalf("%s: sample %d is %v, want %v", c.name, i, v, formula(ch, at))
			}
		}
	}
}

// TestFFmpeg compares with FFmpeg's decoders on files of every kind that
// it writes. RADLIB_AIFF_REF=1 enables it.
func TestFFmpeg(t *testing.T) {
	if os.Getenv("RADLIB_AIFF_REF") == "" {
		t.Skip("RADLIB_AIFF_REF not set")
	}
	run := func(args ...string) []byte {
		t.Helper()
		var out, errs bytes.Buffer
		c := exec.Command("ffmpeg", append([]string{"-v", "error", "-y"}, args...)...)
		c.Stdout, c.Stderr = &out, &errs
		if err := c.Run(); err != nil {
			t.Fatalf("ffmpeg %v: %v\n%s", args, err, errs.Bytes())
		}
		return out.Bytes()
	}
	path := filepath.Join(t.TempDir(), "x.aiff")
	n := 0
	for _, codec := range []string{"pcm_s8", "pcm_s16be", "pcm_s16le", "pcm_s24be", "pcm_s32be", "pcm_f32be", "pcm_f64be", "pcm_mulaw", "pcm_alaw"} {
		for _, channels := range []string{"1", "2", "6", "8"} {
			for _, rate := range []string{"8000", "22254", "48000", "192000"} {
				in := []string{"-f", "lavfi", "-i", "anoisesrc=a=0.9:d=0.1:r=" + rate + ":seed=" + channels, "-ac", channels, "-c:a", codec}
				run(append(in, "-f", "aiff", path)...)
				file, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				for _, pipe := range []bool{false, true} {
					if pipe {
						file = run(append(in, "-f", "aiff", "pipe:1")...)
					}
					name := codec + " " + channels + " " + rate
					r := open(t, onlyReader{bytes.NewReader(file)})
					var want []byte
					var got []byte
					if r.Format().Float {
						want = run("-i", path, "-f", "f32le", "-c:a", "pcm_f32le", "pipe:1")
						for _, v := range read(t, r.ReadFloat32, r.Format().Channels) {
							got = binary.LittleEndian.AppendUint32(got, math.Float32bits(v))
						}
					} else {
						want = run("-i", path, "-f", "s32le", "-c:a", "pcm_s32le", "pipe:1")
						for _, v := range read(t, r.ReadInt32, r.Format().Channels) {
							got = binary.LittleEndian.AppendUint32(got, uint32(v)<<(32-r.Format().BitsPerSample))
						}
					}
					// Without sizes, the byte that pads an odd number of
					// bytes cannot be told from a sample.
					if pipe && len(want)%8 == 4 && len(got) == len(want)+4 {
						got = got[:len(want)]
					}
					if !bytes.Equal(got, want) || len(got) == 0 {
						t.Errorf("%s, pipe %v: %d bytes, want %d", name, pipe, len(got), len(want))
					}
					n++
				}
			}
		}
	}
	t.Logf("%d files", n)
}

// FuzzReader reads and seeks in any input.
func FuzzReader(f *testing.F) {
	for _, name := range []string{"s16.aiff", "sowt.aifc", "ulaw.aifc", "surround.aiff"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b[:200], int64(5))
	}
	f.Add(form(false, ssnd(2, make([]byte, 20)), comm(2, 5, 12, 8000, "")), int64(2))
	f.Add(form(true, comm(1, 8, 64, 8000, "fl64"), ssnd(0, make([]byte, 64))), int64(7))
	f.Fuzz(func(t *testing.T, b []byte, to int64) {
		for _, in := range []io.Reader{bytes.NewReader(b), onlyReader{bytes.NewReader(b)}} {
			r, err := NewReader(in, nil)
			if err != nil {
				if !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
					t.Fatal(err)
				}
				continue
			}
			ch := r.Format().Channels
			pcm := read(t, r.ReadFloat32, ch)
			if len(pcm) > len(b) {
				t.Fatalf("%d samples from %d bytes", len(pcm), len(b))
			}
			if n := r.Length(); n >= 0 && int(n)*ch < len(pcm) {
				t.Fatalf("length %d, %d samples", n, len(pcm))
			}
			if err := r.SeekFrame(to); err == nil {
				got := read(t, r.ReadFloat32, ch)
				from := int(min(to, int64(len(pcm)/ch))) * ch
				if len(got) != len(pcm)-from {
					t.Fatalf("%d samples from %d, of %d", len(got), to, len(pcm))
				}
			}
		}
	})
}
