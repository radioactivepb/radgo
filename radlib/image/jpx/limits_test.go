package jpx

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

var background = context.Background()

func known(err error) bool {
	return errors.Is(err, ErrFormat) || errors.Is(err, ErrTooLarge) || errors.Is(err, ErrUnsupported)
}

// TestCutShort cuts files off: what was read is given, with an error.
func TestCutShort(t *testing.T) {
	want := originalGrays(t)
	for _, name := range []string{"gray.jp2", "rlcp.jp2", "lossy-color.jp2", "bypass.jp2", "tiles.jp2", "styles.jp2"} {
		b := read(t, name)
		last := 0
		for _, part := range []int{3, 5, 7, 9} {
			p, err := Decode(background, b[:len(b)*part/10], nil)
			if p == nil || !errors.Is(err, ErrFormat) {
				t.Errorf("%s: %v, %v", name, p != nil, err)
				continue
			}
			off := 0
			for i, v := range grays(t, p) {
				off += max(int(v), int(want[i])) - min(int(v), int(want[i]))
			}
			off /= len(want)
			if part > 3 && off > last+1 || part == 9 && off > 12 {
				t.Errorf("%s: %d tenths are %d off, fewer %d", name, part, off, last)
			}
			last = off
		}
		// Without its end mark it is whole.
		p, err := Decode(background, b[:len(b)-2], nil)
		if err != nil || p == nil {
			t.Errorf("%s without its end: %v", name, err)
		}
	}
}

// TestCutBlock cuts a picture of one block with one layer: the passes before
// the cut are kept, and the one with the cut in it is left out. Its noise
// would be as large as the bit-plane.
func TestCutBlock(t *testing.T) {
	e := newCoding(64, 64, 0, 8)
	e.block = 2
	b := e.encode()
	for cut := 200; cut < len(b)-300; cut += 371 {
		p, _ := Decode(background, b[:len(b)-cut], nil)
		if p == nil {
			t.Fatal("no picture")
		}
		far := 0
		for i, v := range e.comps[0].v {
			d := int(p.Pix[i]) - int(v)
			far = max(far, d, -d)
		}
		// So many bit-planes are missing at most, by what is left.
		if left := len(b) - cut; left > 1500 && far > 64 || left > 2800 && far > 16 {
			t.Errorf("%d of %d bytes: up to %d off", left, len(b), far)
		}
	}
}

func TestMissingTile(t *testing.T) {
	e := newCoding(40, 40, 1, 8)
	e.tw, e.th = 20, 20
	b := e.encode()
	// The second tile goes.
	first := bytes.Index(b, u16(mSOT))
	n := int(binary.BigEndian.Uint32(b[first+6:]))
	second := first + n
	n = int(binary.BigEndian.Uint32(b[second+6:]))
	p, err := Decode(background, slices.Concat(b[:second], b[second+n:]), nil)
	if p == nil || !errors.Is(err, ErrFormat) {
		t.Fatal(err)
	}
	for i, v := range e.comps[0].v {
		if i%40 >= 20 && i/40 < 20 {
			v = 128
		}
		if int32(p.Pix[i]) != v {
			t.Fatalf("pixel %d: %d, want %d", i, p.Pix[i], v)
		}
	}
}

func TestRefused(t *testing.T) {
	b := read(t, "stream.j2k")
	at := func(m int, off int, v ...byte) []byte {
		c := bytes.Clone(b)
		copy(c[bytes.Index(c, u16(m))+off:], v)
		return c
	}
	for name, c := range map[string]struct {
		b    []byte
		want error
	}{
		"nothing":           {nil, ErrFormat},
		"text":              {[]byte("JPEG 2000"), ErrFormat},
		"only a start":      {b[:2], ErrFormat},
		"size alone":        {b[:40], ErrFormat},
		"header alone":      {b[:bytes.Index(b, u16(mSOT))], ErrFormat},
		"no size":           {at(mSIZ, 0, 0xFF, 0x64), ErrFormat},
		"too wide":          {at(mSIZ, 6, 0x10, 0, 0, 0), ErrTooLarge},
		"far too wide":      {at(mSIZ, 6, 0xFF, 0xFF, 0xFF, 0xFF), ErrTooLarge},
		"no pixels":         {at(mSIZ, 6, 0, 0, 0, 0), ErrFormat},
		"high throughput":   {at(mSIZ, 4, 0x40, 0), ErrUnsupported},
		"blocks of part 15": {at(mCOD, 12, 0x40), ErrUnsupported},
		"filter of part 2":  {at(mCOD, 13, 2), ErrUnsupported},
		"38 bits":           {at(mSIZ, 40, 37), ErrUnsupported},
		"many components":   {at(mSIZ, 38, 1, 0), ErrUnsupported},
		"levels":            {at(mCOD, 9, 33), ErrFormat},
	} {
		p, err := Decode(background, c.b, nil)
		if p != nil || !errors.Is(err, c.want) {
			t.Errorf("%s: %v, %v", name, p != nil, err)
		}
	}
	e := newCoding(8, 8, 0, 8)
	b = e.encode()
	sot := bytes.Index(b, u16(mSOT))
	if _, err := Decode(background, slices.Concat(b[:sot], mark(0xFF74, u32(0)), b[sot:]), nil); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("a marker of part 2: %v", err)
	}
	e.extra = mark(0xFF64, []byte("\x00\x01a comment"))
	e.check(t, mustDecode(t, e.encode(), nil))
}

func TestLimits(t *testing.T) {
	b := read(t, "stream.j2k")
	size := int64(117 * 83)
	for _, c := range []struct {
		name string
		opt  Options
		want error
	}{
		{"at the pixels", Options{MaxPixels: 117 * 83}, nil},
		{"over the pixels", Options{MaxPixels: 117*83 - 1}, ErrTooLarge},
		{"no limits", Options{MaxPixels: -1, MaxMemory: -1, MaxWork: -1}, nil},
		{"memory", Options{MaxMemory: 8 * size}, nil},
		{"too little memory", Options{MaxMemory: 5 * size}, ErrTooLarge},
		{"work", Options{MaxWork: 50 * size}, nil},
		{"too little work", Options{MaxWork: 5 * size}, ErrTooLarge},
	} {
		p, err := Decode(background, b, &c.opt)
		if !errors.Is(err, c.want) || (p == nil) != (c.want != nil) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	ctx, cancel := context.WithCancel(background)
	cancel()
	if p, err := Decode(ctx, b, nil); p != nil || !errors.Is(err, context.Canceled) {
		t.Error("canceled:", err)
	}
}

// slowContext ends after it was asked some times.
type slowContext struct {
	context.Context
	left int
}

func (c *slowContext) Err() error {
	if c.left--; c.left < 0 {
		return context.DeadlineExceeded
	}
	return nil
}

func TestStopped(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1)) // slowContext is for one goroutine
	b := read(t, "tiles.jp2")
	count := &slowContext{background, 1 << 30}
	if _, err := Decode(count, b, nil); err != nil {
		t.Fatal(err)
	}
	asked := 1<<30 - count.left
	for i := 0; i < asked; i += 1 + asked/50 {
		if p, err := Decode(&slowContext{background, i}, b, nil); p != nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("stopped at %d of %d: %v", i, asked, err)
		}
	}
}

// TestShrink has too little room for the whole picture.
func TestShrink(t *testing.T) {
	want := originalGrays(t)
	// shrunk decodes b with the least memory that is enough.
	shrunk := func(name string, b []byte, most int) *Picture {
		for room := int64(8000); ; room += room / 16 {
			p, err := Decode(background, b, &Options{MaxMemory: room, MaxShrink: most})
			if errors.Is(err, ErrTooLarge) && room < 1<<20 {
				continue
			}
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if _, err := Decode(background, b, &Options{MaxMemory: room}); !errors.Is(err, ErrTooLarge) {
				t.Errorf("%s: %d bytes are enough for the whole: %v", name, room, err)
			}
			return p
		}
	}
	for _, name := range []string{"gray.jp2", "tiles.jp2", "lossy-color.jp2", "alpha.jp2"} {
		p := shrunk(name, read(t, name), 2)
		w, h := p.Width, p.Height
		if p.Shrunk < 1 || w > ceilShift(117, p.Shrunk) || w < 117>>p.Shrunk || h > ceilShift(83, p.Shrunk) || h < 83>>p.Shrunk {
			t.Errorf("%s: %d x %d", name, w, h)
		}
		// Each pixel is about the mean of those it stands for.
		k, sum := 1<<p.Shrunk, 0.0
		got := grays(t, p)
		for y := 1; y < h-1; y++ {
			for x := 1; x < w-1; x++ {
				mean := 0
				for i := range k * k {
					mean += int(want[min(y*k+i/k, 82)*117+min(x*k+i%k, 116)])
				}
				sum += math.Abs(float64(mean)/float64(k*k) - float64(got[y*w+x]))
			}
		}
		if sum /= float64(w * h); sum > 25 {
			t.Errorf("%s: %.1f off", name, sum)
		}
	}
	if _, err := Decode(background, read(t, "levels.jp2"), &Options{MaxMemory: 1000, MaxShrink: 9}); !errors.Is(err, ErrTooLarge) {
		t.Error("no smaller one stored:", err)
	}
	// Components of half the size.
	e := newCoding(203, 205, 1, 8, 8, 8)
	e.x0, e.x1, e.block = 3, 206, 2
	for i := 1; i < 3; i++ {
		c := &e.comps[i]
		c.dx, c.dy = 2, 2
		c.v = noise(ceilDiv(e.x1, 2)-ceilDiv(e.x0, 2), 103, 8, false, uint64(i))
	}
	p := shrunk("420", e.encode(), 1)
	if p.Shrunk != 1 || p.Width != (e.x1+1)/2-(e.x0+1)/2 {
		t.Errorf("420: %d, %d wide", p.Shrunk, p.Width)
	}
}

// TestDamaged changes bytes all over the files: no panic, and no long work.
func TestDamaged(t *testing.T) {
	files := map[string][]byte{}
	for _, name := range []string{"styles.jp2", "tiles.jp2", "rpcl.jp2", "poc.jp2", "lossy-roi.jp2", "alpha.jp2"} {
		files[name] = read(t, name)
	}
	for _, name := range []string{"ppm", "ppt", "tiles 420", "layers"} {
		files[name] = testCodings()[name].encode()
	}
	// A third as many places under the race detector, which is several times
	// slower; all of them are tried without it.
	grow := 9
	if testutil.RaceEnabled {
		grow = 3
	}
	for name, b := range files {
		start := time.Now()
		for i := 0; i < len(b); i += 1 + i/grow {
			for _, v := range []byte{255, b[i] ^ 1, b[i] ^ 0x80} {
				c := bytes.Clone(b)
				c[i] = v
				if p, err := Decode(background, c, &Options{MaxPixels: 1 << 17}); (p == nil && err == nil) || err != nil && !known(err) {
					t.Fatalf("%s, byte %d: %v", name, i, err)
				}
			}
		}
		if d := time.Since(start); d > 5*time.Minute {
			t.Error(name, "took", d)
		}
	}
}

// bomb has square tiles of one level, whose precincts are 1<<prec wide,
// and data in each.
func bomb(side, tile, comps, levels, prec, changes, tiles int, data ...byte) []byte {
	b := slices.Concat(u16(mSOC),
		mark(mSIZ, u16(0), u32(side), u32(side), u32(0), u32(0), u32(tile), u32(tile), u32(0), u32(0), u16(comps), bytes.Repeat([]byte{7, 1, 1}, comps)),
		mark(mCOD, []byte{1, 0, 0xFF, 0xFF, 0, byte(levels), 0, 0, 0, 1}, bytes.Repeat([]byte{byte(prec | prec<<4)}, levels+1)),
		mark(mQCD, bytes.Repeat([]byte{8 << 3}, 1+1+3*levels)))
	for ; changes > 0; changes -= 9000 {
		b = append(b, mark(mPOC, bytes.Repeat([]byte{0, 0, 0, 1, 33, 0, 2}, min(changes, 9000)))...)
	}
	for i := range tiles {
		b = append(b, slices.Concat(u16(mSOT), u16(10), u16(i), u32(14+len(data)), []byte{0, 1}, u16(mSOD), data)...)
	}
	return b
}

// Headers of some hundred bytes can ask for a million precincts, for the same
// packets in thousands of orders, for many tiles that each keep a list of
// these, and for coding passes without data. All of it is counted.
func TestBombs(t *testing.T) {
	// All 164 passes that a packet can have for each block, and no data.
	w, cols := &headerWriter{}, 64
	none := testTree{cols: cols, values: make([]int, cols*cols), nodes: map[[3]int]*testNode{}}
	empty := testTree{cols: cols, values: make([]int, cols*cols), nodes: map[[3]int]*testNode{}}
	w.bit(1)
	for k := range cols * cols {
		none.code(w, k, 1)
		empty.code(w, k, 1)
		w.passes(164)
		w.bits(0, 1+3+7)
	}
	passes := bomb(4*cols, 4*cols, 1, 0, 15, 0, 1, w.end()...)
	for name, c := range map[string]struct {
		b    []byte
		want error
	}{
		"small":               {bomb(256, 128, 3, 0, 15, 2, 4, 0), nil},
		"precincts":           {bomb(8000, 8000, 1, 0, 0, 0, 1, 0), ErrTooLarge},
		"tiles":               {bomb(1000, 1, 1, 0, 15, 0, 1, 0), ErrFormat},
		"components":          {bomb(255, 1, 64, 0, 15, 0, 1, 0), ErrTooLarge},
		"levels":              {bomb(200, 1, 13, 32, 15, 0, 40000, 0), ErrTooLarge},
		"changes":             {bomb(256, 256, 1, 0, 0, 90000, 1, make([]byte, 1<<16)...), ErrTooLarge},
		"changes of tiles":    {bomb(255, 1, 1, 0, 15, 9000, 2000, 0), nil},
		"layers of nothing":   {bomb(1024, 1024, 1, 0, 15, 0, 1, bytes.Repeat([]byte{0x80, 0}, 30000)...), ErrTooLarge},
		"passes without data": {passes, nil},
	} {
		start := time.Now()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		p, err := Decode(background, c.b, nil)
		runtime.ReadMemStats(&after)
		if c.want != nil && !errors.Is(err, c.want) || err != nil && !known(err) {
			t.Errorf("%s, %d bytes: %v, %v", name, len(c.b), p != nil, err)
		}
		// Nothing of this takes long, or much memory in all.
		took, mb := time.Since(start), (after.TotalAlloc-before.TotalAlloc)>>20
		steps := int64(0)
		if p != nil {
			steps = p.Work
		}
		t.Logf("%s: %d bytes, %v, %d MB, %d steps, %v", name, len(c.b), took, mb, steps, err)
		if took > 20*time.Second || mb > 2500 {
			t.Errorf("%s, %d bytes: %v, %d MB", name, len(c.b), took, mb)
		}
	}
}

// What a file with many tiles costs is known from its headers, and a file that
// may go on doesn't take memory for each tile anew.
func TestManyTiles(t *testing.T) {
	b := bomb(200, 1, 13, 32, 15, 0, 10000, 0)
	for name, c := range map[string]struct {
		work int64
		most uint64 // MB in all
		want error
	}{
		"refused": {0, 40, ErrTooLarge},
		"decoded": {-1, 200, ErrFormat}, // the other tiles are missing
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		p, err := Decode(background, b, &Options{MaxWork: c.work})
		runtime.ReadMemStats(&after)
		if !errors.Is(err, c.want) || (p != nil) != (c.work < 0) {
			t.Errorf("%s: %v, %v", name, p != nil, err)
		}
		if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > c.most {
			t.Errorf("%s: %d MB", name, mb)
		}
	}
	// What is foreseen is never more than what it takes.
	for _, c := range []struct{ side, tile, comps, levels, prec int }{{64, 16, 3, 2, 4}, {50, 7, 1, 0, 15}, {20, 5, 2, 32, 1}, {20, 5, 2, 3, 0}} {
		b := bomb(c.side, c.tile, c.comps, c.levels, c.prec, 0, 9, 0)
		p, err := Decode(background, b, &Options{MaxWork: -1})
		if p == nil {
			t.Fatal(c, err)
		}
		if p, err = Decode(background, b, &Options{MaxWork: p.Work}); p == nil {
			t.Error(c, err)
		}
	}
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.j*")
	for _, name := range files {
		f.Add(read(f, filepath.Base(name)), false)
	}
	for _, e := range testCodings() {
		if e.x1*e.y1 < 7000 {
			f.Add(e.encode(), false)
		}
	}
	f.Add(jp2File(newCoding(8, 8, 1, 8).encode(), enumerated(16), box("pclr", []byte{0, 2, 3, 7, 7, 11, 1, 2, 0, 3, 4, 5, 15, 6}), box("cmap", []byte{0, 0, 1, 0, 0, 0, 1, 1, 0, 0, 1, 2})), true)
	f.Add(jp2File(newCoding(8, 8, 1, 8, 8, 8, 8).encode(), enumerated(18), defs(0, 0, 1, 1, 0, 2, 2, 0, 3, 3, 2, 0)), true)
	f.Fuzz(func(t *testing.T, b []byte, components bool) {
		opt := &Options{MaxPixels: 1 << 16, MaxMemory: 64 << 20, Components: components}
		start := time.Now()
		p, err := Decode(background, b, opt)
		if d := time.Since(start); d > 8*time.Second {
			t.Error("took", d)
		}
		if p == nil {
			if !known(err) {
				t.Fatalf("no picture: %v", err)
			}
			if !errors.Is(err, ErrTooLarge) || p != nil {
				return
			}
			opt.MaxShrink = 3
			if p, _ = Decode(background, b, opt); p == nil {
				return
			}
		}
		if n := p.Width * p.Height; n > 1<<16 || len(p.Pix) != n*p.Channels()*p.SampleBytes() {
			t.Fatalf("%+v: %d bytes", p.Config, len(p.Pix))
		}
		cfg, err := DecodeConfig(b, opt)
		if err != nil || p.Shrunk == 0 && (cfg.Width != p.Width || cfg.Height != p.Height) || cfg.Channels() != p.Channels() || cfg.Depth != p.Depth {
			t.Fatalf("config %+v, %v; the picture has %+v", cfg, err, p.Config)
		}
		top := 1<<p.Depth - 1
		for i := range min(p.Width, 50) {
			for c := range p.Channels() {
				if p.sample(i, 0, c) > top {
					t.Fatalf("sample %d of %d bits", p.sample(i, 0, c), p.Depth)
				}
			}
		}
		p.Image()
	})
}
