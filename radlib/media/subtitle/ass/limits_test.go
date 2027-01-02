package ass

import (
	"encoding/binary"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/sysfont"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// These are what a review found to get past the limits for scripts and fonts
// from strangers.

func repeat(n int, event string) []string {
	l := make([]string, n)
	for i := range l {
		l[i] = event
	}
	return l
}

const fullScreen = `{\an7\pos(0,0)\p1\bord0\shad0}m 0 0 l 640 0 640 360 0 360`

// Layers whose picture is there cost Render nothing, but they are all painted.
func TestLayersBounded(t *testing.T) {
	area := func(f Frame) (n int) {
		for _, l := range f.Layers {
			n += l.Mask.W * l.Mask.H
		}
		return n
	}
	v := testView
	for name, e := range map[string]string{
		"full":  strings.ReplaceAll(fullScreen, " 360", " 350"),
		"iclip": strings.Replace(strings.ReplaceAll(fullScreen, " 360", " 350"), `\p1`, `\p1\iclip(300,100,310,110)`, 1),
	} {
		s := testParse(t, testScript("", append(repeat(500, e), `{\an7\pos(0,0)\bord0\shad0}said`)...))
		r := testRenderer(t, Options{})
		for range 2 {
			f := r.Render(v, 0, s.Cues)
			if n := area(f); n > maxScreens*v.Width*v.Height || n < (maxScreens-1)*v.Width*v.Height {
				t.Errorf("%s: %d layers of %d pixels", name, len(f.Layers), n)
			}
			// What is small is still there.
			if l := f.Layers[len(f.Layers)-1]; name == "full" && l.Mask.H > v.Height/2 {
				t.Errorf("%s: the text is missing", name)
			}
		}
	}
	s := testParse(t, testScript("", repeat(40, strings.Repeat(`{\p1\bord0\shad0\1c&H1&}m 0 0 l 1 0 1 1 0 1{\1c&H2&}m 0 0 l 1 0 1 1 0 1`, 200))...))
	if n := len(testRenderer(t, Options{}).Render(v, 0, s.Cues).Layers); n != maxLayers {
		t.Errorf("%d layers, want %d", n, maxLayers)
	}
}

// Pictures that events on the screen have are in no cache after a while, and
// still take memory.
func TestShownMemory(t *testing.T) {
	events := make([]string, 300)
	for i := range events {
		events[i] = strings.Replace(fullScreen, "640 360", "640 36"+string(rune('0'+i%10)), 1)
		events[i] = strings.Replace(events[i], `\bord0`, `\blur`+strings.Repeat("1", 1+i/10%3)+`.`+string(rune('1'+i/30%9)), 1)
	}
	s := testParse(t, testScript("", events...))
	r := testRenderer(t, Options{MaxCache: 1 << 20})
	check := func() {
		t.Helper()
		size, used := 0, map[*bitmap]bool{}
		for _, d := range r.events {
			if len(d.holds) != len(d.layers) {
				t.Fatalf("%d pictures of %d layers", len(d.holds), len(d.layers))
			}
			for _, b := range d.holds {
				size += layerBytes
				if !used[b] {
					used[b] = true
					size += len(b.pix)
				}
			}
		}
		if size != r.held.size || size > r.held.max {
			t.Errorf("%d bytes are kept, counted as %d, of at most %d", size, r.held.size, r.held.max)
		}
	}
	r.Render(testView, 0, s.Cues)
	check()
	full := r.held.size
	if full < r.held.max/2 {
		t.Errorf("only %d bytes are kept", full)
	}
	n := len(r.events[s.Cues[299].ASS].layers)
	// Once there is room, the others show.
	r.Render(testView, 0, s.Cues[295:])
	check()
	if n != 0 || len(r.events[s.Cues[299].ASS].layers) == 0 {
		t.Error("the last event had room at first, or none in the end")
	}
	r.Render(testView, time.Hour, s.Cues)
	if check(); r.held.size != 0 || len(r.held.of) != 0 {
		t.Errorf("%d bytes are kept of nothing", r.held.size)
	}
}

// The pixels of letters on top of each other count each.
func TestOverlapCounts(t *testing.T) {
	s := testParse(t, testScript("", `{\an7\q2\pos(0,0)\fs200\bord0\shad0\fsp-148}`+strings.Repeat("M", 2000)))
	r := testRenderer(t, Options{MaxWork: -1})
	r.Render(testView, 0, s.Cues)
	e := r.bitmaps.l.Front().Value.(*cached[bitmapKey, *bitmap])
	if used := int64(r.opt.MaxWork) - r.work; used < 1000*int64(len(e.v.pix)) {
		t.Errorf("2000 letters of %d pixels count as %d", len(e.v.pix), used)
	}
}

// remake replaces tables of the test font.
func remake(t testing.TB, change map[string][]byte) []byte {
	b, err := os.ReadFile("testdata/sans.ttf")
	if err != nil {
		t.Fatal(err)
	}
	be := binary.BigEndian
	n := int(be.Uint16(b[4:]))
	out := append([]byte(nil), b[:12+16*n]...)
	for i := range n {
		e := 12 + 16*i
		d := b[be.Uint32(b[e+8:]):][:be.Uint32(b[e+12:])]
		if c, ok := change[string(b[e:e+4])]; ok {
			d = c
		}
		be.PutUint32(out[e+8:], uint32(len(out)))
		be.PutUint32(out[e+12:], uint32(len(d)))
		out = append(out, d...)
		for len(out)&3 != 0 {
			out = append(out, 0)
		}
	}
	return out
}

// costly is a font whose letters are each one triangle many times.
func costly(t testing.TB, parts int) []byte {
	be := binary.BigEndian
	sf, err := sfnt.Parse(remake(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	glyf := []byte{0, 1, 0, 0, 0, 0, 4, 0, 4, 0, 0, 2, 0, 0, 1, 1, 1, 0, 0, 4, 0, 0, 0, 0, 0, 0, 0, 4, 0, 0, 0, 0}
	first := len(glyf)
	glyf = append(glyf, 0xff, 0xff, 0, 0, 0, 0, 4, 0, 4, 0)
	for i := range parts {
		f := uint16(2)
		if i < parts-1 {
			f |= 0x20
		}
		glyf = be.AppendUint16(glyf, f)
		glyf = append(glyf, 0, 0, 0, 0) // glyph 0
	}
	// All but the first share their data.
	loca := be.AppendUint32(nil, 0)
	for i := range sf.NumGlyphs() {
		if v := uint32(first); i&1 == 0 {
			loca = be.AppendUint32(loca, v)
		} else {
			loca = be.AppendUint32(loca, uint32(len(glyf)))
		}
	}
	head := append([]byte(nil), sf.Table("head")...)
	be.PutUint16(head[50:], 1)
	maxp := append([]byte(nil), sf.Table("maxp")...)
	for i := 6; i < len(maxp); i++ {
		maxp[i] = 0xff
	}
	return remake(t, map[string][]byte{"glyf": glyf, "loca": loca, "head": head, "maxp": maxp})
}

// Once the work is spent, no more letters are read from the font, and those
// that fail aren't free.
func TestLettersCount(t *testing.T) {
	text := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	for _, parts := range []int{4000, 5000} {
		fonts := []subtitle.Font{{Data: costly(t, parts)}}
		r := New(&Options{Fonts: fonts, SystemFonts: []sysfont.Font{}, MaxWork: 1 << 24})
		s := testParse(t, testScript("", text))
		for i := range 5 {
			r.Render(testView, 0, s.Cues)
			if n := r.shapes.l.Len(); i == 0 && (n == 0 || n > 20) {
				t.Errorf("%d parts: %d letters are read", parts, n)
			}
		}
	}
}

// slowEmbolden is embolden without the care for many equal points.
func slowEmbolden(p []vec, h, sign float64) []vec {
	n := len(p)
	out := append([]vec(nil), p...)
	for i := range p {
		j, k := (i+n-1)%n, (i+1)%n
		for j != i && p[j] == p[i] {
			j = (j + n - 1) % n
		}
		for k != i && p[k] == p[i] {
			k = (k + 1) % n
		}
		if i == j || i == k {
			continue
		}
		// The same as for three points that differ.
		o := outline{pts: []vec{p[j], p[i], p[k]}, segs: []uint8{segLine, segLine, segLine | segEnd}}
		o.emboldenBy(h, sign)
		out[i] = o.pts[1]
	}
	return out
}

func TestEmboldenEqualPoints(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 2000 {
		var o outline
		for range 3 + rnd.IntN(8) {
			p := vec{rnd.Int32N(3) * 640, rnd.Int32N(3) * 640}
			o.pts = append(o.pts, p)
			for rnd.IntN(3) == 0 {
				o.pts = append(o.pts, p)
			}
		}
		for range o.pts {
			o.segs = append(o.segs, segLine)
		}
		o.closeContour()
		want := slowEmbolden(o.pts, 100, 1)
		in := append([]vec(nil), o.pts...)
		o.emboldenBy(100, 1)
		for i, p := range o.pts {
			if p != want[i] {
				t.Fatalf("%v: point %d is %v, want %v", in, i, p, want[i])
			}
		}
	}
	// This takes minutes if each point looks for its neighbours.
	o := outline{pts: make([]vec, 300_000)}
	o.pts[0], o.pts[1] = vec{640, 0}, vec{640, 640}
	for range o.pts {
		o.segs = append(o.segs, segLine)
	}
	o.closeContour()
	o.embolden(64)
}

// Names too long to ask for aren't kept, and no more than some are.
func TestFontNamesBounded(t *testing.T) {
	be := binary.BigEndian
	table := func(n int, name string) []byte {
		b := be.AppendUint16(nil, 0)
		b = be.AppendUint16(b, uint16(n))
		b = be.AppendUint16(b, uint16(6+12*n))
		for i := range n {
			for _, v := range []int{3, 1, 0x409, 1 + 3*(i&1), 2 * len(name), 0} {
				b = be.AppendUint16(b, uint16(v))
			}
		}
		for _, c := range name {
			b = be.AppendUint16(b, uint16(c))
		}
		return b
	}
	for _, c := range []struct{ n, length, want int }{{4, 200, 4}, {4000, 200, maxFontNames}, {1000, 20000, 2}} {
		sf, err := sfnt.Parse(remake(t, map[string][]byte{"name": table(c.n, strings.Repeat("A", c.length))}))
		if err != nil {
			t.Fatal(err)
		}
		o := newOwnFont(sf)
		size := len(o.ps)
		for _, n := range append(o.families, o.full...) {
			size += len(n)
		}
		if n := len(o.families) + len(o.full); n != c.want || size > maxFontNames*c.length || c.length > maxFamily && size > 0 {
			t.Errorf("%d names of %d letters: %d are kept, %d bytes", c.n, c.length, n, size)
		}
	}
}

// A border that gets too large counts for what was made of it, and the points
// of an outline for each letter of it.
func TestBordersCount(t *testing.T) {
	o := &shapeOutline{}
	for i := range int32(40_000) {
		o.o.pts = append(o.o.pts, vec{i * 8, (i & 1) * 20_000})
		o.o.segs = append(o.o.segs, segLine)
	}
	o.o.closeContour()
	o.measure()
	r := testRenderer(t, Options{})
	r.work = 1 << 40
	b := r.border(o, 1<<16, 1<<16, 0, 0)
	if used := 1<<40 - r.work; len(b.o.pts) != 0 || used < 64*maxStroke {
		t.Errorf("a border of %d points counts as %d", len(b.o.pts), used)
	}
	// With little work left, it is given up soon and tried again.
	r.work = 1 << 20
	n := r.shapes.l.Len()
	if r.border(o, 1<<15, 1<<15, 0, 0); !r.short || r.shapes.l.Len() != n || r.work < -1<<20 {
		t.Errorf("short %v, %d shapes, %d left", r.short, r.shapes.l.Len()-n, r.work)
	}
	r.work = 1 << 18
	for i := 0; r.walk(o); i++ {
		if i > 2 {
			t.Fatal("going over an outline is free")
		}
	}
}

// These products don't fit in 32 bits.
func TestSpendLarge(t *testing.T) {
	r := testRenderer(t, Options{})
	r.work = 1 << 29
	if r.spend(1<<13, 1<<13, 64) || r.spend(1<<16, 1<<16, 1) || r.work != 1<<29 {
		t.Errorf("%d is left", r.work)
	}
}
