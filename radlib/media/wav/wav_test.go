package wav

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
)

// memFile is an io.ReadWriteSeeker in memory.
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

// noSeek hides the Seek method of a reader or writer.
type noSeek struct{ io.ReadWriter }

func stream(b []byte) io.Reader { return noSeek{bytes.NewBuffer(b)} }

// readAll reads with a small odd buffer, so reads end inside the
// decoder's own buffer.
func readAll[T int32 | float32](t testing.TB, read func([]T) (int, error), ch int) []T {
	t.Helper()
	var out []T
	buf := make([]T, 7*ch+ch/2)
	for {
		n, err := read(buf)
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

// chunk returns a RIFF chunk with its padding.
func chunk(id string, body []byte) []byte {
	b := binary.LittleEndian.AppendUint32([]byte(id), uint32(len(body)))
	b = append(b, body...)
	if len(body)&1 != 0 {
		b = append(b, 0)
	}
	return b
}

func fmtBody(tag, ch, rate, align, bits int) []byte {
	le := binary.LittleEndian
	b := le.AppendUint16(nil, uint16(tag))
	b = le.AppendUint16(b, uint16(ch))
	b = le.AppendUint32(b, uint32(rate))
	b = le.AppendUint32(b, uint32(rate*align))
	b = le.AppendUint16(b, uint16(align))
	return le.AppendUint16(b, uint16(bits))
}

func extBody(sub, ch, rate, align, bits, valid int, mask uint32) []byte {
	le := binary.LittleEndian
	b := fmtBody(tagExtensible, ch, rate, align, bits)
	b = le.AppendUint16(b, 22)
	b = le.AppendUint16(b, uint16(valid))
	b = le.AppendUint32(b, mask)
	b = le.AppendUint16(b, uint16(sub))
	return append(b, guidTail...)
}

func riff(chunks ...[]byte) []byte {
	return chunk("RIFF", append([]byte("WAVE"), bytes.Join(chunks, nil)...))
}

// setSizes overwrites the RIFF size and the size of the data chunk.
func setSizes(b []byte, riffSize, dataSize uint32) []byte {
	b = bytes.Clone(b)
	binary.LittleEndian.PutUint32(b[4:], riffSize)
	i := bytes.LastIndex(b, []byte("data"))
	binary.LittleEndian.PutUint32(b[i+4:], dataSize)
	return b
}

func TestRoundTripInt(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for bits := 1; bits <= 32; bits++ {
		for _, ch := range []int{1, 2, 3, 6} {
			f := audio.Format{SampleRate: 44100, Channels: ch, BitsPerSample: bits}
			src := make([]int32, 9001*ch)
			for i := range src {
				src[i] = int32(rng.Uint32()) >> (32 - bits)
			}
			m := &memFile{}
			w, err := NewWriter(m, f, nil)
			if err != nil {
				t.Fatal(err)
			}
			for p := src; len(p) > 0; {
				n := min(len(p), 1000*ch)
				if err := w.WriteInt32(p[:n]); err != nil {
					t.Fatal(err)
				}
				p = p[n:]
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			r, err := NewReader(bytes.NewReader(m.b), nil)
			if err != nil {
				t.Fatal(err)
			}
			stored := (bits + 7) / 8 * 8
			want := audio.Format{SampleRate: 44100, Channels: ch, BitsPerSample: stored, Layout: audio.DefaultLayout(ch)}
			if r.Format() != want || r.Length() != 9001 {
				t.Fatalf("%d bits: %+v, length %d", bits, r.Format(), r.Length())
			}
			got := readAll(t, r.ReadInt32, ch)
			if len(got) != len(src) {
				t.Fatalf("%d bits: %d samples, want %d", bits, len(got), len(src))
			}
			for i, v := range src {
				if got[i] != v<<(stored-bits) {
					t.Fatalf("%d bits: sample %d = %d, want %d", bits, i, got[i], v)
				}
			}
			// The same through float32, which is exact up to 24 bits.
			if bits <= 24 {
				r.SeekFrame(0)
				fl := readAll(t, r.ReadFloat32, ch)
				m2 := &memFile{}
				w, _ := NewWriter(m2, f, nil)
				w.WriteFloat32(fl)
				w.Close()
				if !bytes.Equal(m.b, m2.b) {
					t.Fatalf("%d bits: a round trip through float32 changed the file", bits)
				}
			}
		}
	}
}

func TestRoundTripFloat(t *testing.T) {
	src := []float32{0, 1, -1, 0.1, 3.5, float32(math.Inf(-1)), 1e-30, -0.25}
	for _, bits := range []int{0, 32, 64} {
		m := &memFile{}
		w, err := NewWriter(m, audio.Format{SampleRate: 96000, Channels: 2, BitsPerSample: bits, Float: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.WriteFloat32(src); err != nil {
			t.Fatal(err)
		}
		if err := w.WriteInt32([]int32{1, 2}); !errors.Is(err, ErrUnsupported) {
			t.Errorf("WriteInt32: %v", err)
		}
		w.Close()
		r, err := NewReader(bytes.NewReader(m.b), nil)
		if err != nil {
			t.Fatal(err)
		}
		if f := r.Format(); !f.Float || f.BitsPerSample != max(bits, 32) {
			t.Errorf("format %+v", f)
		}
		if _, err := r.ReadInt32(make([]int32, 2)); !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("ReadInt32: %v", err)
		}
		if got := readAll(t, r.ReadFloat32, 2); !slices.Equal(got, src) {
			t.Errorf("%d bits: %v", bits, got)
		}
	}
}

func TestWriteClips(t *testing.T) {
	for _, bits := range []int{8, 12, 16, 24, 32} {
		m := &memFile{}
		w, _ := NewWriter(m, audio.Format{SampleRate: 8000, Channels: 1, BitsPerSample: bits}, nil)
		w.WriteFloat32([]float32{2, -2, float32(math.NaN()), float32(math.Inf(1)), 1, -1})
		w.WriteInt32([]int32{math.MaxInt32, math.MinInt32})
		w.Close()
		r, err := NewReader(bytes.NewReader(m.b), nil)
		if err != nil {
			t.Fatal(err)
		}
		shift := r.Format().BitsPerSample - bits
		hi, lo := int32(1<<(bits-1)-1)<<shift, int32(-1<<(bits-1))<<shift
		if got, want := readAll(t, r.ReadInt32, 1), []int32{hi, lo, 0, hi, hi, lo, hi, lo}; !slices.Equal(got, want) {
			t.Errorf("%d bits: %v, want %v", bits, got, want)
		}
	}
}

func TestHeaders(t *testing.T) {
	s16 := []byte{1, 0, 2, 0, 3, 0, 4, 0}
	pcm := chunk("fmt ", fmtBody(1, 2, 8000, 4, 16))
	data := chunk("data", s16)
	ok := riff(pcm, data)
	badGUID := extBody(1, 2, 8000, 4, 16, 16, 3)
	badGUID[39]++
	tail := chunk("LIST", []byte("INFOxxxx"))
	rf64 := func(riffSize, dataSize uint64) []byte {
		b := binary.LittleEndian.AppendUint64(nil, riffSize)
		b = binary.LittleEndian.AppendUint64(b, dataSize)
		b = append(b, make([]byte, 12)...)
		out := setSizes(riff(chunk("ds64", b), pcm, data, tail), unknown32, unknown32)
		copy(out, "RF64")
		return out
	}
	bw64 := rf64(0, 8)
	copy(bw64, "BW64")
	type M = audio.Layout
	for _, c := range []struct {
		name   string
		file   []byte
		bits   int
		layout M
		want   []int32 // nil when err is set
		frames int64   // Length of a stream; a file always knows it
		err    error
	}{
		{"plain", ok, 16, 3, []int32{1, 2, 3, 4}, 2, nil},
		{"odd chunk before", riff(chunk("junk", []byte{1, 2, 3}), pcm, data), 16, 3, []int32{1, 2, 3, 4}, 2, nil},
		{"chunk after", riff(pcm, data, tail), 16, 3, []int32{1, 2, 3, 4}, 2, nil},
		{"second fmt", riff(pcm, chunk("fmt ", fmtBody(1, 1, 1, 1, 8)), data), 16, 3, []int32{1, 2, 3, 4}, 2, nil},
		{"14-byte fmt", riff(chunk("fmt ", fmtBody(1, 2, 8000, 4, 0)[:14]), data), 16, 3, []int32{1, 2, 3, 4}, 2, nil},
		{"unknown sizes", setSizes(ok, unknown32, unknown32), 16, 3, []int32{1, 2, 3, 4}, -1, nil},
		{"zero sizes", setSizes(ok, 0, 0), 16, 3, []int32{1, 2, 3, 4}, -1, nil},
		{"header-only sizes", setSizes(ok, 36, 0), 16, 3, []int32{1, 2, 3, 4}, -1, nil},
		{"really empty", setSizes(riff(pcm, chunk("data", nil), tail), 60, 0), 16, 3, []int32{}, 0, nil},
		{"size past the end", setSizes(ok, 1000, 900), 16, 3, []int32{1, 2, 3, 4}, 225, nil},
		{"cut-off frame", ok[:len(ok)-1], 16, 3, []int32{1, 2}, 2, nil},
		{"size not whole frames", setSizes(ok, 44, 7), 16, 3, []int32{1, 2}, 1, nil},
		{"rf64", rf64(0, 8), 16, 3, []int32{1, 2, 3, 4}, 2, nil},
		{"bw64", bw64, 16, 3, []int32{1, 2, 3, 4}, 2, nil},
		{"extensible", riff(chunk("fmt ", extBody(1, 2, 8000, 4, 16, 16, 0x600)), data), 16, audio.SideLeft | audio.SideRight, []int32{1, 2, 3, 4}, 2, nil},
		{"extensible without mask", riff(chunk("fmt ", extBody(1, 2, 8000, 4, 16, 16, 0)), data), 16, 0, []int32{1, 2, 3, 4}, 2, nil},
		{"12 bits in 2 bytes", riff(chunk("fmt ", fmtBody(1, 2, 8000, 4, 12)), data), 16, 3, []int32{1, 2, 3, 4}, 2, nil},
		{"24 bits in 4 bytes", riff(chunk("fmt ", fmtBody(1, 1, 8000, 4, 24)), data), 32, 4, []int32{0x20001, 0x40003}, 2, nil},
		{"wrong frame size", riff(chunk("fmt ", fmtBody(1, 2, 8000, 77, 16)), data), 16, 3, []int32{1, 2, 3, 4}, 2, nil},
		{"4 bits in 1 byte", riff(chunk("fmt ", fmtBody(1, 1, 8000, 1, 4)), chunk("data", []byte{0, 128, 240, 255})), 8, 4, []int32{-128, 0, 112, 127}, 4, nil},

		{"empty input", nil, 0, 0, nil, 0, ErrFormat},
		{"not RIFF", []byte("fLaC, and more than twelve bytes"), 0, 0, nil, 0, ErrFormat},
		{"not WAVE", append([]byte("RIFF\x00\x00\x00\x00AVI "), ok...), 0, 0, nil, 0, ErrFormat},
		{"no samples", riff(pcm), 0, 0, nil, 0, ErrFormat},
		{"no fmt", riff(data), 0, 0, nil, 0, ErrFormat},
		{"short fmt", riff(chunk("fmt ", make([]byte, 13)), data), 0, 0, nil, 0, ErrFormat},
		{"cut in fmt", ok[:30], 0, 0, nil, 0, ErrFormat},
		{"huge chunk", riff(append([]byte("junk\xf0\xff\xff\xff"), ok...)), 0, 0, nil, 0, ErrFormat},
		{"no channels", riff(chunk("fmt ", fmtBody(1, 0, 8000, 4, 16)), data), 0, 0, nil, 0, ErrFormat},
		{"no channels, short", riff(chunk("fmt ", fmtBody(1, 0, 8000, 4, 16)[:14]), data), 0, 0, nil, 0, ErrFormat},
		{"no rate", riff(chunk("fmt ", fmtBody(1, 2, 0, 4, 16)), data), 0, 0, nil, 0, ErrFormat},
		{"no bits", riff(chunk("fmt ", fmtBody(1, 2, 8000, 4, 0)), data), 0, 0, nil, 0, ErrFormat},
		{"rate over int32", riff(chunk("fmt ", fmtBody(1, 2, -1, 4, 16)), data), 0, 0, nil, 0, ErrFormat},
		{"many channels", riff(chunk("fmt ", fmtBody(1, 1025, 8000, 2050, 16)), data), 0, 0, nil, 0, media.ErrTooLarge},
		{"ADPCM blocks too small", riff(chunk("fmt ", fmtBody(2, 2, 8000, 13, 4)), data), 0, 0, nil, 0, ErrFormat},
		{"ADPCM of 3 bits", riff(chunk("fmt ", fmtBody(0x11, 2, 8000, 256, 3)), data), 0, 0, nil, 0, media.ErrUnsupported},
		{"ADPCM, many channels", riff(chunk("fmt ", fmtBody(0x11, 33, 8000, 1024, 4)), data), 0, 0, nil, 0, media.ErrUnsupported},
		{"Antex's G.723", riff(chunk("fmt ", fmtBody(0x14, 1, 8000, 1, 4)), data), 0, 0, nil, 0, media.ErrUnsupported},
		{"64-bit PCM", riff(chunk("fmt ", fmtBody(1, 1, 8000, 8, 64)), data), 0, 0, nil, 0, errors.ErrUnsupported},
		{"16-bit float", riff(chunk("fmt ", fmtBody(3, 1, 8000, 2, 16)), data), 0, 0, nil, 0, ErrUnsupported},
		{"other GUID", riff(chunk("fmt ", badGUID), data), 0, 0, nil, 0, ErrUnsupported},
		{"short extensible", riff(chunk("fmt ", badGUID[:38]), data), 0, 0, nil, 0, ErrFormat},
		{"RIFX", append([]byte("RIFX"), ok[4:]...), 0, 0, nil, 0, ErrUnsupported},
		{"too many chunks", riff(bytes.Repeat(chunk("junk", nil), maxChunks)), 0, 0, nil, 0, ErrTooLarge},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, seek := range []bool{true, false} {
				in := stream(c.file)
				if seek {
					in = bytes.NewReader(c.file)
				}
				r, err := NewReader(in, nil)
				if c.err != nil {
					if !errors.Is(err, c.err) || !strings.HasPrefix(err.Error(), "wav: ") {
						t.Fatalf("seek %v: %v, want %v", seek, err, c.err)
					}
					continue
				}
				if err != nil {
					t.Fatalf("seek %v: %v", seek, err)
				}
				if f := r.Format(); f.BitsPerSample != c.bits || f.Layout != c.layout || f.SampleRate != 8000 {
					t.Errorf("format %+v", f)
				}
				got := readAll(t, r.ReadInt32, r.Format().Channels)
				if !slices.Equal(got, c.want) {
					t.Errorf("seek %v: %v, want %v", seek, got, c.want)
				}
				frames := c.frames
				if seek {
					frames = int64(len(c.want) / r.Format().Channels)
				}
				if r.Length() != frames {
					t.Errorf("seek %v: length %d, want %d", seek, r.Length(), frames)
				}
			}
		})
	}
}

func TestIgnoreSize(t *testing.T) {
	b := setSizes(riff(chunk("fmt ", fmtBody(1, 1, 8000, 2, 16)), chunk("data", []byte{1, 0, 2, 0, 3, 0})), 40, 2)
	for _, in := range []io.Reader{bytes.NewReader(b), stream(b)} {
		r, err := NewReader(in, &Options{IgnoreSize: true})
		if err != nil {
			t.Fatal(err)
		}
		if got := readAll(t, r.ReadInt32, 1); !slices.Equal(got, []int32{1, 2, 3}) {
			t.Error(got)
		}
	}
}

// TestSeek reads from every kind of position, in a file that does not
// begin at offset 0.
func TestSeek(t *testing.T) {
	const frames = 30000
	src := make([]int32, 2*frames)
	for i := range src {
		src[i] = int32(i)
	}
	m := &memFile{b: []byte("prefix"), pos: 6}
	w, _ := NewWriter(m, audio.Format{SampleRate: 8000, Channels: 2, BitsPerSample: 24}, nil)
	w.WriteInt32(src)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if m.pos != len(m.b) || string(m.b[:10]) != "prefixRIFF" {
		t.Fatalf("Close left the output at %d of %d", m.pos, len(m.b))
	}
	in := bytes.NewReader(m.b)
	in.Seek(6, io.SeekStart)
	r, err := NewReader(in, nil)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]int32, 6)
	for _, f := range []int64{0, 1, 29999, 5, 5461, 5462, 20000} {
		if err := r.SeekFrame(f); err != nil {
			t.Fatal(err)
		}
		if n, err := r.ReadInt32(buf); err != nil || buf[0] != int32(2*f) || n < 2 {
			t.Errorf("frame %d: %d, %v, %v", f, n, buf, err)
		}
	}
	for _, f := range []int64{frames, frames + 1, math.MaxInt64} {
		if err := r.SeekFrame(f); err != nil {
			t.Fatal(err)
		}
		if n, err := r.ReadInt32(buf); n != 0 || err != io.EOF {
			t.Errorf("frame %d: %d, %v", f, n, err)
		}
	}
	if err := r.SeekFrame(-1); err == nil {
		t.Error("SeekFrame(-1) worked")
	}
	if err := r.SeekFrame(7); err != nil {
		t.Fatal(err)
	}
	if n, err := r.ReadInt32(buf[:1]); n != 0 || err != io.ErrShortBuffer {
		t.Errorf("short buffer: %d, %v", n, err)
	}
	if n, err := r.ReadInt32(buf[:3]); n != 2 || err != nil || buf[0] != 14 {
		t.Errorf("after a short buffer: %d, %v, %v", n, err, buf)
	}

	r, err = NewReader(stream(m.b[6:]), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SeekFrame(0); !errors.Is(err, audio.ErrNotSeekable) {
		t.Errorf("SeekFrame of a stream: %v", err)
	}
	if got := readAll(t, r.ReadInt32, 2); !slices.Equal(got, src) {
		t.Error("the stream changed after a failed seek")
	}
}

func TestSlowAndFailingInput(t *testing.T) {
	m := &memFile{}
	w, _ := NewWriter(m, audio.Format{SampleRate: 8000, Channels: 2}, nil)
	w.WriteFloat32(make([]float32, 200))
	w.Close()
	r, err := NewReader(iotest.OneByteReader(bytes.NewReader(m.b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, r.ReadFloat32, 2); len(got) != 200 {
		t.Errorf("one byte at a time: %d samples", len(got))
	}
	boom := errors.New("boom")
	r, err = NewReader(io.MultiReader(bytes.NewReader(m.b[:50]), iotest.ErrReader(boom)), nil)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]float32, 100)
	if n, err := r.ReadFloat32(buf); n != 2 || err != nil {
		t.Fatalf("%d, %v", n, err)
	}
	for range 2 {
		if n, err := r.ReadFloat32(buf); n != 0 || !errors.Is(err, boom) {
			t.Errorf("%d, %v", n, err)
		}
	}
}

// failWriter fails after n bytes.
type failWriter struct{ n int }

func (f *failWriter) Write(p []byte) (int, error) {
	if f.n -= len(p); f.n < 0 {
		return 0, io.ErrClosedPipe
	}
	return len(p), nil
}

func TestWriterErrors(t *testing.T) {
	good := audio.Format{SampleRate: 8000, Channels: 2, BitsPerSample: 8}
	for _, f := range []audio.Format{
		{},
		{SampleRate: 8000},
		{SampleRate: 8000, Channels: MaxChannels + 1},
		{Channels: 1},
		{SampleRate: 8000, Channels: 1, BitsPerSample: 33},
		{SampleRate: 8000, Channels: 1, BitsPerSample: -1},
		{SampleRate: 8000, Channels: 1, BitsPerSample: 16, Float: true},
		{SampleRate: 8000, Channels: 1, Layout: audio.Stereo},
	} {
		if _, err := NewWriter(io.Discard, f, nil); err == nil {
			t.Errorf("no error for %+v", f)
		}
	}
	if _, err := NewWriter(io.Discard, good, &WriterOptions{Frames: -1}); err == nil {
		t.Error("no error for negative Frames")
	}
	if _, err := NewWriter(&failWriter{10}, good, nil); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("header: %v", err)
	}
	w, err := NewWriter(&failWriter{60}, good, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WriteInt32(make([]int32, 3)); err == nil {
		t.Error("half a frame was accepted")
	}
	for range 2 {
		if err := w.WriteInt32(make([]int32, 100)); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("write: %v", err)
		}
	}
	if err := w.Close(); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("close: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Errorf("second close: %v", err)
	}
	w, _ = NewWriter(&memFile{}, good, nil)
	w.Close()
	if err := w.WriteInt32(make([]int32, 2)); err == nil {
		t.Error("write after Close worked")
	}
}

// TestStreamOutput writes to outputs that cannot seek.
func TestStreamOutput(t *testing.T) {
	f := audio.Format{SampleRate: 8000, Channels: 1, BitsPerSample: 8}
	src := []int32{1, 2, 3}
	for _, frames := range []int64{0, 3, 4} {
		var b bytes.Buffer
		w, err := NewWriter(&b, f, &WriterOptions{Frames: frames})
		if err != nil {
			t.Fatal(err)
		}
		w.WriteInt32(src)
		if err := w.Close(); (err != nil) != (frames == 4) {
			t.Errorf("Frames %d: Close gave %v", frames, err)
		}
		r, err := NewReader(noSeek{&b}, nil)
		if err != nil {
			t.Fatal(err)
		}
		want := frames
		if frames == 0 {
			want = -1
		}
		if r.Length() != want {
			t.Errorf("Frames %d: length %d", frames, r.Length())
		}
		if frames != 4 {
			if got := readAll(t, r.ReadInt32, 1); !slices.Equal(got, src) {
				t.Error(got)
			}
		}
	}
}

// hugeFile keeps only the start of what is written to it.
type hugeFile struct {
	head     [200]byte
	pos, end int64
}

func (h *hugeFile) Write(p []byte) (int, error) {
	if h.pos < int64(len(h.head)) {
		copy(h.head[h.pos:], p)
	}
	h.pos += int64(len(p))
	h.end = max(h.end, h.pos)
	return len(p), nil
}

func (h *hugeFile) Seek(off int64, whence int) (int64, error) {
	if whence == io.SeekCurrent {
		off += h.pos
	}
	h.pos = off
	return off, nil
}

func TestOver4GiB(t *testing.T) {
	// 1024 channels of 64 bits: 8 KiB per frame.
	f := audio.Format{SampleRate: 48000, Channels: 1024, BitsPerSample: 64, Float: true}
	const frames = 1<<19 + 5
	open := func(opt *WriterOptions) (*hugeFile, *Writer) {
		h := &hugeFile{}
		w, err := NewWriter(h, f, opt)
		if err != nil {
			t.Fatal(err)
		}
		w.data = (frames - 1) * 8192 // as if written
		h.pos += w.data
		return h, w
	}
	one := make([]float32, 1024)
	if _, w := open(nil); !errors.Is(w.WriteFloat32(one), ErrTooLarge) {
		t.Error("a RIFF file passed 4 GiB")
	}
	for _, opt := range []*WriterOptions{{Large: true}, {Frames: frames}} {
		h, w := open(opt)
		if err := w.WriteFloat32(one); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if string(h.head[:4]) != "RF64" || h.pos != h.end {
			t.Errorf("header %q, position %d of %d", h.head[:16], h.pos, h.end)
		}
		if riff := binary.LittleEndian.Uint64(h.head[20:]); int64(riff) != h.end-8 {
			t.Errorf("ds64 RIFF size %d, file %d", riff, h.end)
		}
		r, err := NewReader(stream(h.head[:]), nil)
		if err != nil {
			t.Fatal(err)
		}
		if r.Length() != frames {
			t.Errorf("length %d", r.Length())
		}
	}
	// A small file with Large stays a RIFF file.
	m := &memFile{}
	w, _ := NewWriter(m, audio.Format{SampleRate: 8000, Channels: 1}, &WriterOptions{Large: true})
	w.WriteInt32([]int32{5})
	w.Close()
	r, err := NewReader(stream(m.b), nil)
	if err != nil || string(m.b[:4]) != "RIFF" || r.Length() != 1 {
		t.Errorf("small Large file: %v, %q", err, m.b)
	}
}

// TestG711 checks the tables against the values and rules of ITU-T
// G.711: the ends, silence, symmetry and order.
func TestG711(t *testing.T) {
	for _, c := range []struct {
		name string
		tab  *[256]int16
		code byte
		want int16
	}{
		{"A", &aLaw, 0xD5, 8}, {"A", &aLaw, 0x55, -8}, {"A", &aLaw, 0xAA, 32256}, {"A", &aLaw, 0x2A, -32256},
		{"mu", &muLaw, 0xFF, 0}, {"mu", &muLaw, 0x7F, 0}, {"mu", &muLaw, 0x80, 32124}, {"mu", &muLaw, 0x00, -32124},
		{"mu", &muLaw, 0xFE, 8}, {"A", &aLaw, 0xD4, 24},
	} {
		if got := c.tab[c.code]; got != c.want {
			t.Errorf("%s-law %#x = %d, want %d", c.name, c.code, got, c.want)
		}
	}
	for c := range 127 {
		if muLaw[c] != -muLaw[c|0x80] || muLaw[c] >= muLaw[c+1] {
			t.Errorf("mu-law %#x: %d, %d, %d", c, muLaw[c], muLaw[c|0x80], muLaw[c+1])
		}
		if aLaw[c^0x55] != -aLaw[c^0x55|0x80] || aLaw[c^0x55] <= aLaw[(c+1)^0x55] {
			t.Errorf("A-law %#x", c^0x55)
		}
	}
	b := riff(chunk("fmt ", append(fmtBody(tagMuLaw, 1, 8000, 1, 8), 0, 0)), chunk("data", []byte{0x80, 0xff, 0}))
	r, err := NewReader(bytes.NewReader(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, r.ReadFloat32, 1); !slices.Equal(got, []float32{32124. / 32768, 0, -32124. / 32768}) || r.Format().BitsPerSample != 16 {
		t.Error(got, r.Format())
	}
}

func TestNoAllocs(t *testing.T) {
	m := &memFile{}
	w, _ := NewWriter(m, audio.Format{SampleRate: 8000, Channels: 2}, nil)
	buf := make([]float32, 512)
	if n := testing.AllocsPerRun(100, func() { w.WriteFloat32(buf) }); n > 1 { // memFile grows
		t.Errorf("WriteFloat32: %v allocations", n)
	}
	w.Close()
	r, _ := NewReader(bytes.NewReader(m.b), nil)
	if n := testing.AllocsPerRun(50, func() { r.ReadFloat32(buf) }); n > 0 {
		t.Errorf("ReadFloat32: %v allocations", n)
	}
}

func FuzzReader(f *testing.F) {
	le := binary.LittleEndian
	for _, bits := range []int{8, 16, 20, 24, 32} {
		var b bytes.Buffer
		w, _ := NewWriter(&b, audio.Format{SampleRate: 8000, Channels: 2, BitsPerSample: bits}, &WriterOptions{Large: bits == 8})
		w.WriteInt32([]int32{1, -1, 2, -2})
		w.Close()
		f.Add(b.Bytes())
	}
	f.Add(riff(chunk("fmt ", fmtBody(tagFloat, 1, 8000, 8, 64)), chunk("data", make([]byte, 20))))
	f.Add(riff(chunk("fmt ", fmtBody(tagALaw, 1, 8000, 1, 8)), chunk("data", le.AppendUint32(nil, 77))))
	f.Fuzz(func(t *testing.T, b []byte) {
		fl, err := NewReader(bytes.NewReader(b), nil)
		st, err2 := NewReader(stream(b), nil)
		if (err == nil) != (err2 == nil) {
			t.Fatalf("file: %v, stream: %v", err, err2)
		}
		if err != nil {
			return
		}
		ch := fl.Format().Channels
		// A byte of G.726 holds up to four samples, one of ADPCM two.
		if fl.Format() != st.Format() || ch < 1 || ch > MaxChannels || fl.Length() < 0 || fl.Length()*int64(ch) > 4*int64(len(b)) {
			t.Fatalf("%+v, %+v, length %d", fl.Format(), st.Format(), fl.Length())
		}
		x, y := readAll(t, fl.ReadFloat32, ch), readAll(t, st.ReadFloat32, ch)
		if int64(len(x)) != fl.Length()*int64(ch) || len(x) != len(y) {
			t.Fatalf("file %d samples, stream %d, length %d", len(x), len(y), fl.Length())
		}
		// Seeking to the middle gives the second half.
		mid := fl.Length() / 2
		if err := fl.SeekFrame(mid); err != nil {
			t.Fatal(err)
		}
		if z := readAll(t, fl.ReadFloat32, ch); len(z) != len(x)-int(mid)*ch {
			t.Fatalf("%d samples after a seek to %d", len(z), mid)
		}
	})
}

func benchFile(b *testing.B, bits int, float bool) []byte {
	m := &memFile{}
	w, err := NewWriter(m, audio.Format{SampleRate: 48000, Channels: 2, BitsPerSample: bits, Float: float}, nil)
	if err != nil {
		b.Fatal(err)
	}
	src := make([]float32, 2*48000)
	for i := range src {
		src[i] = float32(math.Sin(float64(i) / 50))
	}
	w.WriteFloat32(src)
	w.Close()
	return m.b
}

// BenchmarkReadFloat32 reads one second of 48 kHz stereo; 1e9/(ns/op) is
// how many times faster than playback that is.
func BenchmarkReadFloat32(b *testing.B) {
	for _, c := range []struct {
		name  string
		bits  int
		float bool
	}{{"s16", 16, false}, {"s24", 24, false}, {"f32", 32, true}} {
		b.Run(c.name, func(b *testing.B) {
			file := benchFile(b, c.bits, c.float)
			r, err := NewReader(bytes.NewReader(file), nil)
			if err != nil {
				b.Fatal(err)
			}
			buf := make([]float32, 4096)
			b.SetBytes(int64(len(file)))
			b.ReportAllocs()
			for b.Loop() {
				r.SeekFrame(0)
				for {
					if _, err := r.ReadFloat32(buf); err != nil {
						break
					}
				}
			}
		})
	}
}

func BenchmarkWriteFloat32(b *testing.B) {
	src := make([]float32, 2*48000)
	for i := range src {
		src[i] = float32(math.Sin(float64(i) / 50))
	}
	w, err := NewWriter(io.Discard, audio.Format{SampleRate: 48000, Channels: 2}, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(2 * len(src)))
	b.ReportAllocs()
	for b.Loop() {
		w.WriteFloat32(src)
	}
}
