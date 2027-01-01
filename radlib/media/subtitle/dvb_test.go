package subtitle_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mpegts"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// What follows writes DVB subtitles as ETSI EN 300 743 has them, with every
// form of code.

// dvbSeg is a segment of page 1 unless another is given.
func dvbSeg(typ byte, page int, data ...[]byte) []byte {
	body := bytes.Join(data, nil)
	return bytes.Join([][]byte{{0x0f, typ}, u16(page), u16(len(body)), body}, nil)
}

const (
	stateNormal = 0
	stateAnew   = 1 // acquisition point
	stateMode   = 2 // mode change
)

func dvbPCS(page, timeout, state int, places ...[3]int) []byte { // region, x, y
	b := []byte{byte(timeout), byte(state << 2)}
	for _, p := range places {
		b = append(b, byte(p[0]), 0xff)
		b = append(append(b, u16(p[1])...), u16(p[2])...)
	}
	return dvbSeg(0x10, page, b)
}

type dvbPlace struct{ id, x, y int }

type dvbRegion struct {
	id, version int
	fill        bool
	w, h, depth int // depth: 2, 4 or 8
	clut, bg    int
	objects     []dvbPlace
}

func dvbRCS(page int, r dvbRegion) []byte {
	depth := map[int]byte{2: 1, 4: 2, 8: 3}[r.depth]
	flags := byte(r.version << 4)
	if r.fill {
		flags |= 8
	}
	b := []byte{byte(r.id), flags | 7}
	b = append(append(b, u16(r.w)...), u16(r.h)...)
	b = append(b, depth<<5|depth<<2, byte(r.clut))
	switch r.depth {
	case 8:
		b = append(b, byte(r.bg), 0)
	case 4:
		b = append(b, 0, byte(r.bg<<4))
	default:
		b = append(b, 0, byte(r.bg<<2))
	}
	for _, o := range r.objects {
		b = append(b, u16(o.id)...)
		b = append(b, u16(o.x)...)
		b = append(b, u16(0xf000|o.y)...)
	}
	return dvbSeg(0x11, page, b)
}

// dvbEntry is a color of a table: flags 0x80, 0x40, 0x20 for the tables of 4,
// 16 and 256 colors.
type dvbEntry struct {
	id, flags    int
	y, cr, cb, t byte
}

func dvbCDS(page, id int, full bool, entries ...dvbEntry) []byte {
	b := []byte{byte(id), 0x0f}
	for _, e := range entries {
		if full {
			b = append(b, byte(e.id), byte(e.flags)|0x1f, e.y, e.cr, e.cb, e.t)
			continue
		}
		v := uint16(e.y>>2)<<10 | uint16(e.cr>>4)<<6 | uint16(e.cb>>4)<<2 | uint16(e.t>>6)
		b = append(b, byte(e.id), byte(e.flags)|0x1e, byte(v>>8), byte(v))
	}
	return dvbSeg(0x12, page, b)
}

type bitWriter struct {
	b []byte
	n int
}

func (w *bitWriter) put(bits, v int) {
	for i := bits - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[len(w.b)-1] |= byte(v>>i&1) << (7 - w.n%8)
		w.n++
	}
}

// code writes up to n pixels of color c in one of the forms of a string of
// the given bits, and returns how many.
func (w *bitWriter) code(bits int, c byte, n int, pick *rand.Rand) int {
	type form struct {
		low, high int
		zero      bool // only for color 0
		put       func(k int)
	}
	var forms []form
	switch bits {
	case 2:
		forms = []form{
			{1, 1, false, func(int) { w.put(2, int(c)) }},
			{1, 1, true, func(int) { w.put(4, 1) }},
			{2, 2, true, func(int) { w.put(6, 1) }},
			{3, 10, false, func(k int) { w.put(3, 1); w.put(3, k-3); w.put(2, int(c)) }},
			{12, 27, false, func(k int) { w.put(6, 2); w.put(4, k-12); w.put(2, int(c)) }},
			{29, 284, false, func(k int) { w.put(6, 3); w.put(8, k-29); w.put(2, int(c)) }},
		}
	case 4:
		forms = []form{
			{1, 1, false, func(int) { w.put(4, int(c)) }},
			{3, 9, true, func(k int) { w.put(5, 0); w.put(3, k-2) }},
			{1, 1, true, func(int) { w.put(8, 0b1100) }},
			{2, 2, true, func(int) { w.put(8, 0b1101) }},
			{4, 7, false, func(k int) { w.put(6, 0b10); w.put(2, k-4); w.put(4, int(c)) }},
			{9, 24, false, func(k int) { w.put(8, 0b1110); w.put(4, k-9); w.put(4, int(c)) }},
			{25, 280, false, func(k int) { w.put(8, 0b1111); w.put(8, k-25); w.put(4, int(c)) }},
		}
	default:
		forms = []form{
			{1, 1, false, func(int) { w.put(8, int(c)) }},
			{1, 127, true, func(k int) { w.put(9, 0); w.put(7, k) }},
			{3, 127, false, func(k int) { w.put(8, 0); w.put(1, 1); w.put(7, k); w.put(8, int(c)) }},
		}
	}
	var fit []form
	for _, f := range forms {
		// Color 0 has no code of its own for one pixel.
		if f.low <= n && (!f.zero || c == 0) && !(c == 0 && f.low == 1 && f.high == 1 && !f.zero) {
			fit = append(fit, f)
		}
	}
	f := fit[pick.IntN(len(fit))]
	k := min(n, f.high)
	f.put(k)
	return k
}

// dvbField writes the lines of one field.
func dvbField(bits, w int, lines [][]byte, pick *rand.Rand) []byte {
	var out []byte
	for _, line := range lines {
		s := &bitWriter{}
		for x := 0; x < w; {
			n := 1
			for x+n < w && line[x+n] == line[x] {
				n++
			}
			x += s.code(bits, line[x], n, pick)
		}
		switch bits { // the end of the string
		case 2:
			s.put(6, 0)
		case 4:
			s.put(8, 0)
		default:
			s.put(16, 0)
		}
		out = append(out, map[int]byte{2: 0x10, 4: 0x11, 8: 0x12}[bits])
		out = append(append(out, s.b...), 0xf0)
	}
	return out
}

// dvbODS writes an object of w x h pixels in two fields. maps are map tables
// to put before the top field.
func dvbODS(page, id, bits, w int, pix []byte, keep bool, pick *rand.Rand, maps ...byte) []byte {
	var fields [2][][]byte
	for y := 0; y*w < len(pix); y++ {
		fields[y%2] = append(fields[y%2], pix[y*w:][:w])
	}
	top := append(append([]byte(nil), maps...), dvbField(bits, w, fields[0], pick)...)
	bottom := dvbField(bits, w, fields[1], pick)
	flags := byte(1)
	if keep {
		flags |= 2
	}
	stuffing := []byte(nil)
	if (len(top)+len(bottom))%2 == 0 {
		stuffing = []byte{0}
	}
	return dvbSeg(0x13, page, u16(id), []byte{flags}, u16(len(top)), u16(len(bottom)), top, bottom, stuffing)
}

// noise returns pixels of colors 0 to colors-1 in runs of all lengths.
func noise(w, h, colors int, pick *rand.Rand) []byte {
	pix := make([]byte, w*h)
	for y := range h {
		line := pix[y*w:][:w]
		for x := 0; x < w; {
			n := 1 + pick.IntN([]int{2, 4, 12, 30, 300}[pick.IntN(5)])
			c := byte(pick.IntN(colors))
			if pick.IntN(3) == 0 {
				c = 0
			}
			for ; n > 0 && x < w; n, x = n-1, x+1 {
				line[x] = c
			}
		}
	}
	return pix
}

// colorsOf gives the first n entries of the table of a depth colors of their
// own.
func colorsOf(depth, n int) (out []dvbEntry) {
	flags := map[int]int{2: 0x80, 4: 0x40, 8: 0x20}[depth]
	for i := range n {
		out = append(out, dvbEntry{i, flags, byte(40 + i*53%190), byte(60 + i*97%130), byte(60 + i*151%130), byte(i * 37 % 200)})
	}
	return out
}

func dvbTrack(page, ancillary int) media.Track {
	setup := append(append(u16(page), u16(ancillary)...), 0x10)
	return media.Track{Kind: media.KindSubtitle, Codec: media.CodecDVBSub, CodecPrivate: setup, Timescale: 1000}
}

func dvbDecoder(t testing.TB) *subtitle.PictureDecoder {
	t.Helper()
	d, err := subtitle.NewPictureDecoder(dvbTrack(1, 2))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func decode(t *testing.T, d *subtitle.PictureDecoder, at int64, segments ...[]byte) []subtitle.Screen {
	t.Helper()
	s, err := d.Decode(media.Packet{PTS: at, Data: bytes.Join(segments, nil)})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// one decodes a packet that makes one Screen of one picture.
func one(t *testing.T, d *subtitle.PictureDecoder, segments ...[]byte) subtitle.Picture {
	t.Helper()
	s := decode(t, d, 0, segments...)
	if len(s) != 1 || len(s[0].Pictures) != 1 {
		t.Fatalf("screens %+v", s)
	}
	return s[0].Pictures[0]
}

// The files are made by ffmpeg from test.sup (testdata/gen.sh).
func TestDVBFiles(t *testing.T) {
	for _, name := range []string{"dvb.ts", "dvb.mkv"} {
		t.Run(name, func(t *testing.T) {
			track, got := screens(t, name)
			if track.Codec != media.CodecDVBSub || len(track.CodecPrivate) != 5 {
				t.Errorf("track %+v", track)
			}
			if len(got) != 4 {
				t.Fatalf("%d screens: %+v", len(got), got)
			}
			first := got[0].Start
			for i, want := range []string{"40,180 100x40", "", "40,180 100x40 200,20 80x30", ""} {
				s := got[i]
				if d := describe(t, s); d != want || s.Width != 320 || s.Height != 240 {
					t.Errorf("screen %d: %q in %dx%d, want %q", i, d, s.Width, s.Height, want)
				}
				if at := s.Start - first; at != time.Duration(i)*time.Second {
					t.Errorf("screen %d at %v", i, at)
				}
				if s.End != s.Start+30*time.Second {
					t.Errorf("screen %d ends %v after its start", i, s.End-s.Start)
				}
			}
			shaped(t, got[0].Pictures[0], 0, 0)
		})
	}
}

func near(a, b color.NRGBA, by int) bool {
	d := func(x, y uint8) bool { return int(x)-int(y) <= by && int(y)-int(x) <= by }
	return a.A == 0 && b.A == 0 || d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B) && d(a.A, b.A)
}

// Every form of code of every depth draws what it says, in both fields.
func TestDVBPixels(t *testing.T) {
	pick := rand.New(rand.NewPCG(1, 2))
	for _, depth := range []int{2, 4, 8} {
		for range 20 {
			w, h := 1+pick.IntN(700), 2+pick.IntN(40)
			colors := 1 << depth
			pix := noise(w, h, colors, pick)
			entries := colorsOf(depth, colors)
			d := dvbDecoder(t)
			p := one(t, d,
				dvbPCS(1, 5, stateMode, [3]int{3, 10, 20}),
				dvbRCS(1, dvbRegion{id: 3, w: w, h: h, depth: depth, clut: 7, objects: []dvbPlace{{9, 0, 0}}}),
				dvbCDS(1, 7, true, entries...),
				dvbODS(1, 9, depth, w, pix, false, pick),
				dvbSeg(0x80, 1))
			if p.X != 10 || p.Y != 20 || p.Image.Bounds().Dx() != w || p.Image.Bounds().Dy() != h {
				t.Fatalf("picture at %d,%d of %v", p.X, p.Y, p.Image.Bounds())
			}
			// The same entry is the same color everywhere.
			var table [256]color.NRGBA
			var known [256]bool
			for i, v := range pix {
				c := p.Image.NRGBAAt(i%w, i/w)
				if !known[v] {
					table[v], known[v] = c, true
					if c.A != 255-entries[v].t {
						t.Fatalf("depth %d: entry %d has alpha %d, want %d", depth, v, c.A, 255-entries[v].t)
					}
				}
				if c != table[v] {
					t.Fatalf("depth %d, %dx%d: pixel %d,%d of entry %d is %v, want %v", depth, w, h, i%w, i/w, v, c, table[v])
				}
			}
		}
	}
}

// Codes of fewer bits than a region's go through a map table, and of more
// bits are reduced (clauses 9 and 10).
func TestDVBDepths(t *testing.T) {
	grey := func(v byte, id, flags int) dvbEntry { return dvbEntry{id, flags, v, 128, 128, 0} }
	var all []dvbEntry
	for i := range 256 {
		all = append(all, grey(byte(16+i*219/255), i, 0x20))
		if i < 16 {
			all = append(all, grey(byte(16+i*14), i, 0x40))
		}
		if i < 4 {
			all = append(all, grey(byte(16+i*70), i, 0x80))
		}
	}
	for _, c := range []struct {
		name        string
		region, obj int
		code        byte
		maps        []byte
		want        int // the entry of the region's table
	}{
		{"2 in 4", 4, 2, 1, nil, 7},
		{"2 in 8", 8, 2, 2, nil, 0x88},
		{"4 in 8", 8, 4, 5, nil, 0x55},
		{"2 in 4, own map", 4, 2, 1, []byte{0x20, 0x0c, 0x00}, 12},
		{"2 in 8, own map", 8, 2, 3, []byte{0x21, 1, 2, 3, 200}, 200},
		{"4 in 8, own map", 8, 4, 1, []byte{0x22, 0, 99, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, 99},
		{"8 in 4", 4, 8, 0xa7, nil, 10},
		{"8 in 2", 2, 8, 0x90, nil, 3},
		{"8 in 2, dark", 2, 8, 0x80, nil, 2},
		{"4 in 2", 2, 4, 0x3, nil, 1},
		{"4 in 2, dark", 2, 4, 0x8, nil, 2},
	} {
		pick := rand.New(rand.NewPCG(3, 4))
		d := dvbDecoder(t)
		draw := func(obj int, pix []byte, maps ...byte) color.NRGBA {
			p := one(t, d,
				dvbPCS(1, 5, stateMode, [3]int{0, 0, 0}),
				dvbRCS(1, dvbRegion{w: 4, h: 2, depth: c.region, objects: []dvbPlace{{0, 0, 0}}}),
				dvbCDS(1, 0, true, all...),
				dvbODS(1, 0, obj, 4, pix, false, pick, maps...))
			return p.Image.NRGBAAt(2, 1)
		}
		got := draw(c.obj, bytes.Repeat([]byte{c.code}, 8), c.maps...)
		want := draw(c.region, bytes.Repeat([]byte{byte(c.want)}, 8))
		if got != want {
			t.Errorf("%s: %v, want entry %d, %v", c.name, got, c.want, want)
		}
	}
}

// The tables that a stream does not set are those of clause 10.
func TestDVBDefaultColors(t *testing.T) {
	want := map[int]map[byte]color.NRGBA{
		2: {0: {}, 1: {255, 255, 255, 255}, 2: {0, 0, 0, 255}, 3: {127, 127, 127, 255}},
		4: {0: {}, 1: {255, 0, 0, 255}, 6: {0, 255, 255, 255}, 7: {255, 255, 255, 255}, 8: {0, 0, 0, 255}, 10: {0, 127, 0, 255}},
		8: {0: {}, 1: {255, 0, 0, 64}, 0x17: {255, 85, 85, 255}, 0x70: {170, 170, 170, 255}, 0x08: {0, 0, 0, 128},
			0x80: {127, 127, 127, 255}, 0xf7: {255, 255, 255, 255}, 0x88: {0, 0, 0, 255}, 0x99: {128, 0, 0, 255}},
	}
	pick := rand.New(rand.NewPCG(5, 6))
	for depth, colors := range want {
		for v, c := range colors {
			got := decode(t, dvbDecoder(t), 0,
				dvbPCS(1, 5, stateMode, [3]int{0, 0, 0}),
				dvbRCS(1, dvbRegion{w: 4, h: 2, depth: depth, objects: []dvbPlace{{0, 0, 0}}}),
				dvbODS(1, 0, depth, 4, bytes.Repeat([]byte{v}, 8), false, pick))
			if c.A == 0 {
				// A region that shows nothing is left out.
				if len(got) != 1 || len(got[0].Pictures) != 0 {
					t.Errorf("depth %d: entry %d: %+v", depth, v, got)
				}
				continue
			}
			if p := got[0].Pictures[0].Image.NRGBAAt(0, 0); p != c {
				t.Errorf("depth %d: entry %#x is %v, want %v", depth, v, p, c)
			}
		}
	}
}

// A table's entries with their upper bits only, and a Y of 0.
func TestDVBShortEntries(t *testing.T) {
	d := dvbDecoder(t)
	page := [][]byte{
		dvbPCS(1, 5, stateMode, [3]int{0, 0, 0}),
		dvbRCS(1, dvbRegion{w: 2, h: 2, depth: 4, bg: 5, fill: true}),
		dvbCDS(1, 0, false, dvbEntry{5, 0x40, 236, 240, 80, 64}),
	}
	c := one(t, d, page...).Image.NRGBAAt(0, 0)
	if !near(c, color.NRGBA{255, 184, 159, 191}, 2) {
		t.Errorf("the color is %v", c)
	}
	s := decode(t, d, 1, dvbCDS(1, 0, true, dvbEntry{5, 0x40, 0, 200, 200, 0}))
	if len(s) != 1 || len(s[0].Pictures) != 0 {
		t.Errorf("Y of 0 is not transparent: %+v", s)
	}
}

// Color 1 of an object with the flag leaves what is there; a display can
// have a window.
func TestDVBKeepAndWindow(t *testing.T) {
	pick := rand.New(rand.NewPCG(7, 8))
	d := dvbDecoder(t)
	dds := dvbSeg(0x14, 1, []byte{0x08}, u16(1919), u16(1079), u16(100), u16(1699), u16(200), u16(999))
	pix := []byte{1, 2, 1, 2, 1, 2, 1, 2}
	s := decode(t, d, 2000, dds,
		dvbPCS(1, 7, stateMode, [3]int{0, 5, 6}),
		dvbRCS(1, dvbRegion{w: 4, h: 2, depth: 4, bg: 3, fill: true, objects: []dvbPlace{{4, 0, 0}}}),
		dvbCDS(1, 0, true, colorsOf(4, 16)...),
		dvbODS(1, 4, 4, 4, pix, true, pick),
		dvbSeg(0x80, 1))
	if len(s) != 1 || s[0].Width != 1920 || s[0].Height != 1080 || s[0].Start != 2*time.Second || s[0].End != 9*time.Second {
		t.Fatalf("screen %+v", s)
	}
	p := s[0].Pictures[0]
	if p.X != 105 || p.Y != 206 {
		t.Errorf("picture at %d,%d", p.X, p.Y)
	}
	if p.Image.NRGBAAt(0, 0) == p.Image.NRGBAAt(1, 0) || p.Image.NRGBAAt(0, 0) != p.Image.NRGBAAt(2, 0) {
		t.Error("the background does not show through")
	}
}

// A page is updated by what changes; a mode change forgets it all; other
// services and what comes before the first page are left alone.
func TestDVBUpdates(t *testing.T) {
	pick := rand.New(rand.NewPCG(9, 10))
	region := dvbRegion{w: 8, h: 2, depth: 4, bg: 1, fill: true, objects: []dvbPlace{{1, 0, 0}, {2, 4, 0}}}
	obj := func(page, id int, c byte) []byte {
		return dvbODS(page, id, 4, 4, bytes.Repeat([]byte{c}, 8), false, pick)
	}
	colors := colorsOf(4, 16)
	d := dvbDecoder(t)
	// A stream joined between two acquisition points.
	if s := decode(t, d, 0, obj(1, 1, 2), dvbSeg(0x80, 1)); len(s) != 0 {
		t.Fatalf("screens before a page: %+v", s)
	}
	// The object of the shared page, and another service's.
	page := one(t, d, dvbPCS(1, 5, stateMode, [3]int{0, 0, 0}), dvbRCS(1, region), obj(1, 1, 2),
		dvbPCS(3, 5, stateMode), obj(3, 1, 9), dvbSeg(0x80, 3),
		// A page composition in the shared page is not one.
		dvbPCS(2, 5, stateMode),
		dvbCDS(2, 0, true, colors...), obj(2, 2, 3), dvbSeg(0x80, 2))
	show := func(p subtitle.Picture) [2]color.NRGBA {
		return [2]color.NRGBA{p.Image.NRGBAAt(0, 0), p.Image.NRGBAAt(4, 0)}
	}
	first := show(page)
	if first[0] == first[1] {
		t.Fatalf("both objects are %v", first[0])
	}
	// The same region again, with the same version: nothing is drawn over.
	again := show(one(t, d, dvbPCS(1, 5, stateNormal, [3]int{0, 0, 0}), dvbRCS(1, region)))
	if again != first {
		t.Errorf("an unchanged region has changed: %v, was %v", again, first)
	}
	// A new version with the fill flag empties it.
	region.version, region.objects = 1, region.objects[:1]
	s := show(one(t, d, dvbRCS(1, region), obj(1, 1, 3)))
	if s[0] != first[1] || s[1] == first[1] {
		t.Errorf("after an update %v, was %v", s, first)
	}
	// An empty page clears the screen.
	if got := decode(t, d, 1, dvbPCS(1, 5, stateNormal), dvbSeg(0x80, 1)); len(got) != 1 || len(got[0].Pictures) != 0 {
		t.Errorf("an empty page: %+v", got)
	}
	// After a mode change the old region is gone.
	if got := decode(t, d, 2, dvbPCS(1, 5, stateMode, [3]int{0, 0, 0})); len(got) != 1 || len(got[0].Pictures) != 0 {
		t.Errorf("a region outlived its epoch: %+v", got)
	}
	d.Reset()
	if got := decode(t, d, 3, dvbCDS(1, 0, true, colors...)); len(got) != 0 {
		t.Errorf("screens after Reset: %+v", got)
	}
}

// progressive writes an object of the kind that version 1.6.1 added.
func progressive(id, w int, pix []byte, filter func(y int) byte) []byte {
	var raw []byte
	above := make([]byte, w)
	for y := 0; y*w < len(pix); y++ {
		line, f := pix[y*w:][:w], filter(y)
		raw = append(raw, f)
		var left, corner int
		for x, v := range line {
			up := int(above[x])
			guess := [5]int{0, left, up, (left + up) / 2, 0}[f]
			if f == 4 {
				p := left + up - corner
				a, b, c := max(p-left, left-p), max(p-up, up-p), max(p-corner, corner-p)
				switch {
				case a <= b && a <= c:
					guess = left
				case b <= c:
					guess = up
				default:
					guess = corner
				}
			}
			raw = append(raw, v-byte(guess))
			left, corner = int(v), up
		}
		above = line
	}
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(raw)
	zw.Close()
	h := len(pix) / w
	return dvbSeg(0x13, 1, u16(id), []byte{2 << 2}, u16(w), u16(h), u16(z.Len()), z.Bytes())
}

func TestDVBProgressive(t *testing.T) {
	pick := rand.New(rand.NewPCG(11, 12))
	const w, h = 60, 25
	pix := noise(w, h, 256, pick)
	region := dvbRegion{w: w, h: h, depth: 8, objects: []dvbPlace{{1, 0, 0}}}
	page := [][]byte{dvbPCS(1, 5, stateMode, [3]int{0, 0, 0}), dvbRCS(1, region), dvbCDS(1, 0, true, colorsOf(8, 256)...)}
	want := one(t, dvbDecoder(t), append(page, dvbODS(1, 1, 8, w, pix, false, pick))...)
	got := one(t, dvbDecoder(t), append(page, progressive(1, w, pix, func(y int) byte { return byte(y % 5) }))...)
	if !bytes.Equal(got.Image.Pix, want.Image.Pix) {
		t.Error("a compressed bitmap differs from the same one in runs")
	}
}

// A PES packet's two bytes before the segments and its end marker are taken.
func TestDVBPES(t *testing.T) {
	data := append([]byte{0x20, 0}, dvbPCS(1, 0, stateMode)...)
	s := decode(t, dvbDecoder(t), 0, append(data, 0xff, 0xff))
	if len(s) != 1 || s[0].End != 0 || s[0].Width != 720 || s[0].Height != 576 {
		t.Errorf("screens %+v", s)
	}
}

func TestDVBDamaged(t *testing.T) {
	page := dvbPCS(1, 5, stateMode, [3]int{0, 0, 0})
	region := func(w, h int) []byte { return dvbRCS(1, dvbRegion{w: w, h: h, depth: 4}) }
	var regions [][]byte
	for i := range 4 {
		regions = append(regions, dvbRCS(1, dvbRegion{id: i, w: 4096, h: 2304, depth: 4}))
	}
	var refs []dvbPlace
	for range 5000 {
		refs = append(refs, dvbPlace{1, 0, 0})
	}
	// A region filled again and again.
	var fills []byte
	for i := range 10 {
		fills = append(fills, dvbRCS(1, dvbRegion{w: 4096, h: 2304, depth: 4, fill: true, version: i % 2})...)
	}
	// Screen after Screen of a large region.
	var shows []byte
	for range 3 {
		shows = append(append(shows, dvbPCS(1, 5, stateNormal, [3]int{0, 0, 0})...), dvbSeg(0x80, 1)...)
	}
	for _, c := range []struct {
		name string
		data []byte
		want error
	}{
		{"cut short", page[:len(page)-1], subtitle.ErrFormat},
		{"short header", page[:3], subtitle.ErrFormat},
		{"not a segment", append(page, 1, 2), subtitle.ErrFormat},
		{"region too wide", region(5000, 2), subtitle.ErrFormat},
		{"empty region", region(0, 2), subtitle.ErrFormat},
		{"regions too large", bytes.Join(regions, nil), subtitle.ErrTooLarge},
		{"too many objects", dvbRCS(1, dvbRegion{w: 4, h: 4, depth: 4, objects: refs}), subtitle.ErrTooLarge},
		{"too much filling", fills, subtitle.ErrTooLarge},
		{"too much drawing", bytes.Join([][]byte{page, region(4096, 2304), shows}, nil), subtitle.ErrTooLarge},
		{"bad display", dvbSeg(0x14, 1, []byte{0}, u16(65535), u16(2)), subtitle.ErrFormat},
		{"bad page", dvbSeg(0x10, 1, []byte{1, 0, 0}), subtitle.ErrFormat},
		{"bad color", dvbSeg(0x12, 1, []byte{0, 0, 1, 1, 2}), subtitle.ErrFormat},
	} {
		_, err := dvbDecoder(t).Decode(media.Packet{Data: c.data})
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	// A bomb of a bitmap.
	bomb := dvbDecoder(t)
	data := bytes.Join([][]byte{page, dvbRCS(1, dvbRegion{w: 4, h: 4, depth: 8, objects: []dvbPlace{{1, 0, 0}}})}, nil)
	big := progressive(1, 4000, make([]byte, 4000*2000), func(int) byte { return 0 })
	for range 8 {
		data = append(data, big...)
	}
	if _, err := bomb.Decode(media.Packet{Data: data}); !errors.Is(err, subtitle.ErrTooLarge) {
		t.Errorf("bitmaps over and over: %v", err)
	}
}

// dvbSample is a page with an object in it, for the fuzzer and for ffmpeg.
func dvbSample(depth, w, h int, pick *rand.Rand) []byte {
	return bytes.Join([][]byte{
		dvbSeg(0x14, 1, []byte{0}, u16(719), u16(575)),
		dvbPCS(1, 10, stateMode, [3]int{1, 100, 200}),
		// The object is a pixel narrower than the region: ffmpeg 6.1
		// loses the end of a string of 8 bits that fills a line.
		dvbRCS(1, dvbRegion{id: 1, fill: true, w: w + 1, h: h, depth: depth, bg: 1, objects: []dvbPlace{{2, 0, 0}}}),
		dvbCDS(1, 0, true, colorsOf(depth, 1<<depth)...),
		dvbODS(1, 2, depth, w, noise(w, h, 1<<depth, pick), false, pick),
		dvbSeg(0x80, 1),
	}, nil)
}

// ffmpeg's decoder makes the same pictures of what the test encoder writes,
// so each is a check of the other.
func TestDVBAgainstFFmpeg(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	pick := rand.New(rand.NewPCG(15, 16))
	for _, depth := range []int{2, 4, 8} {
		for i := range 6 {
			data := dvbSample(depth, 1+pick.IntN(500), 2+pick.IntN(60), pick)
			if i%2 == 1 { // and with the default colors
				cds := bytes.Index(data, []byte{0x0f, 0x12, 0, 1})
				data = append(data[:cds:cds], data[cds+6+int(binary.BigEndian.Uint16(data[cds+4:])):]...)
			}
			name := filepath.Join(t.TempDir(), "dvb.mkv")
			var file bytes.Buffer
			w := matroska.NewWriter(&file)
			id, err := w.AddTrack(dvbTrack(1, 1))
			if err != nil {
				t.Fatal(err)
			}
			if err := w.WritePacket(media.Packet{Track: id, Key: true, Duration: 1000, Data: data}); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(name, file.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
			theirs, err := exec.Command(ffmpeg, "-v", "error", "-compute_clut", "0", "-canvas_size", "720x576", "-i", name,
				"-filter_complex", "[0:s]format=rgba", "-fps_mode", "passthrough", "-f", "rawvideo", "-").Output()
			if err != nil { // too old, or built without the decoder
				t.Skipf("ffmpeg: %v", err)
			}
			d, err := subtitle.NewPictureDecoder(dvbTrack(1, 1))
			if err != nil {
				t.Fatal(err)
			}
			p := one(t, d, data)
			canvas := image.NewNRGBA(image.Rect(0, 0, 720, 576))
			draw.Draw(canvas, p.Image.Rect.Add(image.Pt(p.X, p.Y)), p.Image, image.Point{}, draw.Src)
			// The first frame that is not empty.
			for len(theirs) > len(canvas.Pix) && bytes.Count(theirs[:len(canvas.Pix)], []byte{0}) == len(canvas.Pix) {
				theirs = theirs[len(canvas.Pix):]
			}
			if len(theirs) < len(canvas.Pix) {
				t.Fatalf("ffmpeg gave %d bytes", len(theirs))
			}
			theirs = theirs[:len(canvas.Pix)]
			other := &image.NRGBA{Pix: theirs, Stride: canvas.Stride, Rect: canvas.Rect}
			wrong := 0
			for y := range 576 {
				for x := range 720 {
					// ffmpeg rounds the colors otherwise.
					if !near(canvas.NRGBAAt(x, y), other.NRGBAAt(x, y), 2) {
						if wrong == 0 {
							t.Errorf("depth %d, sample %d: at %d,%d %v, ffmpeg %v", depth, i, x, y, canvas.NRGBAAt(x, y), other.NRGBAAt(x, y))
						}
						wrong++
					}
				}
			}
			if wrong > 0 {
				t.Errorf("depth %d, sample %d: %d pixels differ", depth, i, wrong)
			}
		}
	}
}

// A transport stream with two services in one stream has a track for each,
// and both get its packets.
func TestDVBServices(t *testing.T) {
	data, err := os.ReadFile("testdata/dvb.ts")
	if err != nil {
		t.Fatal(err)
	}
	r, err := mpegts.NewReader(bytes.NewReader(twoServices(t, data)))
	if err != nil {
		t.Fatal(err)
	}
	tr := r.Tracks()
	if len(tr) != 2 || tr[0].ID != 256 || tr[1].ID != 256|1<<16 || tr[0].Language != "eng" || tr[1].Language != "fre" {
		t.Fatalf("tracks %+v", tr)
	}
	if !bytes.Equal(tr[0].CodecPrivate, []byte{0, 1, 0, 1, 0x10}) || !bytes.Equal(tr[1].CodecPrivate, []byte{0, 2, 0, 9, 0x20}) {
		t.Fatalf("setups %x %x", tr[0].CodecPrivate, tr[1].CodecPrivate)
	}
	var got [2][]media.Packet
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got[p.Track>>16] = append(got[p.Track>>16], p)
	}
	if len(got[0]) != 4 || len(got[1]) != 4 || got[0][0].Data[0] != 0x0f || !bytes.Equal(got[0][2].Data, got[1][2].Data) {
		t.Fatalf("%d and %d packets", len(got[0]), len(got[1]))
	}
	// The second service's page is not in the file.
	d, err := subtitle.NewPictureDecoder(tr[1])
	if err != nil {
		t.Fatal(err)
	}
	if s, err := d.Decode(got[1][0]); err != nil || len(s) != 0 {
		t.Errorf("screens of the other page: %+v, %v", s, err)
	}
	for _, id := range []int{tr[0].ID, tr[1].ID} {
		if err := r.Seek(id, 2500*time.Millisecond); err != nil {
			t.Fatal(err)
		}
		p, err := r.ReadPacket()
		if err != nil || p.Track != id || p.PTS != got[0][2].PTS {
			t.Errorf("after a seek by track %d: %+v, %v", id, p, err)
		}
	}
	if err := r.Seek(256|2<<16, 0); err == nil {
		t.Error("a seek by a track that is not there")
	}
}

// twoServices rewrites the program map of a stream with one DVB service so
// that it lists two.
func twoServices(t *testing.T, data []byte) []byte {
	t.Helper()
	out := bytes.Clone(data)
	found := false
	for at := 0; at+188 <= len(out); at += 188 {
		p := out[at : at+188]
		// The descriptor: tag, length, "eng" or so, type, pages.
		i := bytes.Index(p, []byte{0x59, 8})
		if p[4] != 0 || i < 5 || p[5] != 2 {
			continue
		}
		section := p[5:]
		n := 3 + int(binary.BigEndian.Uint16(section[1:])&0x0fff)
		body := bytes.Clone(section[:n-4])
		k := i - 5
		entries := []byte{'e', 'n', 'g', 0x10, 0, 1, 0, 1, 'f', 'r', 'e', 0x20, 0, 2, 0, 9}
		body = append(body[:k], append(append([]byte{0x59, 16}, entries...), body[k+10:]...)...)
		// The lengths of the section and of the stream's entry.
		binary.BigEndian.PutUint16(body[1:], binary.BigEndian.Uint16(body[1:])+8)
		es := 12 + int(binary.BigEndian.Uint16(body[10:])&0x0fff)
		binary.BigEndian.PutUint16(body[es+3:], binary.BigEndian.Uint16(body[es+3:])+8)
		crc := ^uint32(0)
		for _, v := range body {
			crc ^= uint32(v) << 24
			for range 8 {
				if crc&0x80000000 != 0 {
					crc = crc<<1 ^ 0x04c11db7
				} else {
					crc <<= 1
				}
			}
		}
		body = binary.BigEndian.AppendUint32(body, crc)
		for j := copy(section, body); j < len(section); j++ {
			section[j] = 0xff
		}
		found = true
	}
	if !found {
		t.Fatal("no program map with a subtitling descriptor")
	}
	return out
}

// TestDVBManyPlaces has a large object in very many places, all beside the
// region: reading it again for each of them must have an end.
func TestDVBManyPlaces(t *testing.T) {
	region := []byte{0, 0x08, 0, 16, 0, 16, 3 << 2, 0, 0, 0}
	for range 500 {
		region = append(region, 0, 1, 0, 0, 0x0f, 0xff)
	}
	codes := append([]byte{0x12}, bytes.Repeat([]byte{1}, 32000)...)
	object := append([]byte{0, 1, 0, byte(len(codes) >> 8), byte(len(codes)), 0, 0}, codes...)
	data := append(dvbPCS(1, 5, 2, [3]int{0, 0, 0}), dvbSeg(0x11, 1, region)...)
	_, err := dvbDecoder(t).Decode(media.Packet{Data: append(data, dvbSeg(0x13, 1, object)...)})
	if !errors.Is(err, subtitle.ErrTooLarge) {
		t.Errorf("got %v", err)
	}
}

func FuzzDVB(f *testing.F) {
	pick := rand.New(rand.NewPCG(17, 18))
	for _, depth := range []int{2, 4, 8} {
		f.Add(dvbSample(depth, 30, 10, pick))
	}
	f.Add(append(dvbSample(8, 8, 4, pick), progressive(2, 8, make([]byte, 32), func(y int) byte { return byte(y) })...))
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := subtitle.NewPictureDecoder(dvbTrack(1, 2))
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			s, _ := d.Decode(media.Packet{Data: data})
			for _, s := range s {
				for _, p := range s.Pictures {
					if len(p.Image.Pix) == 0 {
						t.Fatal("an empty picture")
					}
				}
			}
		}
	})
}
