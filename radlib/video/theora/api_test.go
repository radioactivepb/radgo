package theora

import (
	"bytes"
	"errors"
	"math/rand"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

func TestErrUnsupportedWrapsStd(t *testing.T) {
	if !errors.Is(ErrUnsupported, errors.ErrUnsupported) {
		t.Error("ErrUnsupported doesn't match errors.ErrUnsupported")
	}
}

func one(t testing.TB, d *Decoder, packet []byte) *Frame {
	t.Helper()
	frames, err := d.Decode(packet)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 1 {
		t.Fatalf("%d frames", len(frames))
	}
	return frames[0]
}

func TestFrame(t *testing.T) {
	for _, c := range []struct {
		name       string
		w, h       int
		subX, subY int
	}{{"420.ogv", 192, 144, 1, 1}, {"crop.ogv", 148, 100, 1, 1}, {"422.ogv", 160, 96, 1, 0}, {"444.ogv", 112, 80, 0, 0}} {
		s := clip(t, c.name)
		d := s.decoder(t, 0)
		for i, p := range s.packets[:2] {
			f := one(t, d, p)
			if f.Width != c.w || f.Height != c.h || f.RenderWidth != c.w || f.RenderHeight != c.h ||
				f.SubsamplingX != c.subX || f.SubsamplingY != c.subY || f.Key != (i == 0) || f.Damaged {
				f.Planes = [3][]byte{}
				t.Errorf("%s: frame %d: %+v", c.name, i, *f)
			}
			f.Release()
		}
	}
}

// change returns the stream with other bytes in its first header.
func (s stream) change(t testing.TB, at int, b ...byte) stream {
	t.Helper()
	h, err := ogg.XiphUnlace(s.private)
	if err != nil {
		t.Fatal(err)
	}
	first := bytes.Clone(h[0])
	copy(first[at:], b)
	return stream{ogg.XiphLace([][]byte{first, h[1], h[2]}), s.packets}
}

func TestHeaders(t *testing.T) {
	s := clip(t, "420.ogv")
	// Pixels of 16:11, and PAL colors.
	wide := s.change(t, 30, 0, 0, 16, 0, 0, 11, 2)
	f := one(t, wide.decoder(t, 0), s.packets[0])
	if want := (media.ColorInfo{Primaries: 5, Transfer: 1, Matrix: 5, BitDepth: 8}); f.RenderWidth != 279 || f.RenderHeight != 144 || f.Color != want {
		t.Errorf("%dx%d, %+v", f.RenderWidth, f.RenderHeight, f.Color)
	}
	tall := s.change(t, 30, 0, 0, 1, 0, 0, 2, 1)
	f = one(t, tall.decoder(t, 0), s.packets[0])
	if want := (media.ColorInfo{Primaries: 4, Transfer: 1, Matrix: 6, BitDepth: 8}); f.RenderWidth != 192 || f.RenderHeight != 288 || f.Color != want {
		t.Errorf("%dx%d, %+v", f.RenderWidth, f.RenderHeight, f.Color)
	}
	for _, c := range []struct {
		name string
		at   int
		b    []byte
		want error
	}{
		{"version 4", 7, []byte{4}, ErrUnsupported},
		{"format 1", 41, []byte{0x08}, ErrUnsupported},
		{"no width", 14, []byte{0, 0, 0}, ErrInvalid},
		{"picture outside", 20, []byte{1}, ErrInvalid},
		{"no frame", 10, []byte{0, 0}, ErrInvalid},
		{"65535 macroblocks across", 10, []byte{255, 255, 255, 255}, ErrTooLarge},
		{"not a header", 1, []byte("vorbis"), ErrInvalid},
	} {
		if err := new(Decoder).SetHeaders(s.change(t, c.at, c.b...).private); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	// Every shorter setup header is an error.
	h, _ := ogg.XiphUnlace(s.private)
	for n := 7; n < len(h[2]); n += 31 {
		if err := new(Decoder).SetHeaders(ogg.XiphLace([][]byte{h[0], h[1], h[2][:n]})); !errors.Is(err, ErrInvalid) {
			t.Fatalf("setup header of %d bytes: %v", n, err)
		}
	}
	for _, private := range [][]byte{nil, h[0], ogg.XiphLace(h[:2]), ogg.XiphLace([][]byte{h[2], h[1], h[0]})} {
		if err := new(Decoder).SetHeaders(private); !errors.Is(err, ErrInvalid) {
			t.Errorf("bad CodecPrivate: %v", err)
		}
	}
	// The headers may come as packets.
	d := new(Decoder)
	for _, p := range h {
		if frames, err := d.Push(p, 0); err != nil || len(frames) > 0 {
			t.Fatal(frames, err)
		}
	}
	one(t, d, s.packets[0])
}

func TestMaxPixels(t *testing.T) {
	s := clip(t, "420.ogv")
	for _, c := range []struct {
		most int
		want error
	}{{192*144 - 1, ErrTooLarge}, {192 * 144, nil}, {-1, nil}} {
		d := &Decoder{MaxPixels: c.most}
		if err := d.SetHeaders(s.private); !errors.Is(err, c.want) {
			t.Errorf("MaxPixels %d: %v", c.most, err)
		}
	}
}

func TestOrder(t *testing.T) {
	s := clip(t, "420.ogv")
	if _, err := new(Decoder).Push(s.packets[0], 0); !errors.Is(err, ErrInvalid) {
		t.Errorf("without headers: %v", err)
	}
	d := s.decoder(t, 0)
	for _, p := range [][]byte{nil, s.packets[1]} {
		if _, err := d.Push(p, 0); !errors.Is(err, ErrInvalid) {
			t.Errorf("without a key frame: %v", err)
		}
	}
	// An empty packet shows the frame again, and the frames after it are as
	// before.
	want, _ := decodeAll(t, s.decoder(t, 0), s.packets)
	packets := slices.Insert(slices.Clone(s.packets), 5, nil, nil)
	got, _ := decodeAll(t, s.decoder(t, 0), packets)
	if !slices.Equal(got, slices.Insert(slices.Clone(want), 5, want[4], want[4])) {
		t.Error("wrong frames around empty packets")
	}
	one(t, d, s.packets[0])
	if f := one(t, d, nil); f.Key {
		t.Error("a repeated frame is a key frame")
	}
}

// Frames that the caller keeps don't change, and their memory is used again
// after Release.
func TestRelease(t *testing.T) {
	s := clip(t, "420.ogv")
	d := s.decoder(t, 0)
	f := one(t, d, s.packets[0])
	before := sum(f)
	for _, p := range s.packets[1:] {
		one(t, d, p).Release()
	}
	if sum(f) != before {
		t.Error("a frame changed while it was kept")
	}
	f.Release()
	if n := len(d.pools.pictures); n < 1 || n > maxPictures {
		t.Errorf("%d pictures are kept", n)
	}
	if n := testing.AllocsPerRun(20, func() { one(t, d, s.packets[1]).Release() }); n > 40 {
		t.Errorf("%v allocations for a frame", n)
	}
	size := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			one(b, d, s.packets[1]).Release()
		}
	}).AllocedBytesPerOp()
	if size > 192*144/2 {
		t.Errorf("%d bytes for each frame", size)
	}
}

func TestDamage(t *testing.T) {
	s := clip(t, "420.ogv")
	d := s.decoder(t, 0)
	one(t, d, s.packets[0]).Release()
	for _, n := range []int{1, 2, 20, len(s.packets[1]) / 2} {
		if f := one(t, d, s.packets[1][:n]); !f.Damaged {
			t.Errorf("packet of %d bytes: not damaged", n)
		}
	}
	if _, err := d.Push([]byte{0x00, 0x70}, 0); !errors.Is(err, ErrInvalid) {
		t.Errorf("reserved bits: %v", err)
	}
	// All is well again with the next key frame.
	got := one(t, d, s.packets[0])
	if want := one(t, s.decoder(t, 0), s.packets[0]); sum(got) != sum(want) || got.Damaged {
		t.Error("the key frame after damage is wrong")
	}
}

// Damaged packets give the same frames with any number of threads, and no
// panics.
func TestDamageSame(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for i := range 60 {
		s := randomStream(int64(i), false)
		for j, p := range s.packets {
			p = bytes.Clone(p)
			for range 1 + r.Intn(4) {
				p[r.Intn(len(p))] ^= 1 << r.Intn(8)
			}
			p[0] &= 0x7f
			if j == 0 {
				p[0] &= 0x3f
			}
			s.packets[j] = p
		}
		run := func(threads int) (sums []string) {
			d := s.decoder(t, threads)
			for _, p := range s.packets {
				frames, err := d.Decode(p)
				if err != nil && !errors.Is(err, ErrInvalid) {
					t.Fatal(err)
				}
				for _, f := range frames {
					sums = append(sums, sum(f))
					f.Release()
				}
			}
			return sums
		}
		if !slices.Equal(run(1), run(4)) {
			t.Errorf("stream %d: other frames with more threads", i)
		}
	}
}

func FuzzDecode(f *testing.F) {
	for _, name := range []string{"420.ogv", "crop.ogv", "444.ogv"} {
		s := clip(f, name)
		f.Add(s.private, s.packets[0], s.packets[1])
	}
	for i := range 3 {
		s := randomStream(int64(i), false)
		f.Add(s.private, s.packets[0], s.packets[1])
	}
	f.Fuzz(func(t *testing.T, private, a, b []byte) {
		d := &Decoder{MaxPixels: 1 << 16}
		if d.SetHeaders(private) != nil {
			return
		}
		for _, p := range [][]byte{a, b, nil, b} {
			frames, err := d.Push(p, 0)
			if err != nil {
				continue
			}
			for _, f := range frames {
				f.Release()
			}
		}
		if _, err := d.Drain(); err != nil {
			t.Fatal(err)
		}
	})
}

func FuzzHeaders(f *testing.F) {
	f.Add(clip(f, "420.ogv").private)
	f.Add(randomStream(1, false).private)
	f.Fuzz(func(t *testing.T, private []byte) {
		d := &Decoder{MaxPixels: 1 << 16}
		if err := d.SetHeaders(private); err != nil && !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
			t.Fatal(err)
		}
	})
}

// The transform in vector code gives what the one in Go does, also for
// numbers that no encoder writes.
func TestTransform(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for i := range 2000 {
		var coefs, other, samples [64]int32
		used := 4 + 4*(i%2)
		for range 1 + r.Intn(20) {
			v := int32(r.Intn(1<<(2+i%15)) - 1<<(1+i%15))
			coefs[8*r.Intn(8)+r.Intn(used)] = v
		}
		other = coefs
		got, want := make([]byte, 64), make([]byte, 64)
		r.Read(got)
		copy(want, got)
		addResidual(got, 8, &coefs, &samples, used)
		addResidualGo(want, 8, &other, used)
		if !bytes.Equal(got, want) || coefs != [64]int32{} || other != [64]int32{} {
			t.Fatalf("block %d differs", i)
		}
	}
}

func TestAddConstant(t *testing.T) {
	for v := -300; v <= 300; v++ {
		got := make([]byte, 64)
		for i := range got {
			got[i] = byte(i * 37)
		}
		got[0], got[1], got[2] = 0, 255, 128
		want := bytes.Clone(got)
		addConstant(got, 8, v)
		for i, x := range want {
			want[i] = byte(max(0, min(255, int(x)+v)))
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%d: %v, want %v", v, got, want)
		}
	}
}

// A file of a few bytes can't make many large frames be in work at once.
func TestAtOnce(t *testing.T) {
	for _, c := range []struct{ w, h, want int }{{1920, 1088, 8}, {3840, 2160, 8}, {8192, 8192, 2}, {1 << 15, 1 << 15, 1}} {
		d := Decoder{info: info{codedWidth: c.w, codedHeight: c.h}}
		if got := d.atOnce(); got != c.want {
			t.Errorf("%dx%d: %d frames at once, want %d", c.w, c.h, got, c.want)
		}
	}
}

// The packet's memory may be used again after Push.
func TestPacketMemory(t *testing.T) {
	s := clip(t, "420.ogv")
	want, _ := decodeAll(t, s.decoder(t, 1), s.packets)
	d := s.decoder(t, 4)
	var got []string
	use := func(frames []*Frame, err error) {
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range frames {
			got = append(got, sum(f))
			f.Release()
		}
	}
	var buf []byte
	for _, p := range s.packets {
		buf = append(buf[:0], p...)
		use(d.Push(buf, 0))
		clear(buf)
	}
	use(d.Drain())
	if !slices.Equal(got, want) {
		t.Error("wrong frames after the packets were changed")
	}
}

// A table with one code gives tokens without a bit of the packet, and past its
// end the zeros can be codes too. Neither fills the lists of a large frame.
func TestTokensForNothing(t *testing.T) {
	const size = 64 // macroblocks each way
	for _, c := range []struct {
		name  string
		codes int // tokens 9, which are coefficients of 1, or a table of this one alone
	}{{"one code of no bits", 1}, {"codes of zeros", 2}} {
		w := &bitWriter{data: []byte("\x80theora\x03\x02\x01"), n: 80}
		w.bits(size, 16)
		w.bits(size, 16)
		w.bits(16*size, 24)
		w.bits(16*size, 24)
		for _, n := range []int{8, 8, 32, 32, 24, 24, 8, 24, 6, 5} {
			w.bits(0, n)
		}
		w.bits(3, 2)
		w.bits(0, 3)
		d := Decoder{Threads: 1} // so that the packet is in the pool after Decode
		if _, err := d.Push(w.data, 0); err != nil {
			t.Fatal(err)
		}
		w = &bitWriter{data: []byte("\x82theora"), n: 56}
		w.bits(0, 3) // no loop filter limits
		for range 2 {
			w.bits(0, 4)
			for range 64 {
				w.bits(1, 1)
			}
		}
		w.bits(0, 9) // one matrix, of ones
		for range 64 {
			w.bits(1, 8)
		}
		w.bits(62, 6)
		for i := 1; i < 6; i++ {
			w.bits(0, 1)
			if i > 2 {
				w.bits(0, 1)
			}
		}
		for range 80 {
			if c.codes == 2 {
				w.bits(0, 1)
				w.bits(1, 1)
				w.bits(9, 5)
			}
			w.bits(1, 1)
			w.bits(9, 5)
		}
		if _, err := d.Push(w.data, 0); err != nil {
			t.Fatal(err)
		}
		f := one(t, &d, make([]byte, 16))
		if !f.Damaged {
			t.Errorf("%s: not damaged", c.name)
		}
		blocks := 3 * 4 * size * size
		if n := len(d.pools.packets[0].tokens); n == 0 || n > (maxFree+1)*blocks {
			t.Errorf("%s: %d tokens for %d blocks", c.name, n, blocks)
		}
	}
}

func TestLargePacketIsNotKept(t *testing.T) {
	var d Decoder
	d.putPacket(&packet{tokens: make([]uint32, maxKept/4)})
	d.putPacket(&packet{tokens: make([]uint32, maxKept/4+1)})
	if a, b := d.pools.packets[0], d.pools.packets[1]; a.tokens == nil || b.tokens != nil {
		t.Errorf("kept %d and %d tokens", len(a.tokens), len(b.tokens))
	}
}
