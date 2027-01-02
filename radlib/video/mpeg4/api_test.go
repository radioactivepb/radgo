package mpeg4

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"math/rand"
	"os"
	"runtime"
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

// count returns the first n numbers.
func count(n int) []int64 {
	r := make([]int64, n)
	for i := range r {
		r[i] = int64(i)
	}
	return r
}

func typeOf(packet []byte) int {
	return int(packet[bytes.Index(packet, []byte{0, 0, 1, codePicture})+4] >> 6)
}

// TestFrame checks what comes with the samples.
func TestFrame(t *testing.T) {
	frames := push(t, new(Decoder), clip(t, "interlaced.m4v"))
	if want := count(10); !slices.Equal(tags(frames), want) {
		t.Fatalf("tags %v, want %v", tags(frames), want)
	}
	for i, f := range frames {
		if f.Width != 240 || f.Height != 144 || f.RenderWidth != 240 || f.RenderHeight != 144 || !f.Interlaced || !f.TopFirst || f.Damaged || f.Key != (i == 0) {
			t.Fatalf("frame %d is %+v", i, *f)
		}
		if want := (media.ColorInfo{BitDepth: 8}); f.Color != want {
			t.Fatalf("color %+v, want %+v", f.Color, want)
		}
		if f.Strides != [3]int{240, 120, 120} || len(f.Planes[0]) != 240*144 || len(f.Planes[1]) != 120*72 || len(f.Planes[2]) != 120*72 {
			t.Fatalf("strides %v, planes of %d, %d and %d bytes", f.Strides, len(f.Planes[0]), len(f.Planes[1]), len(f.Planes[2]))
		}
	}
	f := push(t, new(Decoder), clip(t, "oddsize.m4v"))[0]
	if f.Width != 130 || f.Height != 98 || f.Strides != [3]int{144, 72, 72} || len(f.Planes[1]) != 72*49 || f.Interlaced || f.TopFirst {
		t.Fatalf("%+v", *f)
	}
}

// smallLayer writes the header of a layer of one macroblock. change may write
// other bits in the place of a part of it.
func smallLayer(change map[string]string) []byte {
	var w bitWriter
	w.start(codeLayerMin)
	for _, part := range [][2]string{
		{"start", "0" + "00000001" + "0"},
		{"shape of a pixel", "0001"},
		{"control", "0"},
		{"shape", "00"},
		{"ticks", "1" + "0000000000011001" + "1"},
		{"fixed rate", "0"},
		{"width", "1" + "0000000010000"},
		{"height", "1" + "0000000010000" + "1"},
		{"interlaced", "0"},
		{"no overlap", "1"},
		{"sprite", "0"},
		{"8 bits", "0"},
		{"matrices", "0"},
		{"no complexity", "1"},
		{"no markers", "1"},
		{"partitions", "0"},
		{"scalable", "0"},
	} {
		if s, ok := change[part[0]]; ok {
			w.code(s)
		} else {
			w.code(part[1])
		}
	}
	w.stuff()
	return w.buf
}

func TestLayer(t *testing.T) {
	later := "0" + "00000001" + "1" + "0010" + "001"
	for _, c := range []struct {
		name   string
		change map[string]string
		want   error
		check  func(l *layer) bool
	}{
		{"plain", nil, nil, func(l *layer) bool {
			return l.width == 16 && l.height == 16 && l.ticks == 25 && l.tickBits == 5 && l.noMarkers
		}},
		{"12:11", map[string]string{"shape of a pixel": "0010"}, nil, func(l *layer) bool { return l.pixelW == 12 && l.pixelH == 11 }},
		{"own shape", map[string]string{"shape of a pixel": "1111" + "00000101" + "00000011"}, nil, func(l *layer) bool { return l.pixelW == 5 && l.pixelH == 3 }},
		{"shape of zero", map[string]string{"shape of a pixel": "1111" + "00000000" + "00000011"}, nil, func(l *layer) bool { return l.pixelW == 1 && l.pixelH == 1 }},
		{"control", map[string]string{"control": "1" + "01" + "1" + "0"}, nil, func(l *layer) bool { return l.lowDelay && l.width == 16 }},
		{"fixed rate", map[string]string{"fixed rate": "1" + "00001"}, nil, func(l *layer) bool { return l.width == 16 }},
		{"matrix", map[string]string{"matrices": "1" + "1" + "00001001" + "00010000" + "00000000" + "0"}, nil, func(l *layer) bool {
			return l.matrices[0][0] == 9 && l.matrices[0][1] == 16 && l.matrices[0][63] == 16 && l.matrices[1] == defaultInter
		}},
		{"4:2:2", map[string]string{"control": "1" + "10" + "1" + "0"}, ErrUnsupported, nil},
		{"a shape", map[string]string{"shape": "01"}, ErrUnsupported, nil},
		{"no ticks", map[string]string{"ticks": "1" + "0000000000000000" + "1"}, ErrInvalid, nil},
		{"no width", map[string]string{"width": "1" + "0000000000000"}, ErrInvalid, nil},
		{"no height", map[string]string{"height": "1" + "0000000000000" + "1"}, ErrInvalid, nil},
		{"overlap", map[string]string{"no overlap": "0"}, ErrUnsupported, nil},
		{"static sprite", map[string]string{"sprite": "1"}, ErrUnsupported, nil},
		{"four points", map[string]string{"start": later, "sprite": "10" + "000100" + "00" + "0"}, ErrInvalid, nil},
		{"brightness", map[string]string{"start": later, "sprite": "10" + "000001" + "00" + "1"}, ErrUnsupported, nil},
		{"more bits", map[string]string{"8 bits": "1"}, ErrUnsupported, nil},
		{"codes for both ends", map[string]string{"partitions": "11"}, ErrUnsupported, nil},
		{"other references", map[string]string{"start": later, "sprite": "00", "no complexity": "0" + "1", "scalable": "1"}, ErrUnsupported, nil},
		{"scalable", map[string]string{"scalable": "1"}, ErrUnsupported, nil},
	} {
		var p parser
		l, err := p.readLayer(smallLayer(c.change)[4:])
		if !errors.Is(err, c.want) || c.want == nil && !c.check(l) {
			t.Errorf("%s: %v, %+v", c.name, err, l)
		}
	}
}

// TestHeaders gives packets that can't be decoded from their first bytes on.
func TestHeaders(t *testing.T) {
	packets := clip(t, "simple.m4v")
	key, inter := packets[0], packets[1]
	at := bytes.Index(key, []byte{0, 0, 1, codePicture})
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"empty":         {nil, ErrInvalid},
		"no start code": {key[1:3], ErrInvalid},
		"cut":           {key[:at-10], ErrInvalid},
		"no key frame":  {inter, ErrInvalid},
		"no layer":      {key[at:], ErrInvalid},
		"cut picture":   {key[:at+5], ErrInvalid},
		"a shape":       {append(smallLayer(map[string]string{"shape": "01"}), key[at:]...), ErrUnsupported},
	} {
		var d Decoder
		if _, err := d.Push(c.data, 0); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if _, err := d.Decode(inter); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: then an inter frame: %v", name, err)
		}
		// It says that there are no B pictures, so nothing has to be waited for.
		if frames, err := d.Decode(key); err != nil || len(frames) != 1 {
			t.Errorf("%s: then a key frame: %d frames, %v", name, len(frames), err)
		}
	}
}

func TestMaxPixels(t *testing.T) {
	key := clip(t, "oddsize.m4v")[0]
	for limit, ok := range map[int]bool{0: true, -1: true, 130 * 98: true, 130*98 - 1: false} {
		d := Decoder{MaxPixels: limit}
		_, err := d.Decode(key)
		if ok != (err == nil) || !ok && !errors.Is(err, ErrTooLarge) {
			t.Fatalf("MaxPixels %d: %v", limit, err)
		}
	}
}

// TestManyPictures gives a packet that would take much more memory than it has
// bytes.
func TestManyPictures(t *testing.T) {
	packets := clip(t, "simple.m4v")
	var d Decoder
	if _, err := d.Push(slices.Concat(packets[:5]...), 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("five pictures: %v", err)
	}
}

// TestThreads checks that fewer frames are in work at once if they are huge.
func TestThreads(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(16))
	for _, c := range []struct{ set, w, h, want int }{
		{0, 1920, 1080, 16}, {0, 3840, 2160, 16}, {0, 8191, 8191, 2}, {5, 8191, 8191, 5},
	} {
		if n := (&Decoder{Threads: c.set}).threads(c.w, c.h); n != c.want {
			t.Errorf("%d threads set, %dx%d: %d", c.set, c.w, c.h, n)
		}
	}
}

// pack moves each B picture into the packet before it, as DivX does, and puts
// what is given in its place.
func pack(packets [][]byte, empty []byte) [][]byte {
	var out [][]byte
	for i := 0; i < len(packets); i++ {
		p := packets[i]
		if i+1 < len(packets) && typeOf(p) != pictureB && typeOf(packets[i+1]) == pictureB {
			// The pictures after it move up, and the last place is free.
			out = append(out, slices.Concat(p, packets[i+1]))
			for i += 2; i < len(packets) && typeOf(packets[i]) == pictureB; i++ {
				out = append(out, packets[i])
			}
			i--
			out = append(out, empty)
			continue
		}
		out = append(out, p)
	}
	return out
}

// TestPackets divides a stream in other ways.
func TestPackets(t *testing.T) {
	packets := clip(t, "xvid.m4v")
	// What this one has of its own in the places of other pictures.
	packets = slices.DeleteFunc(packets, func(p []byte) bool { return len(p) < placeholder })
	frames := push(t, new(Decoder), packets)
	if !slices.Equal(tags(frames), count(len(packets))) {
		t.Fatalf("tags %v", tags(frames))
	}
	want, _ := decodeAll(t, new(Decoder), packets)
	at := bytes.Index(packets[0], []byte{0, 0, 1, codePicture})
	got, _ := decodeAll(t, new(Decoder), append([][]byte{packets[0][:at], packets[0][at:]}, packets[1:]...))
	if !slices.Equal(got, want) {
		t.Error("the headers in a packet of their own change the frames")
	}
	var d Decoder
	push(t, &d, packets[:1])
	var w bitWriter
	w.start(codePicture)
	w.put(pictureP, 2)
	w.put(1, 2)
	w.put(0, d.parser.layer.tickBits)
	w.put(2, 2)
	w.stuff()
	for name, empty := range map[string][]byte{
		"a picture that isn't coded": w.buf,
		"a byte":                     {0x7f},
		"nothing":                    {},
	} {
		packed := pack(packets, empty)
		if len(packed) != len(packets) {
			t.Fatalf("%d packets, want %d", len(packed), len(packets))
		}
		got, _ := decodeAll(t, new(Decoder), packed)
		if !slices.Equal(got, want) {
			t.Errorf("packed, with %s: other frames", name)
		}
		if frames := push(t, new(Decoder), packed); !slices.Equal(tags(frames), count(len(packets))) {
			t.Errorf("packed, with %s: tags %v", name, tags(frames))
		}
	}
}

// TestTimes gives times for tags, as in files that have them.
func TestTimes(t *testing.T) {
	packets := clip(t, "quarter.m4v")
	var shown, got []int64
	var d Decoder
	add := func(frames []*Frame, err error) {
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range frames {
			if f.Key != (len(got)%6 == 0) {
				t.Errorf("frame %d: key %v", len(got), f.Key)
			}
			got = append(got, f.Tag)
		}
	}
	for i := 0; i < len(packets); i++ {
		n := 0 // the B pictures after it, which are shown before
		if typeOf(packets[i]) != pictureB {
			for i+n+1 < len(packets) && typeOf(packets[i+n+1]) == pictureB {
				n++
			}
		} else {
			n = -1
		}
		shown = append(shown, 100*int64(i+n))
		add(d.Push(packets[i], 100*int64(i+n)))
	}
	add(d.Drain())
	slices.Sort(shown)
	if !slices.Equal(got, shown) {
		t.Fatalf("tags %v, want %v", got, shown)
	}
}

// TestNotCoded shows a frame again that has a packet of its own.
func TestNotCoded(t *testing.T) {
	g := &generator{Rand: rand.New(rand.NewSource(1))}
	g.randomLayer(streamKind{})
	g.ticks, g.tickBits = 25, 5
	g.writeLayer(streamKind{})
	g.picture(pictureI, 1, 0, streamKind{})
	g.start(codePicture)
	g.put(pictureP, 2)
	g.tick = 2
	g.time(0)
	g.put(0, 1)
	g.stuff()
	g.picture(pictureP, 3, 0, streamKind{})
	sums, damaged := decodeAll(t, new(Decoder), split(g.buf))
	if len(sums) != 3 || damaged > 0 || sums[0] != sums[1] || sums[1] == sums[2] {
		t.Fatalf("frames %v, %d damaged", sums, damaged)
	}
}

// TestSizes changes from one stream to another.
func TestSizes(t *testing.T) {
	a, b := clip(t, "interlaced.m4v"), clip(t, "global.m4v")
	x, _ := decodeAll(t, new(Decoder), a)
	y, _ := decodeAll(t, new(Decoder), b)
	got, _ := decodeAll(t, new(Decoder), slices.Concat(a, b, a))
	if !slices.Equal(got, slices.Concat(x, y, x)) {
		t.Fatal("other frames than those of the streams alone")
	}
}

// TestOpenGroup starts at a key frame whose B pictures refer to a frame before
// it.
func TestOpenGroup(t *testing.T) {
	packets := clip(t, "xvid.m4v")
	start := 0
	for i := 1; i+1 < len(packets); i++ {
		if typeOf(packets[i]) == pictureI && typeOf(packets[i+1]) == pictureB {
			start = i
		}
	}
	if start == 0 {
		t.Skip("the clip has no such frame")
	}
	at := bytes.Index(packets[0], []byte{0, 0, 1, codePicture})
	packets = append([][]byte{packets[0][:at]}, packets[start:]...)
	frames := push(t, new(Decoder), packets)
	if len(frames) == 0 || !frames[0].Key {
		t.Fatalf("%d frames", len(frames))
	}
	for _, f := range frames {
		if f.Damaged {
			t.Fatalf("frame %d is damaged", f.Tag)
		}
	}
}

// TestBrokenLink cuts frames out, as an editor does.
func TestBrokenLink(t *testing.T) {
	g := &generator{Rand: rand.New(rand.NewSource(1))}
	g.randomLayer(streamKind{})
	g.ticks, g.tickBits = 25, 5
	g.writeLayer(streamKind{})
	for i, typ := range []int{pictureI, pictureP, pictureI, pictureB, pictureP, pictureB} {
		if i == 2 {
			g.start(codeGroup)
			g.put(0, 11)
			g.put(1, 1)
			g.put(0, 6)
			g.put(1, 2)
		}
		time := []int{1, 2, 4, 3, 6, 5}[i]
		g.picture(typ, time, 0, streamKind{})
	}
	frames := push(t, new(Decoder), split(g.buf))
	if len(frames) != 5 || !frames[2].Key || frames[3].Key {
		t.Fatalf("%d frames", len(frames))
	}
}

// TestMissing takes a packet out of a frame: its macroblocks show the frame
// before, and the others are as they were.
func TestMissing(t *testing.T) {
	packets := clip(t, "partitions.m4v")
	whole := push(t, new(Decoder), packets[:2])
	p := packets[1]
	// Markers are 16 zeros and as many more as the range of vectors is.
	var s state
	d := Decoder{Threads: 1}
	push(t, &d, packets[:1])
	h, err := d.parser.readPicture(p[bytes.Index(p, []byte{0, 0, 1, codePicture})+4:], &s.bits)
	if err != nil {
		t.Fatal(err)
	}
	s.coded = &coded{pictureHeader: h, layer: d.parser.layer}
	head := len(p) - len(s.bits.data)
	total := s.mbW * s.mbH
	first, from := s.nextPacket(0, total)
	if first == total {
		t.Fatal("the picture has one packet")
	}
	rest := s.bits.data[from+4:]
	s.bits.init(rest)
	last, to := s.nextPacket(first, total)
	if last == total {
		t.Fatal("the picture has two packets")
	}
	to += from + 4
	got := push(t, new(Decoder), [][]byte{packets[0], slices.Concat(p[:head+from], p[head+to:])})
	if len(got) != 2 || got[0].Damaged || !got[1].Damaged {
		t.Fatalf("%d frames", len(got))
	}
	stride := got[1].Strides[0]
	for at := range total {
		want := whole[1]
		if at >= first && at < last {
			want = whole[0]
		}
		for y := range 16 {
			off := (at/s.mbW*16+y)*stride + at%s.mbW*16
			if !bytes.Equal(got[1].Planes[0][off:][:16], want.Planes[0][off:][:16]) {
				t.Fatalf("macroblock %d is wrong", at)
			}
		}
	}
}

// TestDamage damages packets: the decoder goes on, and is right again from
// the next key frame on.
func TestDamage(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	clips := []string{"interlaced.m4v", "partitions.m4v", "global.m4v", "quarter.m4v"}
	for i := range 80 {
		var packets [][]byte
		if i < len(clips) {
			packets = clip(t, clips[i])
		} else {
			packets = split(randomStreamOf(int64(i), streamKind{globalPartition: i%4 == 0}))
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
		// These streams count their time from zero on, without saying so.
		d.parser.base = 0
		if got, _ := decodeAll(t, &d, packets); !slices.Equal(got, want) {
			t.Fatalf("stream %d: other frames after the damage", i)
		}
	}
}

// TestDamageShowsNoOther damages packets: what is missing of a frame must not
// come from a frame that had its memory before.
func TestDamageShowsNoOther(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	for i := range 60 {
		packets := split(randomStreamOf(int64(i), streamKind{globalPartition: true}))
		for k, p := range packets {
			packets[k] = bytes.Clone(p)
			packets[k][r.Intn(len(p))] ^= 1 << r.Intn(8)
		}
		sums := func(release bool) (sums []string) {
			d := Decoder{Threads: 1}
			add := func(frames []*Frame) {
				for _, f := range frames {
					h := md5.New()
					addTo(h, f)
					sums = append(sums, hex.EncodeToString(h.Sum(nil)))
					if release {
						f.Release()
					}
				}
			}
			for k, p := range packets {
				frames, _ := d.Push(p, int64(k))
				add(frames)
			}
			frames, _ := d.Drain()
			add(frames)
			return sums
		}
		if !slices.Equal(sums(false), sums(true)) {
			t.Fatalf("stream %d: other frames in used memory", i)
		}
	}
}

func TestEncoder(t *testing.T) {
	for s, want := range map[string]encoder{
		"DivX503b1393p":                          {divx: 503, divxBuild: 1393},
		"DivX501Build413":                        {divx: 501, divxBuild: 413},
		"XviD0050":                               {xvid: 50},
		"Lavc57.107.100":                         {lavc: 57<<16 | 107<<8 | 100},
		"Lavc4669":                               {lavc: 4669},
		"FFmpeg0.4.6b4600":                       {lavc: 4600},
		"FFmpeg v0.4.8 / libavcodec build: 4680": {lavc: 4680},
		"DivX":                                   {},
		"Lavc":                                   {},
		"FFmpeg":                                 {},
		"nothing":                                {},
		"DivX99999999999999999999999b9":          {divx: 99999999, divxBuild: 99999999},
	} {
		var e encoder
		e.read([]byte(s))
		if e != want {
			t.Errorf("%s: %+v, want %+v", s, e, want)
		}
		if e.read([]byte(s)); e != want { // as before each key frame
			t.Errorf("%s said twice: %+v, want %+v", s, e, want)
		}
	}
	both := encoder{divx: 503, divxBuild: 1393, xvid: 50}
	if both.isDivX() || both.chroma(7) != 3 || both.trueEdges() {
		t.Error("Xvid that says it is DivX is taken for DivX")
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
	f.Add(randomStreamOf(1, streamKind{globalPartition: true}))
	f.Add(randomStreamOf(1, streamKind{fieldQuarter: true}))
	f.Fuzz(func(t *testing.T, data []byte) {
		d := Decoder{MaxPixels: 1 << 18, Threads: 1 + len(data)%3, FromAVI: len(data)&1 != 0}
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
