package mpeg2

import (
	"bytes"
	"errors"
	"math/rand"
	"os"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

func TestErrUnsupportedWrapsStd(t *testing.T) {
	if !errors.Is(ErrUnsupported, errors.ErrUnsupported) {
		t.Fatal("ErrUnsupported does not match errors.ErrUnsupported")
	}
}

func clip(t testing.TB, name string) [][]byte {
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return split(data)
}

// push decodes packets and returns their frames; tags are their numbers.
func push(t testing.TB, d *Decoder, packets [][]byte) []*Frame {
	t.Helper()
	var all []*Frame
	for i, p := range packets {
		frames, err := d.Push(p, int64(i))
		if err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
		all = append(all, frames...)
	}
	frames, err := d.Drain()
	if err != nil {
		t.Fatal(err)
	}
	return append(all, frames...)
}

func tags(frames []*Frame) []int64 {
	var r []int64
	for _, f := range frames {
		r = append(r, f.Tag)
	}
	return r
}

// TestFrame checks what comes with the samples.
func TestFrame(t *testing.T) {
	frames := push(t, new(Decoder), clip(t, "interlaced.m2v"))
	if want := []int64{0, 2, 3, 1, 5, 6, 4, 8, 9, 7, 11, 10}; !slices.Equal(tags(frames), want) {
		t.Fatalf("tags %v, want %v", tags(frames), want)
	}
	for i, f := range frames {
		if f.Width != 240 || f.Height != 144 || f.RenderWidth != 240 || f.RenderHeight != 144 ||
			f.SubsamplingX != 1 || f.SubsamplingY != 1 || !f.Interlaced || !f.TopFirst || f.Fields != 2 || f.Damaged {
			t.Fatalf("frame %d is %+v", i, *f)
		}
		if want := (media.ColorInfo{BitDepth: 8}); f.Color != want {
			t.Fatalf("color %+v, want %+v", f.Color, want)
		}
		if f.Strides != [3]int{240, 120, 120} || len(f.Planes[0]) != 240*144 || len(f.Planes[1]) != 120*72 || len(f.Planes[2]) != 120*72 {
			t.Fatalf("strides %v, planes of %d, %d and %d bytes", f.Strides, len(f.Planes[0]), len(f.Planes[1]), len(f.Planes[2]))
		}
	}
	f := push(t, new(Decoder), clip(t, "chroma422.m2v"))[0]
	if f.SubsamplingX != 1 || f.SubsamplingY != 0 || len(f.Planes[1]) != 72*112 || f.TopFirst {
		t.Fatalf("4:2:2: %+v", *f)
	}
	f = push(t, new(Decoder), clip(t, "oneslice.m1v"))[0]
	if f.Width != 130 || f.Height != 98 || f.Strides[0] != 144 || len(f.Planes[1]) != 72*49 || f.Interlaced {
		t.Fatalf("MPEG-1: %+v", *f)
	}
}

func TestHeaderFields(t *testing.T) {
	for _, c := range []struct {
		name string
		seq  sequence
		w    int
	}{
		{"square", sequence{width: 640, height: 480, aspect: 1}, 640},
		{"4:3", sequence{width: 720, height: 576, aspect: 2}, 768},
		{"16:9", sequence{width: 720, height: 576, aspect: 3}, 1024},
		{"2.21:1", sequence{width: 720, height: 576, aspect: 4}, 1273},
		{"pan and scan", sequence{width: 720, height: 576, aspect: 2, displayWidth: 540, displayHeight: 576}, 1024},
		{"a wrong part", sequence{width: 720, height: 576, aspect: 3, displayWidth: 720, displayHeight: 480}, 1024},
		{"reserved", sequence{width: 720, height: 576, aspect: 9}, 720},
		{"MPEG-1", sequence{mpeg1: true, width: 352, height: 288, aspect: 8}, 384},
	} {
		if w, h := c.seq.renderSize(); w != c.w || h != c.seq.height {
			t.Errorf("%s: %dx%d, want width %d", c.name, w, h, c.w)
		}
	}
	film := &sequence{chroma: 1}
	for _, c := range []struct {
		seq  *sequence
		pic  pictureHeader
		want [3]any
	}{
		{film, pictureHeader{structure: wholeFrame, progressive: true, repeatFirst: true, topFirst: true}, [3]any{false, true, 3}},
		{film, pictureHeader{structure: wholeFrame, topFirst: true}, [3]any{true, true, 2}},
		{film, pictureHeader{structure: bottomField}, [3]any{true, false, 2}},
		{&sequence{progressive: true}, pictureHeader{structure: wholeFrame, repeatFirst: true}, [3]any{false, false, 4}},
		{&sequence{progressive: true}, pictureHeader{structure: wholeFrame, repeatFirst: true, topFirst: true}, [3]any{false, false, 6}},
	} {
		f := c.seq.frame(&c.pic)
		if got := [3]any{f.Interlaced, f.TopFirst, f.Fields}; got != c.want {
			t.Errorf("%+v: %v, want %v", c.pic, got, c.want)
		}
	}
}

// TestHeaders gives packets that can't be decoded from their first bytes on.
func TestHeaders(t *testing.T) {
	packets := clip(t, "progressive.m2v")
	key, inter := packets[0], packets[1]
	change := func(at int, v byte) []byte {
		p := bytes.Clone(key)
		p[at] = v
		return p
	}
	// The sequence header takes 12 bytes, its extension 10.
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"empty":             {nil, ErrInvalid},
		"no start code":     {key[1:3], ErrInvalid},
		"cut":               {key[:9], ErrInvalid},
		"no width":          {append(change(4, 0)[:5:5], append([]byte{key[5] & 15}, key[6:]...)...), ErrInvalid},
		"scalable":          {append(bytes.Clone(key[:22]), 0, 0, 1, codeExtension, extScalable<<4, 0, 0), ErrUnsupported},
		"no chroma format":  {change(17, key[17]&^6), ErrInvalid},
		"no key frame":      {inter, ErrInvalid},
		"no sequence":       {key[22:], ErrInvalid},
		"no coding of MPEG": {bytes.Replace(key, []byte{0, 0, 1, codeExtension, extPictureCoding<<4 | 0xf}, []byte{0, 0, 1, codeExtension, 0xff}, 1), ErrInvalid},
	} {
		var d Decoder
		if _, err := d.Push(c.data, 0); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if _, err := d.Decode(inter); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: then an inter frame: %v", name, err)
		}
		if _, err := d.Decode(key); err != nil {
			t.Errorf("%s: then a key frame: %v", name, err)
		}
		if frames, err := d.Drain(); err != nil || len(frames) != 1 {
			t.Errorf("%s: then a key frame: %d frames, %v", name, len(frames), err)
		}
	}
}

func TestMaxPixels(t *testing.T) {
	key := clip(t, "progressive.m2v")[0] // 210x114
	for limit, ok := range map[int]bool{0: true, -1: true, 210 * 114: true, 210*114 - 1: false} {
		d := Decoder{MaxPixels: limit}
		_, err := d.Decode(key)
		if ok != (err == nil) || !ok && !errors.Is(err, ErrTooLarge) {
			t.Fatalf("MaxPixels %d: %v", limit, err)
		}
	}
}

// TestPackets divides a stream in other ways: the headers of the sequence in
// a packet of their own, fields one by one or both together.
func TestPackets(t *testing.T) {
	packets := clip(t, "progressive.m2v")
	want, _ := decodeAll(t, new(Decoder), packets)
	got, _ := decodeAll(t, new(Decoder), append([][]byte{packets[0][:22], packets[0][22:]}, packets[1:]...))
	if !slices.Equal(got, want) {
		t.Error("the headers in a packet of their own change the frames")
	}
	for i := range 20 {
		stream := randomStream(int64(i))
		one, _ := decodeAll(t, new(Decoder), split(stream))
		all, _ := decodeAll(t, new(Decoder), [][]byte{stream})
		if !slices.Equal(one, all) {
			t.Fatalf("stream %d as one packet gives other frames", i)
		}
	}
}

// TestSizes changes from one stream to another.
func TestSizes(t *testing.T) {
	a, b := clip(t, "progressive.m2v"), clip(t, "mpeg1.m1v")
	x, _ := decodeAll(t, new(Decoder), a)
	y, _ := decodeAll(t, new(Decoder), b)
	got, _ := decodeAll(t, new(Decoder), slices.Concat(a, b, a))
	if !slices.Equal(got, slices.Concat(x, y, x)) {
		t.Fatal("other frames than those of the streams alone")
	}
}

// TestOpenGroup starts in the middle, where the first B pictures refer to a
// frame before.
func TestOpenGroup(t *testing.T) {
	packets := clip(t, "interlaced.m2v")
	start := -1
	for i, p := range packets {
		if i > 0 && bytes.HasPrefix(p, []byte{0, 0, 1, codeSequence}) {
			start = i
			break
		}
	}
	if start < 0 {
		t.Skip("the clip has one group")
	}
	frames := push(t, new(Decoder), packets[start:])
	if n := len(packets) - start; len(frames) >= n || len(frames) < n-2 || frames[0].Tag != 0 {
		t.Fatalf("%d frames of %d packets, tags %v", len(frames), n, tags(frames))
	}
	for _, f := range frames {
		if f.Damaged {
			t.Fatalf("frame %d is damaged", f.Tag)
		}
	}
}

// TestBrokenLink cuts frames out, as an editor does.
func TestBrokenLink(t *testing.T) {
	g := &generator{Rand: rand.New(rand.NewSource(1)), mpeg1: true, progressiveSq: true, chroma: 1, width: 2, height: 2}
	g.sequence()
	for i, typ := range []int{pictureI, pictureP, pictureI, pictureB, pictureB, pictureP, pictureB} {
		if i == 2 {
			g.start(codeGroup)
			g.put(1<<12, 25)
			g.put(1, 2)
		}
		g.picture(i, typ, wholeFrame)
	}
	packets := split(g.buf)
	if got, want := tags(push(t, new(Decoder), packets)), []int64{0, 1, 2, 6, 5}; !slices.Equal(got, want) {
		t.Fatalf("frames %v, want %v", got, want)
	}
}

// TestMissing takes parts out of a frame: they show the frame before.
func TestMissing(t *testing.T) {
	packets := clip(t, "progressive.m2v")
	whole := push(t, new(Decoder), packets[:2])
	p := packets[1]
	from := bytes.Index(p, []byte{0, 0, 1, 3})
	to := bytes.Index(p, []byte{0, 0, 1, 4})
	got := push(t, new(Decoder), [][]byte{packets[0], slices.Concat(p[:from], p[to:])})
	if len(got) != 2 || got[0].Damaged || !got[1].Damaged {
		t.Fatalf("%d frames", len(got))
	}
	stride := got[1].Strides[0]
	for y := range 114 {
		want := whole[1]
		if y>>4 == 2 {
			want = whole[0]
		}
		if !bytes.Equal(got[1].Planes[0][y*stride:][:210], want.Planes[0][y*stride:][:210]) {
			t.Fatalf("row %d is wrong", y)
		}
	}
}

// TestMissingField leaves a field out: the other one is shown twice.
func TestMissingField(t *testing.T) {
	g := &generator{Rand: rand.New(rand.NewSource(1)), chroma: 1, width: 3, height: 4}
	g.sequence()
	g.picture(0, pictureI, bottomField)
	g.picture(1, pictureI, wholeFrame)
	frames := push(t, new(Decoder), split(g.buf))
	if len(frames) != 2 || !frames[0].Damaged || frames[1].Damaged {
		t.Fatalf("%d frames", len(frames))
	}
	p, stride := frames[0].Planes[0], frames[0].Strides[0]
	for y := 0; y < 58; y += 2 {
		if !bytes.Equal(p[y*stride:][:stride], p[(y+1)*stride:][:stride]) {
			t.Fatalf("rows %d and %d differ", y, y+1)
		}
	}
}

// TestDCPictures decodes D pictures, which hold only the average of each
// block, against I pictures with the same blocks.
func TestDCPictures(t *testing.T) {
	stream := func(typ int) []byte {
		g := &generator{Rand: rand.New(rand.NewSource(1)), mpeg1: true, progressiveSq: true, chroma: 1, width: 4, height: 3}
		g.sequence()
		g.start(codePicture)
		g.put(0, 10)
		g.put(uint32(typ), 3)
		g.put(0xffff, 16)
		g.put(0, 1)
		for row := range g.height {
			g.start(byte(row + 1))
			g.put(9<<1, 6)
			for range g.width {
				g.code("11")
				for i := range 6 {
					codes := dcLumaCodes
					if i >= 4 {
						codes = dcChromaCodes
					}
					n := g.Intn(5)
					g.code(string(bytes.Fields([]byte(codes))[n]))
					g.put(uint32(g.Intn(1<<n)), n)
					if typ == pictureI {
						g.code("10")
					}
				}
				if typ == pictureD {
					g.put(1, 1)
				}
			}
		}
		return g.buf
	}
	want, _ := decodeAll(t, new(Decoder), split(stream(pictureI)))
	got, damaged := decodeAll(t, new(Decoder), split(stream(pictureD)))
	if len(want) != 1 || !slices.Equal(got, want) || damaged > 0 {
		t.Fatalf("%v, want %v", got, want)
	}
}

// TestDamage damages packets: the decoder goes on, and is right again from
// the next key frame on.
func TestDamage(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for i := range 60 {
		var packets [][]byte
		if i < 3 {
			packets = clip(t, []string{"interlaced.m2v", "mpeg1.m1v", "oneslice.m1v"}[i])
		} else {
			packets = split(randomStream(int64(i)))
		}
		want, _ := decodeAll(t, new(Decoder), packets)
		d := Decoder{Threads: 1 + i%4}
		noticed := false
		for range 4 {
			for _, p := range packets {
				p = bytes.Clone(p)
				switch r.Intn(6) {
				case 0:
					p = p[:r.Intn(len(p)+1)]
				case 1:
					for range 1 + r.Intn(4) {
						p[r.Intn(len(p))] ^= 1 << r.Intn(8)
					}
				case 2:
					continue // lost
				}
				frames, err := d.Push(p, 0)
				noticed = noticed || err != nil
				for _, f := range frames {
					noticed = noticed || f.Damaged
					f.Release()
				}
			}
		}
		for {
			frames, err := d.Drain()
			for _, f := range frames {
				noticed = noticed || f.Damaged
			}
			if err == nil {
				break
			}
		}
		if !noticed {
			t.Errorf("stream %d: no damage was noticed", i)
		}
		if got, _ := decodeAll(t, &d, packets); !slices.Equal(got, want) {
			t.Fatalf("stream %d: other frames after the damage", i)
		}
	}
}

// FuzzDecode feeds changed streams to the decoder: it must return an error or
// frames, never panic or hang.
func FuzzDecode(f *testing.F) {
	_, data := streams(f)
	for _, b := range data {
		if len(b) < 20000 {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d := Decoder{MaxPixels: 1 << 18, Threads: 1 + len(data)%3}
		for i, p := range split(data) {
			frames, _ := d.Push(p, int64(i))
			for _, f := range frames {
				f.Release()
			}
		}
		for {
			if _, err := d.Drain(); err == nil {
				break
			}
		}
	})
}
