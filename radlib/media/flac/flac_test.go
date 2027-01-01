package flac

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
)

// noSeek hides the Seek method of a reader.
type noSeek struct{ io.Reader }

func open(t testing.TB, r io.Reader, opt *Options) *Reader {
	t.Helper()
	d, err := NewReader(r, opt)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// readAll reads to the end and returns the samples and how many times
// damage was reported.
func readAll[T int32 | float32](t testing.TB, read func([]T) (int, error), ch int) (out []T, damaged int) {
	t.Helper()
	buf := make([]T, 1000*ch+ch/2)
	for {
		n, err := read(buf)
		if n%ch != 0 || (err != nil) != (n == 0) {
			t.Fatalf("read gave %d samples and %v", n, err)
		}
		out = append(out, buf[:n]...)
		switch {
		case err == io.EOF:
			if n, err := read(buf); n != 0 || err != io.EOF {
				t.Fatalf("after the end: %d, %v", n, err)
			}
			return out, damaged
		case errors.Is(err, audio.ErrDamaged):
			damaged++
		case err != nil:
			t.Fatal(err)
		}
	}
}

func check(t testing.TB, r *Reader, want []int32) {
	t.Helper()
	got, damaged := readAll(t, r.ReadInt32, r.Format().Channels)
	if damaged > 0 {
		t.Fatalf("%d errors", damaged)
	}
	if len(got) != len(want) {
		t.Fatalf("%d samples, want %d", len(got), len(want))
	}
	for i, v := range want {
		if got[i] != v {
			t.Fatalf("sample %d = %d, want %d", i, got[i], v)
		}
	}
}

// TestDecode decodes streams with random features at every sample size.
func TestDecode(t *testing.T) {
	for bps := 4; bps <= 32; bps++ {
		for i, ch := range []int{1, 2, 2, 1 + bps%8} {
			s := newSynth(uint64(bps*10+i), bps, ch, 9000)
			s.variable = i == 1
			s.block = []int{192, 4096, 16, 1000}[(bps+i)%4]
			s.rate = []int{44100, 48000, 11025, 192000, 655350, 1048575}[(bps+i)%6]
			b := s.encode()
			want := s.interleaved()
			f := audio.Format{SampleRate: s.rate, Channels: ch, BitsPerSample: bps, Layout: audio.DefaultLayout(ch)}
			for name, in := range map[string]io.Reader{
				"file":   bytes.NewReader(b),
				"stream": iotest.OneByteReader(bytes.NewReader(b)),
			} {
				r := open(t, in, &Options{VerifyMD5: true})
				if r.Format() != f || r.Length() != 9000 {
					t.Fatalf("%+v, length %d; want %+v", r.Format(), r.Length(), f)
				}
				t.Run(fmt.Sprint(bps, ch, name), func(t *testing.T) { check(t, r, want) })
			}
		}
	}
}

func TestLargestBlock(t *testing.T) {
	s := newSynth(5, 24, 8, 65535+100)
	s.block = 65535
	check(t, open(t, bytes.NewReader(s.encode()), &Options{VerifyMD5: true}), s.interleaved())
}

// TestRFCExample decodes the first example file of RFC 9639, appendix D.
func TestRFCExample(t *testing.T) {
	b := []byte("fLaC\x80\x00\x00\x22\x10\x00\x10\x00\x00\x00\x0f\x00\x00\x0f\x0a\xc4\x42\xf0\x00\x00\x00\x01" +
		"\x3e\x84\xb4\x18\x07\xdc\x69\x03\x07\x58\x6a\x3d\xad\x1a\x2e\x0f\xff\xf8\x69\x18\x00\x00\xbf\x03\x58\xfd\x03\x12\x8b\xaa\x9a")
	check(t, open(t, bytes.NewReader(b), &Options{VerifyMD5: true}), []int32{25588, 10416}) // the MD5 vouches for them
}

func TestReadFloat32(t *testing.T) {
	for _, ch := range []int{1, 2, 3} {
		for _, bps := range []int{8, 24, 32} {
			s := newSynth(uint64(bps), bps, ch, 5000)
			got, _ := readAll(t, open(t, bytes.NewReader(s.encode()), nil).ReadFloat32, ch)
			want := s.interleaved()
			if len(got) != len(want) {
				t.Fatalf("%d samples, want %d", len(got), len(want))
			}
			for i, v := range want {
				if w := float32(float64(v) / math.Ldexp(1, bps-1)); got[i] != w {
					t.Fatalf("%d bits, sample %d = %v, want %v", bps, i, got[i], w)
				}
			}
		}
	}
	r := open(t, bytes.NewReader(newSynth(1, 16, 2, 10).encode()), nil)
	if n, err := r.ReadFloat32(make([]float32, 1)); n != 0 || err != io.ErrShortBuffer {
		t.Errorf("short buffer: %d, %v", n, err)
	}
	if n, err := r.ReadFloat32(make([]float32, 100)); n != 20 || err != nil {
		t.Errorf("after a short buffer: %d, %v", n, err)
	}
}

// TestLatency checks that a frame can be read as soon as its last byte
// is there.
func TestLatency(t *testing.T) {
	s := newSynth(3, 16, 2, 3000)
	b := s.encode()
	in := &counter{b: b}
	r := open(t, in, nil)
	if in.n != s.audio {
		t.Errorf("NewReader read %d bytes of a header of %d", in.n, s.audio)
	}
	buf := make([]int32, 2*s.block)
	for i, end := range s.starts[1:] {
		in.stop = end
		if _, err := r.ReadInt32(buf); err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
	}
}

// counter is a stream that has no more than stop bytes so far.
type counter struct {
	b       []byte
	n, stop int
}

func (c *counter) Read(p []byte) (int, error) {
	if c.stop > 0 {
		if c.n == c.stop {
			return 0, errors.New("read too far")
		}
		p = p[:min(len(p), c.stop-c.n)]
	}
	n := copy(p, c.b[c.n:])
	c.n += n
	return n, nil
}

func TestSeek(t *testing.T) {
	const total = 60000
	for i := range 12 {
		s := newSynth(uint64(i), 16, 1+i%2, total)
		s.variable = i%3 == 1
		s.block = []int{4096, 576, 50, 16}[i%4]
		s.noTotal = i%5 == 0
		if i%3 == 2 {
			s.prefix = append([]byte("ID3\x04\x00\x10\x00\x00\x01\x00"), make([]byte, 138)...)
		}
		b := append([]byte("before"), s.encode()...)
		in := bytes.NewReader(b)
		in.Seek(6, io.SeekStart)
		r := open(t, in, nil)
		want := s.interleaved()
		ch := len(s.pcm)
		buf := make([]int32, 10*ch)
		for j := range 200 {
			pos := s.rng.Int64N(total)
			switch j {
			case 0:
				pos = 0
			case 1:
				pos = total - 1
			case 2:
				pos = total - 40
			}
			if err := r.SeekFrame(pos); err != nil {
				t.Fatal(err)
			}
			for off := int(pos) * ch; off < min(len(want), int(pos+100)*ch); {
				n, err := r.ReadInt32(buf)
				if err != nil || !slices.Equal(buf[:n], want[off:off+n]) {
					t.Fatalf("stream %d, position %d: %v", i, pos, err)
				}
				off += n
			}
		}
		for _, pos := range []int64{total, total + 1, math.MaxInt64} {
			if err := r.SeekFrame(pos); err != nil {
				t.Fatal(err)
			}
			if n, err := r.ReadInt32(buf); n != 0 || err != io.EOF {
				t.Errorf("position %d: %d, %v", pos, n, err)
			}
		}
		if err := r.SeekFrame(-1); err == nil {
			t.Error("SeekFrame(-1) worked")
		}
		if err := r.SeekFrame(0); err != nil {
			t.Fatal(err)
		}
		check(t, r, want)
	}
}

// TestSeekTable uses right, wrong and broken tables, and counts reads to
// see that a right one is used.
func TestSeekTable(t *testing.T) {
	make1 := func(table []seekPoint) (*synth, []byte) {
		s := newSynth(77, 16, 1, 200000)
		s.block = 576
		s.table = table
		return s, s.encode()
	}
	s, _ := make1([]seekPoint{})
	var right, wrong []seekPoint
	for i := 0; i < len(s.starts)-1; i += 10 {
		p := seekPoint{int64(i * 576), int64(s.starts[i] - s.audio)}
		right = append(right, p)
		wrong = append(wrong, seekPoint{p.sample, p.offset / 3})
	}
	right = append(right, seekPoint{-1, 0}) // a placeholder
	reads := map[string]int{}
	for _, c := range []struct {
		name  string
		table []seekPoint
	}{
		{"none", nil},
		{"right", right},
		{"wrong", wrong},
		{"late", []seekPoint{{0, 0}, {576, 1 << 40}, {100000, 50}}},
		{"one byte off", []seekPoint{{0, 1}, {57600, int64(s.starts[100]-s.audio) + 1}, {115200, int64(s.starts[200] - s.audio - 1)}}},
	} {
		s, b := make1(c.table)
		in := &countSeeks{ReadSeeker: bytes.NewReader(b)}
		r := open(t, in, nil)
		in.n = 0
		buf := make([]int32, 1)
		for pos := int64(0); pos < 200000; pos += 9973 {
			if err := r.SeekFrame(pos); err != nil {
				t.Fatal(c.name, err)
			}
			if _, err := r.ReadInt32(buf); err != nil || buf[0] != s.pcm[0][pos] {
				t.Fatalf("%s, position %d: %d, %v", c.name, pos, buf[0], err)
			}
		}
		reads[c.name] = in.n
	}
	if reads["right"] >= reads["none"] {
		t.Errorf("the table saves nothing: %v", reads)
	}
}

type countSeeks struct {
	io.ReadSeeker
	n int
}

func (c *countSeeks) Seek(off int64, whence int) (int64, error) {
	c.n++
	return c.ReadSeeker.Seek(off, whence)
}

func TestNotSeekable(t *testing.T) {
	s := newSynth(9, 16, 2, 5000)
	r := open(t, noSeek{bytes.NewReader(s.encode())}, nil)
	for range 2 {
		if err := r.SeekFrame(0); !errors.Is(err, audio.ErrNotSeekable) {
			t.Errorf("%v", err)
		}
	}
	check(t, r, s.interleaved())
}

// oldNumbers turns a stream with blocks of different sizes into the form
// used before 2007: sample numbers, but no bit that says so.
func oldNumbers(s *synth, b []byte) {
	for i, at := range s.starts[:len(s.starts)-1] {
		f := b[at:s.starts[i+1]]
		f[1] &^= 1
		fixCRC8(f)
		fixCRC16(f)
	}
}

// fixCRC8 makes the CRC-8 of the frame header at the start of f right,
// when there is a header but for that.
func fixCRC8(f []byte) bool {
	size := 6 + max(bits.LeadingZeros8(^f[4])-1, 0)
	size += map[byte]int{6: 1, 7: 2}[f[2]>>4]
	size += map[byte]int{12: 1, 13: 2, 14: 2}[f[2]&15]
	if size > len(f) {
		return false
	}
	f[size-1] = crc8(f[:size-1])
	_, ok := parseHeader(f)
	return ok == 1
}

func fixCRC16(f []byte) {
	binary.BigEndian.PutUint16(f[len(f)-2:], crc16(f[:len(f)-2]))
}

func TestOldBlockNumbers(t *testing.T) {
	s := newSynth(21, 16, 1, 30000)
	s.variable, s.block = true, 600
	b := s.encode()
	oldNumbers(s, b)
	check(t, open(t, bytes.NewReader(b), nil), s.pcm[0])
	r := open(t, bytes.NewReader(b), nil)
	buf := make([]int32, 1)
	for _, pos := range []int64{25000, 3, 0, 12345} {
		if err := r.SeekFrame(pos); err != nil {
			t.Fatal(err)
		}
		if _, err := r.ReadInt32(buf); err != nil || buf[0] != s.pcm[0][pos] {
			t.Errorf("position %d: %d, %v, want %d", pos, buf[0], err, s.pcm[0][pos])
		}
	}

	// The same, joined late.
	late := append(bytes.Clone(b[:s.audio]), b[s.starts[2]:]...)
	h, _ := parseHeader(b[s.starts[2]:])
	r = open(t, bytes.NewReader(late), nil)
	for _, pos := range []int64{1, 10000} {
		if err := r.SeekFrame(pos); err != nil {
			t.Fatal(err)
		}
		if _, err := r.ReadInt32(buf); err != nil || buf[0] != s.pcm[0][pos+int64(h.number)] {
			t.Errorf("joined late, position %d: %d, %v", pos, buf[0], err)
		}
	}

	// A smallest block size that counts the short last block.
	s = newSynth(22, 16, 1, 30000)
	s.block = 576
	b = s.encode()
	b[8], b[9] = 0, 48
	check(t, open(t, bytes.NewReader(b), nil), s.pcm[0])
	r = open(t, bytes.NewReader(b), nil)
	if err := r.SeekFrame(20000); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadInt32(buf); err != nil || buf[0] != s.pcm[0][20000] {
		t.Errorf("%d, %v", buf[0], err)
	}

	// Numbers that make no sense.
	s = newSynth(23, 16, 1, 3000)
	s.variable, s.block = true, 100
	s.pcm[0] = s.pcm[0][:3000]
	b = s.encode()
	oldNumbers(s, b)
	f := b[s.starts[1]:s.starts[2]]
	f[4]++
	fixCRC8(f)
	fixCRC16(f)
	check(t, open(t, bytes.NewReader(b), nil), s.pcm[0])
	r = open(t, bytes.NewReader(b), nil)
	if err := r.SeekFrame(500); !errors.Is(err, ErrUnsupported) {
		t.Errorf("SeekFrame: %v", err)
	}
	if _, err := r.ReadInt32(buf); !errors.Is(err, ErrUnsupported) {
		t.Errorf("read after a failed seek: %v", err)
	}
	if err := r.SeekFrame(0); err != nil {
		t.Fatal(err)
	}
	check(t, r, s.pcm[0])
}

// TestWrongBlockSizes has block sizes in STREAMINFO that are not those of
// the frames.
func TestWrongBlockSizes(t *testing.T) {
	for _, sizes := range [][2]int{{16, 192}, {4096, 4096}, {16, 16}, {0, 0}, {16, 4096}} {
		s := newSynth(24, 16, 1, 5000)
		s.minmax = sizes
		b := s.encode()
		check(t, open(t, bytes.NewReader(b), nil), s.pcm[0])
		m := muxOgg(t, s)
		for name, b := range map[string][]byte{"native": b, "Ogg": m} {
			for _, pos := range []int64{0, 1000, 4999} {
				r := open(t, bytes.NewReader(b), nil)
				if err := r.SeekFrame(pos); err != nil {
					t.Fatalf("%v, %s, position %d: %v", sizes, name, pos, err)
				}
				if got, errs := readAll(t, r.ReadInt32, 1); errs != 0 || !slices.Equal(got, s.pcm[0][pos:]) {
					t.Errorf("%v, %s, position %d: %d samples, %d errors", sizes, name, pos, len(got), errs)
				}
			}
		}
		r := open(t, noSeek{bytes.NewReader(m)}, nil)
		if err := r.SeekFrame(0); !errors.Is(err, audio.ErrNotSeekable) {
			t.Errorf("%v: SeekFrame of a stream: %v", sizes, err)
		}
	}
}

// TestJoinedFiles seeks in files put one after the other. Only the first
// one counts, as when reading from the start.
func TestJoinedFiles(t *testing.T) {
	for _, n := range []int{20000, 3000, 60000} {
		a, b := newSynth(25, 16, 1, 20000), newSynth(26, 16, 1, n)
		file := append(a.encode(), b.encode()...)
		r := open(t, bytes.NewReader(file), nil)
		check(t, r, a.pcm[0])
		buf := make([]int32, 1)
		for pos := int64(0); pos < 20000; pos += 487 {
			if err := r.SeekFrame(pos); err != nil {
				t.Fatal(err)
			}
			if _, err := r.ReadInt32(buf); err != nil || buf[0] != a.pcm[0][pos] {
				t.Errorf("%d samples behind, position %d: %d, %v, want %d", n, pos, buf[0], err, a.pcm[0][pos])
			}
		}
		for _, pos := range []int64{20000, 30000} {
			if err := r.SeekFrame(pos); err != nil {
				t.Fatal(err)
			}
			if _, err := r.ReadInt32(buf); err != io.EOF {
				t.Errorf("%d samples behind, position %d: %v", n, pos, err)
			}
		}
	}
}

// TestJoinedWithoutTotal is about the end of the first of two files when
// its header does not state it.
func TestJoinedWithoutTotal(t *testing.T) {
	a, b := newSynth(28, 16, 1, 20000), newSynth(29, 16, 1, 20000)
	a.noTotal = true
	file := append(a.encode(), b.encode()...)
	r := open(t, bytes.NewReader(file), nil)
	for _, pos := range []int64{19000, 19999, 20000, 25000} {
		if err := r.SeekFrame(pos); err != nil {
			t.Fatal(err)
		}
		check(t, r, a.pcm[0][min(pos, 20000):])
	}
}

// TestSeekPastDamage has good audio behind more damage than one look
// covers.
func TestSeekPastDamage(t *testing.T) {
	s := newSynth(30, 16, 1, 192*100)
	b := s.encode()
	for _, at := range []int{3, 50, 97} {
		for _, size := range []int{seekWindow + 5, 9*seekWindow + 5} {
			file := append(bytes.Clone(b[:s.starts[at]]), make([]byte, size)...)
			file = append(file, b[s.starts[at]:]...)
			r := open(t, bytes.NewReader(file), nil)
			for _, i := range []int{99, 98, at, at - 1, 1} {
				pos := i*192 + 7
				if err := r.SeekFrame(int64(pos)); err != nil {
					t.Fatal(err)
				}
				buf := make([]int32, 1)
				_, err := r.ReadInt32(buf)
				if errors.Is(err, audio.ErrDamaged) {
					_, err = r.ReadInt32(buf)
				}
				if err != nil || buf[0] != s.pcm[0][pos] {
					t.Errorf("damage of %d at frame %d, seek to frame %d: %v, %v, want %d", size, at, i, buf[0], err, s.pcm[0][pos])
				}
			}
		}
	}
}

// badSector is a file that cannot be read from offset from up to to. A
// read that comes to it gives the bytes before it with the error.
type badSector struct {
	*bytes.Reader
	from, to int64
}

func (b *badSector) Read(p []byte) (int, error) {
	at, _ := b.Seek(0, io.SeekCurrent)
	if at < b.from && at+int64(len(p)) >= b.from {
		n, _ := b.Reader.Read(p[:b.from-at])
		return n, io.ErrClosedPipe
	}
	if at >= b.from && at < b.to {
		return 0, io.ErrClosedPipe
	}
	return b.Reader.Read(p)
}

func TestSeekNearBadSector(t *testing.T) {
	s := newSynth(32, 16, 1, 192*2000)
	b := s.encode()
	size := int64(len(b))
	buf := make([]int32, 1)

	// Only a check on the whole file gets to its last bytes.
	r := open(t, &badSector{bytes.NewReader(b), size - 100, size}, nil)
	for pos := int64(0); pos < 192*1000; pos += 5000 {
		if err := r.SeekFrame(pos); err != nil {
			t.Fatal(err)
		}
		if _, err := r.ReadInt32(buf); err != nil || buf[0] != s.pcm[0][pos] {
			t.Errorf("position %d: %v, %v", pos, buf[0], err)
		}
	}

	// A frame that ends right before the bad part is good.
	file := b[:s.starts[2]]
	r = open(t, &badSector{bytes.NewReader(file), int64(len(file)), size}, nil)
	if err := r.SeekFrame(200); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadInt32(buf); err != nil || buf[0] != s.pcm[0][200] {
		t.Errorf("the frame before the bad part: %v, %v", buf[0], err)
	}
}

// TestSeekInOneFrame has streams of one frame that is shorter than
// STREAMINFO says, by itself and in Ogg.
func TestSeekInOneFrame(t *testing.T) {
	s := newSynth(33, 16, 1, 150)
	s.minmax = [2]int{4096, 4096}
	for i, b := range [][]byte{s.encode(), muxOgg(t, s)} {
		r := open(t, bytes.NewReader(b), nil)
		for _, pos := range []int64{149, 1, 0, 150, 7, 1000} {
			if err := r.SeekFrame(pos); err != nil {
				t.Fatal(err)
			}
			got, _ := readAll(t, r.ReadInt32, 1)
			if want := s.pcm[0][min(pos, 150):]; !slices.Equal(got, want) {
				t.Errorf("file %d, position %d: %d samples, want %d", i, pos, len(got), len(want))
			}
		}
	}
}

// sparse is a file that is followed by zeros up to size.
type sparse struct {
	b         []byte
	pos, size int64
	read      int64
}

func (s *sparse) Read(p []byte) (int, error) {
	p = p[:min(int64(len(p)), s.size-s.pos)]
	if len(p) == 0 {
		return 0, io.EOF
	}
	clear(p)
	if s.pos < int64(len(s.b)) {
		copy(p, s.b[s.pos:])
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

// TestSeekInSparseFile checks that a seek does not read a huge file.
func TestSeekInSparseFile(t *testing.T) {
	s := newSynth(27, 16, 1, 20000)
	s.noTotal = true
	in := &sparse{b: s.encode(), size: 1 << 42}
	r := open(t, in, nil)
	buf := make([]int32, 1)
	if err := r.SeekFrame(15000); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadInt32(buf); err != nil || buf[0] != s.pcm[0][15000] {
		t.Errorf("%d, %v, want %d", buf[0], err, s.pcm[0][15000])
	}
	if err := r.SeekFrame(1000000); err != nil && !errors.Is(err, ErrFormat) {
		t.Error(err)
	}
	if in.read > 2*maxSeekWork {
		t.Errorf("%d bytes read", in.read)
	}
}

// damaged checks a reader of a stream with damage: samples outside the
// frames in bad are right, inside them they are silent.
func damaged(t *testing.T, r *Reader, s *synth, errs int, bad ...int) {
	t.Helper()
	got, n := readAll(t, r.ReadInt32, len(s.pcm))
	if n != errs {
		t.Errorf("%d errors, want %d", n, errs)
	}
	want := s.interleaved()
	size := s.block * len(s.pcm)
	for _, i := range bad {
		clear(want[min(i*size, len(want)):min((i+1)*size, len(want))])
	}
	if !slices.Equal(got, want) {
		t.Errorf("wrong samples: %d, want %d", len(got), len(want))
	}
}

func TestDamage(t *testing.T) {
	s := newSynth(31, 16, 2, 20*192)
	good := s.encode()
	at := func(i int) int { return s.starts[i] }
	cut := func(from, to int) []byte { return append(bytes.Clone(good[:from]), good[to:]...) }
	flip := func(i int) []byte {
		b := bytes.Clone(good)
		b[i] ^= 0x10
		return b
	}
	for _, c := range []struct {
		name string
		file []byte
		errs int
		bad  []int
	}{
		{"none", good, 0, nil},
		{"header", flip(at(5) + 2), 1, []int{5}},
		{"CRC-8", flip(at(5) + 5), 1, []int{5}},
		{"CRC-16", flip(at(6) - 1), 1, []int{5}},
		{"first frame", flip(at(0)), 1, []int{0}},
		{"frame removed", cut(at(7), at(9)), 1, []int{7, 8}},
		{"end of a frame removed", cut(at(8)-9, at(8)), 1, []int{7}},
		{"start of a frame removed", cut(at(8), at(8)+3), 1, []int{8}},
		{"bytes inserted", append(append(bytes.Clone(good[:at(4)]), "\xff\xff\xf8junk\xff"...), good[at(4):]...), 1, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			damaged(t, open(t, noSeek{bytes.NewReader(c.file)}, nil), s, c.errs, c.bad...)
			// Seeking to the damage gives silence there, in time.
			r := open(t, bytes.NewReader(c.file), nil)
			for i, x := range s.interleaved() {
				if i%97 != 0 {
					continue
				}
				if err := r.SeekFrame(int64(i / 2)); err != nil {
					t.Fatal(err)
				}
				buf := make([]int32, 2)
				_, err := r.ReadInt32(buf)
				for range 3 {
					if errors.Is(err, audio.ErrDamaged) {
						_, err = r.ReadInt32(buf)
					}
				}
				if slices.Contains(c.bad, i/2/s.block) {
					x = 0
				}
				if err != nil || buf[i%2] != x {
					t.Fatalf("position %d: %v, %v, want %d", i/2, buf, err, x)
				}
			}
		})
	}

	// A file that ends early gives what is there.
	r := open(t, bytes.NewReader(good[:at(10)+20]), nil)
	got, n := readAll(t, r.ReadInt32, 2)
	if n != 1 || !slices.Equal(got, s.interleaved()[:10*2*192]) {
		t.Errorf("cut off: %d samples, %d errors", len(got), n)
	}
	// One that was joined late begins at 0.
	late := append(bytes.Clone(good[:s.audio]), good[at(6):]...)
	r = open(t, bytes.NewReader(late), nil)
	got, n = readAll(t, r.ReadInt32, 2)
	if n != 0 || !slices.Equal(got, s.interleaved()[6*2*192:]) {
		t.Errorf("joined late: %d samples, %d errors", len(got), n)
	}
	if err := r.SeekFrame(193); err != nil {
		t.Fatal(err)
	}
	buf := make([]int32, 2)
	if _, err := r.ReadInt32(buf); err != nil || buf[1] != s.pcm[1][7*192+1] {
		t.Errorf("seek in a file joined late: %v, %v", buf, err)
	}
}

func TestTrailer(t *testing.T) {
	for _, c := range []struct {
		tail    string
		noTotal bool
		errs    int
	}{
		{"TAG" + strings.Repeat("\xff", 125), true, 0},
		{"APETAGEX\xd0\x07", true, 0},
		{"\xff", false, 0},
		{"anything at all", false, 0},
		{"anything at all", true, 1},
		{"\xff\xf8", true, 1},
	} {
		s := newSynth(41, 16, 1, 1000)
		s.noTotal = c.noTotal
		r := open(t, strings.NewReader(string(s.encode())+c.tail), nil)
		got, errs := readAll(t, r.ReadInt32, 1)
		if errs != c.errs || !slices.Equal(got, s.pcm[0]) {
			t.Errorf("%q: %d errors, want %d; %d samples", c.tail, errs, c.errs, len(got))
		}
		if err := r.SeekFrame(999); err != nil {
			t.Error(err)
		}
		if got, _ := readAll(t, r.ReadInt32, 1); !slices.Equal(got, s.pcm[0][999:]) {
			t.Errorf("%q: %v after a seek", c.tail, got)
		}
	}
}

func TestVerifyMD5(t *testing.T) {
	s := newSynth(51, 20, 3, 3000)
	b := s.encode()
	b[8+18]++
	check(t, open(t, bytes.NewReader(b), nil), s.interleaved())
	r := open(t, bytes.NewReader(b), &Options{VerifyMD5: true})
	for range 2 {
		got, errs := readAll(t, r.ReadInt32, 3)
		if errs != 1 || !slices.Equal(got, s.interleaved()) {
			t.Errorf("%d errors, %d samples", errs, len(got))
		}
		r.SeekFrame(0)
	}
	r.SeekFrame(5) // not checked
	if _, errs := readAll(t, r.ReadInt32, 3); errs != 0 {
		t.Errorf("%d errors after a seek", errs)
	}
	clear(b[8+18 : 8+34]) // no MD5
	check(t, open(t, bytes.NewReader(b), &Options{VerifyMD5: true}), s.interleaved())
}

func TestLayout(t *testing.T) {
	for _, c := range []struct {
		comment string
		ch      int
		want    audio.Layout
	}{
		{"TITLE=x", 6, audio.Surround51},
		{"waveformatextensible_channel_mask=0x60F", 6, 0x60f},
		{"WAVEFORMATEXTENSIBLE_CHANNEL_MASK=0x4", 1, audio.Mono},
		{"WAVEFORMATEXTENSIBLE_CHANNEL_MASK=0x0", 2, 0},
		{"WAVEFORMATEXTENSIBLE_CHANNEL_MASK=x", 2, audio.Stereo},
	} {
		s := newSynth(1, 16, c.ch, 10)
		s.comments = []string{"LONG=" + strings.Repeat("x", 100000), c.comment, "ARTIST=y"}
		if got := open(t, bytes.NewReader(s.encode()), nil).Format().Layout; got != c.want {
			t.Errorf("%s: %#x, want %#x", c.comment, got, c.want)
		}
	}
}

// TestCommentCount has a comment block that ends long before the number
// of comments it states.
func TestCommentCount(t *testing.T) {
	s := newSynth(1, 16, 1, 10)
	s.comments = []string{}
	b := s.encode()
	i := bytes.Index(b, []byte("synth"))
	copy(b[i+5:], "\xff\xff\xff\xff")
	r := &countReads{r: bytes.NewReader(b[i-4:])}
	if _, ok := readMask(bufio.NewReaderSize(io.LimitReader(r, 13), 16)); ok || r.n > 100 {
		t.Errorf("%v after %d reads", ok, r.n)
	}
	check(t, open(t, bytes.NewReader(b), nil), s.pcm[0])
}

type countReads struct {
	r io.Reader
	n int
}

func (c *countReads) Read(p []byte) (int, error) {
	c.n++
	return c.r.Read(p)
}

func TestHeaderErrors(t *testing.T) {
	good := newSynth(1, 16, 2, 10).encode()
	with := func(i int, v ...byte) []byte {
		b := bytes.Clone(good)
		copy(b[i:], v)
		return b
	}
	for _, c := range []struct {
		name string
		file []byte
		want error
	}{
		{"empty", nil, ErrFormat},
		{"other file", []byte("RIFF then something"), ErrFormat},
		{"only magic", good[:4], ErrFormat},
		{"cut in STREAMINFO", good[:30], ErrFormat},
		{"cut in a block", good[:44], ErrFormat},
		{"no STREAMINFO", with(4, 1), ErrFormat},
		{"short STREAMINFO", with(7, 33), ErrFormat},
		{"no rate", with(18, 0, 0, 0), ErrFormat},
		{"2 bits", with(20, 0xf2, 0x10), ErrFormat},
		{"many blocks", append(bytes.Clone(good[:42]), bytes.Repeat([]byte{1, 0, 0, 0}, maxBlocks)...), media.ErrTooLarge},
		{"only ID3", bytes.Repeat([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), 20), ErrFormat},
		{"cut ID3", []byte("ID3\x04\x00\x00\x00\x00\x02\x00fLaC"), ErrFormat},
		{"broken Ogg", []byte("OggS and no more"), ErrFormat},
	} {
		for _, in := range []io.Reader{bytes.NewReader(c.file), noSeek{bytes.NewReader(c.file)}} {
			if _, err := NewReader(in, nil); !errors.Is(err, c.want) || !strings.HasPrefix(err.Error(), "flac: ") {
				t.Errorf("%s: %v, want %v", c.name, err, c.want)
			}
		}
	}
	boom := errors.New("boom")
	if _, err := NewReader(io.MultiReader(bytes.NewReader(good[:20]), iotest.ErrReader(boom)), nil); !errors.Is(err, boom) {
		t.Errorf("failing input: %v", err)
	}
	r := open(t, io.MultiReader(bytes.NewReader(good[:len(good)-5]), iotest.ErrReader(boom)), nil)
	for range 2 {
		if n, err := r.ReadInt32(make([]int32, 10)); n != 0 || !errors.Is(err, boom) || errors.Is(err, audio.ErrDamaged) {
			t.Errorf("failing input: %d, %v", n, err)
		}
	}
}

// TestFormatChange joins streams of different formats.
func TestFormatChange(t *testing.T) {
	a := newSynth(1, 16, 2, 192)
	first := a.encode()
	for _, f := range []func(*synth){
		func(s *synth) { s.pcm = s.pcm[:1] },
		func(s *synth) { s.bps, s.pcm = 8, newSynth(2, 8, 2, 192).pcm },
	} {
		s := newSynth(2, 16, 2, 192)
		f(s)
		var b []byte
		for h := (header{}); h.bits == 0; { // until the frame says its size
			b = s.encode()
			h, _ = parseHeader(b[s.audio:])
		}
		r := open(t, bytes.NewReader(append(bytes.Clone(first), b[s.audio:]...)), nil)
		buf := make([]int32, 2*192)
		if n, err := r.ReadInt32(buf); n != 2*192 || err != nil {
			t.Fatalf("%d, %v", n, err)
		}
		for range 2 {
			if n, err := r.ReadInt32(buf); n != 0 || !errors.Is(err, media.ErrUnsupported) {
				t.Errorf("%d, %v", n, err)
			}
		}
	}
}

// TestReservedValues sets the parts of a frame that must not be used and
// checks that the frame is refused.
func TestReservedValues(t *testing.T) {
	frame := func(sub func(w *bitWriter)) []byte {
		w := &bitWriter{}
		w.bits(0xfff8, 16)
		w.bits(6, 4) // block of 8 bits
		w.bits(0, 4)
		w.bits(0, 4)
		w.bits(0, 4)
		w.bits(0, 8)
		w.bits(15, 8)
		w.bits(uint64(crc8(w.b)), 8)
		sub(w)
		w.align()
		w.bits(uint64(crc16(w.b)), 16)
		return w.b
	}
	info := newSynth(1, 16, 1, 16)
	info.noTotal = true
	enc := info.encode()
	for _, c := range []struct {
		name string
		sub  func(w *bitWriter)
		ok   bool
	}{
		{"constant", func(w *bitWriter) { w.bits(0, 8); w.bits(5, 16) }, true},
		{"reserved bit", func(w *bitWriter) { w.bits(0x80, 8); w.bits(5, 16) }, false},
		{"reserved type", func(w *bitWriter) { w.bits(2<<1, 8); w.bits(5, 16) }, false},
		{"reserved fixed order", func(w *bitWriter) { w.bits(13<<1, 8); w.bits(0, 200) }, false},
		{"order over block", func(w *bitWriter) { w.bits(63<<1, 8); w.bits(0, 900) }, false},
		{"all bits wasted", func(w *bitWriter) { w.bits(1, 8); w.unary(15); w.bits(0, 64) }, false},
		{"long wasted code", func(w *bitWriter) { w.bits(1, 8); w.unary(1000); w.bits(0, 64) }, false},
		{"reserved precision", func(w *bitWriter) { w.bits(32<<1, 8); w.bits(0, 16); w.bits(15, 4); w.bits(0, 200) }, false},
		{"negative shift", func(w *bitWriter) { w.bits(32<<1, 8); w.bits(0, 16+4); w.bits(31, 5); w.bits(0, 200) }, false},
		{"reserved coding", func(w *bitWriter) { w.bits(8<<1, 8); w.bits(2, 2); w.bits(0, 4+4); w.bits(1<<16-1, 16) }, false},
		{"partitions over block", func(w *bitWriter) { w.bits(8<<1, 8); w.bits(0, 2); w.bits(5, 4); w.bits(1<<63, 64) }, false},
		{"partitions under order", func(w *bitWriter) { w.bits(10<<1, 8); w.bits(0, 32+2); w.bits(4, 4); w.bits(1<<63, 64) }, false},
		{"residual zero", func(w *bitWriter) { w.bits(8<<1, 8); w.bits(0, 2+4+4); w.bits(1<<16-1, 16) }, true},
		{"residual over 32 bits", func(w *bitWriter) {
			w.bits(8<<1, 8)
			w.bits(1, 2)
			w.bits(0, 4)
			w.bits(30, 5)
			w.unary(4)
			w.bits(0, 900)
		}, false},
		{"sample over 16 bits", func(w *bitWriter) {
			w.bits(8<<1, 8)
			w.bits(0, 2+4)
			w.bits(14, 4)
			w.unary(4)
			w.bits(0, 14)
			for range 15 {
				w.bits(1<<14, 15)
			}
		}, false},
	} {
		b := append(bytes.Clone(enc[:info.audio]), frame(c.sub)...)
		got, errs := readAll(t, open(t, bytes.NewReader(b), nil).ReadInt32, 1)
		if ok := len(got) == 16 && errs == 0; ok != c.ok || !ok && len(got) != 0 {
			t.Errorf("%s: %d samples, %d errors", c.name, len(got), errs)
		}
	}
	// Frame headers.
	for _, b := range []string{
		"\xff\xf8\x09\x10\x00", "\xff\xf8\x1f\x10\x00", "\xff\xf8\x19\xb0\x00", "\xff\xf8\x19\x16\x00", "\xff\xf8\x19\x11\x00",
		"\xff\xf8\x19\x10\xff", "\xff\xf8\x19\x10\x80", "\xff\xf8\x19\x10\xfe", "\xff\xf9\x19\x10\xc2\x00", "\xff\xfa\x19\x10\x00", "\xfe",
		"\xff\xf8\x79\x10\x00\xff\xff" + string(crc8([]byte("\xff\xf8\x79\x10\x00\xff\xff"))) + "\x00",
	} {
		if _, ok := parseHeader([]byte(b + strings.Repeat("\x00", 16))); ok != -1 {
			t.Errorf("header %x: %d", b, ok)
		}
	}
}

// TestRescanIsBounded makes a stream where every byte pair could begin a
// frame that ends far away, and counts the decoding work through the
// budget for it.
func TestRescanIsBounded(t *testing.T) {
	w := &bitWriter{}
	w.bits(0xfff8, 16)
	w.bits(7, 4)
	w.bits(0, 12)
	w.bits(0, 8)
	w.bits(9999, 16)
	w.bits(uint64(crc8(w.b)), 8)
	w.bits(1<<1, 8) // verbatim: 20,000 bytes that hold more such headers
	s := newSynth(1, 16, 1, 1)
	enc := s.encode()
	b := append(bytes.Clone(enc[:s.audio]), bytes.Repeat(w.b, 5000)...)
	r := open(t, bytes.NewReader(b), nil)
	r.spare = 100000
	_, errs := readAll(t, r.ReadInt32, 1)
	if errs < 2 || errs > 20 { // about (len(b) + spare) / 20,000; without a limit 5,000
		t.Errorf("%d frames were tried", errs)
	}
	// A seek gives up instead of trying them all.
	if err := r.SeekFrame(0); err != nil {
		t.Fatal(err)
	}
	work := int64(maxSeekWork - 100000)
	if _, _, err := r.probe(r.first, r.end, &work); !errors.Is(err, ErrFormat) {
		t.Errorf("probe: %v", err)
	}
}

func TestCRC(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 1))
	for n := range 100 {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rng.Uint32())
		}
		if uint32(crc8(b)) != slowCRC(b, 8, 0x07) || uint32(crc16(b)) != slowCRC(b, 16, 0x8005) {
			t.Fatalf("%d bytes: %#x, %#x", n, crc8(b), crc16(b))
		}
	}
}

// TestPredict holds the unrolled loops of predict against the plain sum,
// for every order and for blocks shorter and longer than each loop needs.
func TestPredict(t *testing.T) {
	rng := rand.New(rand.NewPCG(2, 2))
	for order := 1; order <= 32; order++ {
		for _, n := range []int{order, order + 1, 4, 5, 8, 9, 12, 13, 32, 33, 200} {
			if n >= order {
				checkPredict[int32](t, rng, order, n)
				checkPredict[int64](t, rng, order, n)
			}
		}
	}
}

func checkPredict[T int32 | int64](t *testing.T, rng *rand.Rand, order, n int) {
	t.Helper()
	var coef [32]int64
	for i := range coef[:order] {
		coef[i] = rng.Int64N(1<<15) - 1<<14
	}
	shift := uint(rng.IntN(16))
	got := make([]T, n)
	for i := range got {
		got[i] = T(rng.Int64N(1<<20) - 1<<19)
	}
	want := slices.Clone(got)
	for i := order; i < n; i++ {
		p := int64(0)
		for j, c := range coef[:order] {
			p += c * int64(want[i-1-j])
		}
		want[i] += T(p >> shift)
	}
	predict(got, order, &coef, shift)
	if !slices.Equal(got, want) {
		t.Fatalf("%T, order %d, %d samples: the unrolled loop differs", got, order, n)
	}
}

// BenchmarkPredict times the predictor alone at the orders that encoders
// use most: ffmpeg up to 8, flac -8 up to 12.
func BenchmarkPredict(b *testing.B) {
	for _, order := range []int{8, 12, 32} {
		b.Run(fmt.Sprintf("order=%d", order), func(b *testing.B) {
			coef := [32]int64{900, -700, 500, -300, 200, -100, 50, -25}
			res := make([]int32, 4096)
			for i := range res {
				res[i] = int32(i*7919%101) - 50
			}
			s := make([]int32, len(res))
			b.SetBytes(int64(4 * len(s)))
			for b.Loop() {
				copy(s, res)
				predict(s, order, &coef, 10)
			}
		})
	}
}

func TestNoAllocs(t *testing.T) {
	s := newSynth(61, 16, 2, 100000)
	s.block = 1152
	r := open(t, bytes.NewReader(s.encode()), &Options{VerifyMD5: true})
	buf := make([]float32, 1000)
	for range 20 {
		r.ReadFloat32(buf)
	}
	if n := testing.AllocsPerRun(100, func() { r.ReadFloat32(buf) }); n > 0 {
		t.Errorf("%v allocations per read", n)
	}
}

// BenchmarkDecode decodes noise and tones that the flac tool compressed
// with -8 (order 12, 16 bits, stereo). SetBytes counts the bytes of
// 16-bit PCM: 48 kHz stereo is 0.192 MB for each second.
func BenchmarkDecode(b *testing.B) {
	file, err := os.ReadFile("testdata/tool.flac")
	if err != nil {
		b.Fatal(err)
	}
	for _, md5 := range []bool{false, true} {
		b.Run(fmt.Sprintf("md5=%v", md5), func(b *testing.B) {
			r := open(b, bytes.NewReader(file), &Options{VerifyMD5: md5})
			buf := make([]float32, 8192)
			b.SetBytes(4 * r.Length())
			b.ReportAllocs()
			for b.Loop() {
				if err := r.SeekFrame(0); err != nil {
					b.Fatal(err)
				}
				for err = nil; err == nil; {
					_, err = r.ReadFloat32(buf)
				}
				if err != io.EOF {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkSeek seeks in a minute of 44.1 kHz mono without a table.
func BenchmarkSeek(b *testing.B) {
	s := newSynth(1, 16, 1, 44100*60)
	s.block = 4096
	r := open(b, bytes.NewReader(s.encode()), nil)
	pos := int64(0)
	for b.Loop() {
		pos = (pos + 1234567) % r.Length()
		if err := r.SeekFrame(pos); err != nil {
			b.Fatal(err)
		}
	}
}

// TestMagnitudes puts one wide sample among narrow ones of both signs, at
// each place of the eight that the loop takes at once.
func TestMagnitudes(t *testing.T) {
	for _, narrow := range []int32{0, 5, -5} {
		for _, wide := range []int32{1 << 15, -1<<15 - 1} {
			for i := range 11 {
				s := make([]int32, 11)
				for j := range s {
					s[j] = narrow
				}
				if magnitudes(s)>>15 != 0 {
					t.Fatalf("%d needs more than 16 bits", narrow)
				}
				s[i] = wide
				if magnitudes(s)>>15 == 0 {
					t.Errorf("%d at %d among %d is not seen", wide, i, narrow)
				}
			}
		}
	}
}
