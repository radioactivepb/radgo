package mjpeg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math/rand"
	"runtime"
	"slices"
	"testing"
)

func TestErrUnsupportedWrapsStd(t *testing.T) {
	if !errors.Is(ErrUnsupported, errors.ErrUnsupported) {
		t.Error("ErrUnsupported doesn't match errors.ErrUnsupported")
	}
}

// segment is one with its marker.
func segment(mark uint8, body []byte) []byte {
	return append(binary.BigEndian.AppendUint16([]byte{0xff, mark}, uint16(len(body)+2)), body...)
}

// with returns an image with more segments at its start.
func with(p []byte, segments ...[]byte) []byte {
	return slices.Concat(p[:2], slices.Concat(segments...), p[2:])
}

// without returns an image without its segments of one kind, which it also
// returns.
func without(p []byte, mark uint8) (rest, bodies []byte) {
	rest = append(rest, p[:2]...)
	at := 2
	for p[at+1] != markSOS {
		n := 2 + int(binary.BigEndian.Uint16(p[at+2:]))
		if p[at+1] == mark {
			bodies = append(bodies, p[at+4:at+n]...)
		} else {
			rest = append(rest, p[at:at+n]...)
		}
		at += n
	}
	return append(rest, p[at:]...), bodies
}

func avi1(polarity uint8) []byte {
	return segment(markAPP0, append([]byte("AVI1"), polarity, 0, 0, 0, 0, 0, 0, 0, 0, 0))
}

// Video without Huffman tables has the usual ones.
func TestUsualTables(t *testing.T) {
	p := clip(t, "420")[0]
	bare, tables := without(p, markDHT)
	if len(tables) < 400 {
		t.Fatal("the clip has no tables")
	}
	if sum(one(t, new(Decoder), bare)) != sum(one(t, new(Decoder), p)) {
		t.Error("another frame without tables")
	}
	// Tables of an image before this one are used again.
	p = clip(t, "fine")[0]
	d := new(Decoder)
	want := sum(one(t, d, p))
	noQuant, _ := without(p, markDQT)
	if _, err := new(Decoder).Decode(noQuant); !errors.Is(err, ErrInvalid) {
		t.Errorf("no quantization table: %v", err)
	}
	if sum(one(t, d, noQuant)) != want {
		t.Error("another frame with the tables of the one before")
	}
	// But its restart interval isn't.
	d = new(Decoder)
	one(t, d, clip(t, "restart")[0])
	if f := one(t, d, p); f.Damaged || sum(f) != want {
		t.Error("another frame after one with restart markers")
	}
}

// weave returns the planes of a frame of two fields.
func weave(top, bottom *Frame) (planes [3][]byte) {
	a, b := samples(top), samples(bottom)
	for i := range planes {
		w, h := sizeOf(top, i)
		for y := range h {
			planes[i] = append(planes[i], a[i][y*w:][:w]...)
			planes[i] = append(planes[i], b[i][y*w:][:w]...)
		}
	}
	return planes
}

func same(a, b [3][]byte) bool {
	return bytes.Equal(a[0], b[0]) && bytes.Equal(a[1], b[1]) && bytes.Equal(a[2], b[2])
}

func TestFields(t *testing.T) {
	// 100 rows become 50 of each plane, so that they can be compared.
	c := clip(t, "422")
	a, b := c[0], c[3]
	fa, fb := one(t, new(Decoder), a), one(t, new(Decoder), b)
	quickTime := segment(markAPP1, append([]byte{0, 0, 0, 0}, "mjpg\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"...))
	for _, c := range []struct {
		name      string
		packet    []byte
		height    int
		order     int
		firstIsUp bool
		topFirst  bool
	}{
		{"AVI, odd first", slices.Concat(with(a, avi1(1)), with(b, avi1(2))), 0, 0, true, true},
		{"AVI, even first", slices.Concat(with(a, avi1(2)), with(b, avi1(1))), 0, 0, false, false},
		{"AVI, padding", slices.Concat(with(a, avi1(1)), make([]byte, 77), with(b, avi1(2)), make([]byte, 9)), 160, 0, true, true},
		{"only the height", slices.Concat(a, b), 160, 0, true, true},
		{"height of 1080 for 540", slices.Concat(a, b), 158, 0, true, true},
		{"QuickTime A", slices.Concat(with(a, quickTime), with(b, quickTime)), 0, 1, true, true},
		{"QuickTime A, bottom first", slices.Concat(with(a, quickTime), with(b, quickTime)), 0, 6, false, false},
		{"QuickTime A, top stored first, bottom shown first", slices.Concat(with(a, quickTime), with(b, quickTime)), 0, 9, true, false},
		{"QuickTime A, bottom stored first, top shown first", slices.Concat(with(a, quickTime), with(b, quickTime)), 0, 14, false, true},
		{"QuickTime B", slices.Concat(formatB(t, a, true), formatB(t, b, false)), 0, 1, true, true},
	} {
		f := one(t, &Decoder{Height: c.height, FieldOrder: c.order}, c.packet)
		want := weave(fa, fb)
		if !c.firstIsUp {
			want = weave(fb, fa)
		}
		if f.Width != 128 || f.Height != 160 || f.RenderHeight != 160 || !f.Interlaced || f.TopFirst != c.topFirst || f.Damaged {
			f.Planes = [3][]byte{}
			t.Errorf("%s: %+v", c.name, *f)
		} else if !same(samples(f), want) {
			t.Errorf("%s: wrong samples", c.name)
		}
	}
	// These are whole frames.
	for _, c := range []struct {
		name   string
		packet []byte
		height int
	}{
		{"no sign of fields", slices.Concat(a, b), 0},
		{"the height of the image", slices.Concat(with(a, avi1(1)), with(b, avi1(2))), 80},
		{"marked, but alone", with(a, avi1(1)), 0},
		{"a second image of another size", slices.Concat(with(a, avi1(1)), clip(t, "420")[0]), 0},
	} {
		f := one(t, &Decoder{Height: c.height}, c.packet)
		if f.Height != 80 || f.Interlaced || f.Damaged || !same(samples(f), samples(fa)) {
			t.Errorf("%s: height %d, interlaced %v", c.name, f.Height, f.Interlaced)
		}
	}
	// One field alone is the whole picture.
	for _, polarity := range []uint8{1, 2} {
		f := one(t, &Decoder{Height: 160}, with(a, avi1(polarity)))
		if f.Height != 160 || f.Interlaced || f.Damaged || !same(samples(f), weave(fa, fa)) {
			t.Errorf("one field: height %d, interlaced %v, damaged %v", f.Height, f.Interlaced, f.Damaged)
		}
		f = one(t, &Decoder{Height: 160}, slices.Concat(with(a, avi1(polarity)), b[:40]))
		if f.Height != 160 || f.Interlaced || !f.Damaged || !same(samples(f), weave(fa, fa)) {
			t.Errorf("a damaged second field: height %d, interlaced %v, damaged %v", f.Height, f.Interlaced, f.Damaged)
		}
	}
}

// formatB makes an image of QuickTime's format B out of a JPEG image.
func formatB(t testing.TB, p []byte, more bool) []byte {
	t.Helper()
	_, quant := without(p, markDQT)
	_, huff := without(p, markDHT)
	_, frame := without(p, markSOF0)
	at := 2
	for p[at+1] != markSOS {
		at += 2 + int(binary.BigEndian.Uint16(p[at+2:]))
	}
	n := int(binary.BigEndian.Uint16(p[at+2:]))
	head := p[at+4 : at+2+n]
	coded := p[at+2+n:]
	coded = bytes.ReplaceAll(bytes.TrimSuffix(coded, []byte{0xff, 0xd9}), []byte{0xff, 0}, []byte{0xff})
	out := make([]byte, 40)
	copy(out[4:], "mjpg")
	put := func(i, n int) { binary.BigEndian.PutUint32(out[i:], uint32(n)) }
	for i, b := range [][]byte{quant, huff, frame, head} {
		put(20+4*i, len(out))
		out = append(out, segment(0, b)[2:]...)
	}
	put(36, len(out))
	out = append(out, coded...)
	put(8, len(out))
	for len(out)%16 != 0 {
		out = append(out, 0)
	}
	put(12, len(out))
	if more {
		put(16, len(out))
	}
	return out
}

func TestFormatB(t *testing.T) {
	for _, name := range []string{"420", "444", "gray"} {
		p := clip(t, name)[0]
		want := sum(one(t, new(Decoder), p))
		f := one(t, new(Decoder), formatB(t, p, false))
		if sum(f) != want || f.Damaged || f.Interlaced {
			t.Errorf("%s: another frame", name)
		}
	}
	p := formatB(t, clip(t, "420")[0], false)
	for _, at := range []int{20, 28, 32, 36} {
		bad := bytes.Clone(p)
		binary.BigEndian.PutUint32(bad[at:], 1<<31+5)
		if _, err := new(Decoder).Decode(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("offset at %d outside: %v", at, err)
		}
	}
}

// Cameras put other things around and between the parts of an image.
func TestAround(t *testing.T) {
	p := clip(t, "420")[0]
	want := sum(one(t, new(Decoder), p))
	fill := with(p, []byte{0xff, 0xff}) // fill bytes before a marker
	for name, data := range map[string][]byte{
		"before":        slices.Concat([]byte{1, 2, 0xff, 3}, p),
		"after":         slices.Concat(p, make([]byte, 50)),
		"no end":        p[:len(p)-2],
		"text":          with(p, segment(markCOM, []byte("hello")), segment(0xe5, make([]byte, 9))),
		"junk":          with(p, []byte{0, 7, 9}),
		"fill":          fill,
		"another image": slices.Concat(p, clip(t, "gray")[0]),
	} {
		if f := one(t, new(Decoder), data); sum(f) != want || f.Damaged {
			t.Errorf("%s: another frame", name)
		}
	}
}

func jfif(x, y uint16) []byte {
	b := binary.BigEndian.AppendUint16([]byte("JFIF\x00\x01\x01\x00"), x)
	return segment(markAPP0, append(binary.BigEndian.AppendUint16(b, y), 0, 0))
}

func TestSigns(t *testing.T) {
	p, _ := without(clip(t, "444")[0], markAPP0)
	p, _ = without(p, markCOM)
	f := one(t, new(Decoder), with(p, segment(markCOM, []byte("CS=ITU601"))))
	if f.Color.FullRange {
		t.Error("CS=ITU601 has the full range")
	}
	adobe := func(transform uint8) []byte {
		return segment(markAdob, append([]byte("Adobe\x00\x64\x00\x00\x00\x00"), transform))
	}
	for _, c := range []struct {
		packet []byte
		rgb    bool
	}{{p, false}, {with(p, adobe(0)), true}, {with(p, adobe(1)), false}, {with(p, jfif(1, 1), adobe(0)), false}} {
		if f := one(t, new(Decoder), c.packet); f.RGB != c.rgb {
			t.Errorf("RGB is %v, want %v", f.RGB, c.rgb)
		}
	}
	for _, c := range []struct {
		x, y uint16
		w, h int
	}{{1, 1, 70, 50}, {12, 10, 84, 50}, {10, 12, 70, 60}, {0, 1, 70, 50}, {900, 1, 70, 50}} {
		if f := one(t, new(Decoder), with(p, jfif(c.x, c.y))); f.RenderWidth != c.w || f.RenderHeight != c.h {
			t.Errorf("pixels of %d:%d: %dx%d", c.x, c.y, f.RenderWidth, f.RenderHeight)
		}
	}
}

func TestErrors(t *testing.T) {
	p := clip(t, "444")[0]
	at := bytes.Index(p, []byte{0xff, markSOF0}) + 4
	change := func(i int, b ...byte) []byte {
		c := bytes.Clone(p)
		copy(c[at+i:], b)
		return c
	}
	kind := func(mark uint8) []byte { return change(-3, mark) }
	scan := bytes.Index(p, []byte{0xff, markSOS}) - at + 4
	for _, c := range []struct {
		name   string
		packet []byte
		want   error
	}{
		{"nothing", nil, ErrInvalid},
		{"no image", []byte("hello"), ErrInvalid},
		{"no frame header", with(p, []byte{0xff, markEOI}), ErrInvalid},
		{"no scan", p[:at+20], ErrInvalid},
		{"no width", change(3, 0, 0), ErrInvalid},
		{"no height", change(1, 0, 0), ErrUnsupported},
		{"12 bits", change(0, 12), ErrUnsupported},
		{"4 components", change(5, 4), ErrInvalid},
		{"2 components", change(5, 2), ErrUnsupported},
		{"chroma larger than luma", change(7, 0x11, 0, 2, 0x22, 1, 3, 0x22), ErrUnsupported},
		{"no such table", change(8, 7), ErrInvalid},
		{"component twice", change(9, p[at+6]), ErrInvalid},
		{"scan of another component", change(scan+1, 99), ErrInvalid},
		{"scan with table 3", change(scan+2, 0x33), ErrInvalid},
		{"lossless", kind(0xc3), ErrUnsupported},
		{"arithmetic", kind(0xc9), ErrUnsupported},
		{"large", change(1, 0xff, 0xff, 0xff, 0xff), ErrTooLarge},
		{"bad quantization table", with(p, segment(markDQT, make([]byte, 9))), ErrInvalid},
		{"bad Huffman table", with(p, segment(markDHT, make([]byte, 9))), ErrInvalid},
		{"Huffman table of 300", with(p, segment(markDHT, append([]byte{0, 255, 45}, make([]byte, 400)...))), ErrInvalid},
	} {
		if _, err := new(Decoder).Decode(c.packet); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	for _, c := range []struct {
		most int
		want error
	}{{70*50 - 1, ErrTooLarge}, {70 * 50, nil}, {-1, nil}} {
		if _, err := (&Decoder{MaxPixels: c.most}).Decode(p); !errors.Is(err, c.want) {
			t.Errorf("MaxPixels %d: %v", c.most, err)
		}
	}
	// The limit is for both fields.
	if _, err := (&Decoder{MaxPixels: 70 * 99, Height: 100}).Decode(slices.Concat(p, p)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("two fields over the limit: %v", err)
	}
}

// A damaged part ends at the next restart marker.
func TestRestart(t *testing.T) {
	p := clip(t, "restart")[0]
	want := one(t, new(Decoder), p)
	var at []int // of the markers
	for i := range len(p) - 1 {
		if p[i] == 0xff && p[i+1] >= markRST0 && p[i+1] <= markRST7 {
			at = append(at, i)
		}
	}
	if len(at) < 10 {
		t.Fatalf("%d restart markers", len(at))
	}
	broken := bytes.Clone(p)
	for i := at[3] + 2; i < at[4]; i++ {
		broken[i] = 0xff * uint8(i%2) // no code is of ones only
	}
	zeros := bytes.Clone(p)
	for i := at[3] + 12; i < at[4]; i++ {
		zeros[i] = 0
	}
	for name, data := range map[string][]byte{
		"ones":              broken,
		"zeros":             zeros,
		"part is missing":   slices.Concat(p[:at[3]], p[at[4]:]),
		"2 are missing":     slices.Concat(p[:at[3]], p[at[5]:]),
		"end is missing":    p[:at[8]],
		"the middle of one": slices.Concat(p[:at[3]+5], p[at[3]+15:]),
	} {
		f := one(t, &Decoder{}, data)
		if !f.Damaged && name != "zeros" {
			t.Errorf("%s: not damaged", name)
		}
		// Each part is 3 units of 16x16.
		bad := 0
		for y := range f.Height {
			for x := range f.Width {
				if f.Planes[0][y*f.Strides[0]+x] != want.Planes[0][y*want.Strides[0]+x] {
					part := (y/16*9 + x/16) / 3
					bad = max(bad, part)
					if part < 4 || name != "end is missing" && part > 5 {
						t.Fatalf("%s: part %d is damaged", name, part)
					}
				}
			}
		}
		if bad == 0 {
			t.Errorf("%s: no damage", name)
		}
	}
}

func TestDamage(t *testing.T) {
	for _, name := range []string{"420", "scans", "gray"} {
		p := clip(t, name)[0]
		want := one(t, new(Decoder), p)
		f := one(t, new(Decoder), p[:len(p)*3/4])
		if !f.Damaged {
			t.Errorf("%s: three quarters aren't damaged", name)
		}
		if !bytes.Equal(f.Planes[0][:f.Width], want.Planes[0][:f.Width]) {
			t.Errorf("%s: the first row is wrong", name)
		}
		if last := f.Planes[0]; name != "scans" && last[len(last)-1] != 0x80 {
			t.Errorf("%s: what is missing isn't gray", name)
		}
	}
}

// Damaged packets give the same frames with any number of threads, whatever was
// in the memory before.
func TestDamageSame(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, name := range []string{"420", "422", "411", "restart", "scans", "rgb"} {
		var packets [][]byte
		for _, whole := range clip(t, name) {
			for range 20 {
				p := bytes.Clone(whole)
				for range 1 + r.Intn(3) {
					p[r.Intn(len(p))] ^= 1 << r.Intn(8)
				}
				packets = append(packets, p)
			}
		}
		run := func(threads int) (sums []string) {
			d := &Decoder{Threads: threads, MaxPixels: 1 << 20}
			use := func(frames []*Frame, err error) {
				if err != nil && !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
					t.Fatal(err)
				}
				for _, f := range frames {
					sums = append(sums, sum(f))
					f.Release()
				}
			}
			for _, p := range packets {
				use(d.Push(p, 0))
			}
			for len(d.outputs) > 0 {
				use(d.Drain())
			}
			return sums
		}
		if a, b := run(1), run(4); len(a) < 10 || !slices.Equal(a, b) {
			t.Errorf("%s: other frames with more threads", name)
		}
	}
}

// Progressive images come from the standard library.
func TestProgressive(t *testing.T) {
	for _, name := range []string{"progressive", "progressive-gray"} {
		p := clip(t, name)[0]
		of := map[string]string{"progressive": "scans", "progressive-gray": "gray"}[name]
		want, f := one(t, new(Decoder), clip(t, of)[0]), one(t, new(Decoder), p)
		if f.Width != want.Width || f.Height != want.Height || f.SubsamplingX != want.SubsamplingX || f.Gray != want.Gray {
			t.Fatalf("%s: %dx%d", name, f.Width, f.Height)
		}
		a, b := samples(f), samples(want)
		for i := range a {
			for k := range a[i] {
				if d := int(a[i][k]) - int(b[i][k]); d < -1 || d > 1 {
					t.Fatalf("%s: plane %d is another", name, i)
				}
			}
		}
		if _, err := new(Decoder).Decode(p[:len(p)/2]); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: half of it: %v", name, err)
		}
	}
	p := clip(t, "progressive")[0]
	// Its memory counts.
	var j job
	if err := new(Decoder).parse(&j); !errors.Is(err, ErrInvalid) {
		t.Error(err)
	}
	j.data = p
	if err := new(Decoder).parse(&j); err != nil || j.images[0].cost() != 5 {
		t.Errorf("cost %d, %v", j.images[0].cost(), err)
	}
	// The standard library shows this as RGB.
	red := with(p, segment(markAdob, append([]byte("Adobe\x00\x64\x00\x00\x00\x00"), 0)))
	red, _ = without(red, markAPP0)
	if _, err := new(Decoder).Decode(red); !errors.Is(err, ErrUnsupported) {
		t.Errorf("RGB with subsampling: %v", err)
	}
	at := bytes.Index(p, []byte{0xff, markSOS})
	n := scanLength(p[at+10:]) + 10
	many := slices.Concat(p[:at], bytes.Repeat(p[at:at+n], 100), p[at+n:])
	if _, err := new(Decoder).Decode(many); !errors.Is(err, ErrInvalid) {
		t.Errorf("100 scans more: %v", err)
	}
}

// Memory is used again: only the Frame and the slice it comes in are new.
func TestAllocations(t *testing.T) {
	packets := clip(t, "422")
	d := &Decoder{Threads: 1}
	i := 0
	next := func() {
		one(t, d, packets[i%len(packets)]).Release()
		i++
	}
	for range 2 * len(packets) {
		next()
	}
	if n := testing.AllocsPerRun(50, next); n > 2 {
		t.Errorf("%v allocations for a frame, want 2", n)
	}
	// A frame that is kept doesn't change.
	f := one(t, d, packets[0])
	before := sum(f)
	for range 10 {
		next()
	}
	if sum(f) != before {
		t.Error("a frame changed while it was kept")
	}
	// The packet's memory may be used again after Push.
	d = &Decoder{Threads: 4}
	want := goldenSums(t)["422"]
	buf, got := []byte(nil), []string(nil)
	for _, p := range packets {
		buf = append(buf[:0], p...)
		frames, err := d.Push(buf, 0)
		if err != nil {
			t.Fatal(err)
		}
		clear(buf)
		for _, f := range frames {
			got = append(got, sum(f))
		}
	}
	frames, err := d.Drain()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range frames {
		got = append(got, sum(f))
	}
	if !slices.Equal(got, want) {
		t.Error("wrong frames after the packets were changed")
	}
}

func FuzzDecode(f *testing.F) {
	for _, name := range []string{"420", "411", "444", "gray", "rgb", "restart", "scans", "progressive"} {
		f.Add(clip(f, name)[0], 0)
	}
	p := clip(f, "444")[0]
	f.Add(slices.Concat(with(p, avi1(1)), with(p, avi1(2))), 100)
	f.Add(slices.Concat(formatB(f, p, true), formatB(f, p, false)), 100)
	f.Fuzz(func(t *testing.T, data []byte, height int) {
		d := &Decoder{MaxPixels: 1 << 16, Threads: 1, Height: height}
		frames, err := d.Decode(data)
		if err != nil {
			if !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
				t.Fatal(err)
			}
			return
		}
		want := sum(frames[0])
		// Again, over what the memory has now.
		for i := range frames[0].picture.planes {
			for k := range frames[0].picture.planes[i] {
				frames[0].picture.planes[i][k] ^= 0x55
			}
		}
		frames[0].Release()
		d.tables = tables{}
		if frames, err = d.Decode(data); err != nil || sum(frames[0]) != want {
			t.Fatal("another frame the second time", err)
		}
	})
}

// A file of a few bytes can't make many large frames be in work at once.
func TestThreads(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(32))
	for _, c := range []struct{ set, w, h, want int }{{0, 1920, 1088, 16}, {0, 3840, 2160, 16}, {0, 8192, 8192, 2}, {0, 1 << 15, 1 << 15, 1}, {5, 8192, 8192, 5}} {
		d := Decoder{Threads: c.set}
		if got := d.threads(c.w, c.h); got != c.want {
			t.Errorf("%dx%d: %d frames at once, want %d", c.w, c.h, got, c.want)
		}
	}
}
