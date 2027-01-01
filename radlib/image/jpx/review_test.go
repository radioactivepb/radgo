package jpx

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"runtime"
	"slices"
	"testing"
)

// inTile puts more bytes into the first tile-part of b: into its header, or
// after its data.
func inTile(b, head, tail []byte) []byte {
	at := bytes.Index(b, u16(mSOT))
	n := int(binary.BigEndian.Uint32(b[at+6:]))
	return slices.Concat(b[:at+6], u32(n+len(head)+len(tail)), b[at+10:at+12], head, b[at+12:at+n], tail, b[at+n:])
}

// TestMarkersAlone has markers that no length follows, as p0_02.j2k of the
// conformance files (ISO/IEC 15444-4) has one.
func TestMarkersAlone(t *testing.T) {
	e := newCoding(20, 10, 1, 8)
	b := e.encode()
	e.check(t, mustDecode(t, inTile(b, u16(0xFF3F), nil), nil))
	at := bytes.Index(b, u16(mSOT))
	e.check(t, mustDecode(t, slices.Concat(b[:at], u16(0xFF30), b[at:]), nil))
}

// TestLeftOver has data that no packet takes: something is wrong before it.
// What only fills up is no damage.
func TestLeftOver(t *testing.T) {
	e := newCoding(20, 10, 1, 8)
	b := e.encode()
	body := b[:len(b)-2]
	for name, c := range map[string]struct {
		b    []byte
		want error
	}{
		"in the tile":            {inTile(b, nil, []byte("more")), ErrFormat},
		"after it":               {slices.Concat(body, []byte("more")), ErrFormat},
		"zeros in the tile":      {inTile(b, nil, make([]byte, 9)), nil},
		"line ends after it":     {slices.Concat(body, []byte("\r\n")), nil},
		"after the end":          {slices.Concat(b, []byte("more")), nil},
		"open tile, line end":    {slices.Concat(openTile(b), []byte("\n")), nil},
		"open tile, without end": {openTile(b[:len(b)-2]), nil},
	} {
		p, err := Decode(background, c.b, nil)
		if p == nil || !errors.Is(err, c.want) {
			t.Errorf("%s: %v, %v", name, p != nil, err)
			continue
		}
		e.check(t, p)
	}
}

// openTile gives the tile-part of b no length: it goes on up to the end.
func openTile(b []byte) []byte {
	b = bytes.Clone(b)
	copy(b[bytes.Index(b, u16(mSOT))+6:], u32(0))
	return b
}

// TestShrinkEdge has a tile of one column, which is no pixel of the smaller
// picture.
func TestShrinkEdge(t *testing.T) {
	e := newCoding(66, 64, 1, 8, 8, 8)
	e.tw, e.th = 65, 64
	b := e.encode()
	for room := int64(10000); ; room += 500 {
		p, err := Decode(background, b, &Options{MaxMemory: room, MaxShrink: 1})
		if errors.Is(err, ErrTooLarge) && room < 1<<20 {
			continue
		}
		if err != nil || p.Shrunk != 1 || p.Width != 33 {
			t.Fatalf("%d bytes: %v", room, err)
		}
		return
	}
}

// TestNarrow has few enough columns for all of them to be worked on at once.
func TestNarrow(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(4))
	e := newCoding(64, 1<<14, 1, 8)
	b := e.encode()
	const limit = 7 << 20
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	p, err := Decode(background, b, &Options{MaxMemory: limit})
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	e.check(t, p)
	if took := after.TotalAlloc - before.TotalAlloc; took > limit*5/4 {
		t.Errorf("it took %d KB, the limit is %d", took>>10, limit>>10)
	}
}

// TestSortCounts puts many precincts in order again and again.
func TestSortCounts(t *testing.T) {
	const side, changes, precincts = 128, 50, 4 * (64*64 + 64*64)
	b := slices.Concat(u16(mSOC),
		mark(mSIZ, u16(0), u32(side), u32(side), u32(0), u32(0), u32(side), u32(side), u32(0), u32(0), u16(4), bytes.Repeat([]byte{7, 1, 1}, 4)),
		mark(mCOD, []byte{1, 0, 0, 1, 0, 1, 0, 0, 0, 1, 0, 0x11}),
		mark(mQCD, bytes.Repeat([]byte{8 << 3}, 5)),
		mark(mPOC, bytes.Repeat([]byte{0, 0, 0, 1, 33, 0, orderPCRL}, changes)),
		u16(mSOT), u16(10), u16(0), u32(14+precincts+1), []byte{0, 1}, u16(mSOD), make([]byte, precincts+1), u16(mEOC))
	p := mustDecode(t, b, nil)
	if least := int64(changes * precincts * 20); p.Work < least {
		t.Errorf("%d steps, of which the order is %d", p.Work, least)
	}
}

func TestAlphaLast(t *testing.T) {
	for _, c := range []struct {
		name   string
		header []byte // or nil for a bare codestream
		comps  int
		colors int
		alpha  bool
		img    image.Image
	}{
		{"RGB", enumerated(16), 4, 3, true, &image.NRGBA{}},
		{"RGB without more", enumerated(16), 3, 3, false, &image.RGBA{}},
		{"grey", enumerated(17), 2, 1, true, &image.NRGBA{}},
		{"bare grey", nil, 2, 1, true, &image.NRGBA{}},
		{"bare RGB", nil, 4, 3, true, &image.NRGBA{}},
		{"bare RGB without more", nil, 3, 3, false, &image.RGBA{}},
		{"bare CMYK", nil, 5, 4, true, &image.NRGBA{}},
	} {
		e := newCoding(9, 7, 1, slices.Repeat([]int{8}, c.comps)...)
		b := e.encode()
		if c.header != nil {
			b = jp2File(b, c.header)
		}
		p := mustDecode(t, b, &Options{AlphaLast: true})
		cfg, err := DecodeConfig(b, &Options{AlphaLast: true})
		if err != nil || cfg.Colors != c.colors || p.Colors != c.colors || p.Alpha != c.alpha || cfg.Alpha != c.alpha {
			t.Errorf("%s: %+v, %+v, %v", c.name, p.Config, cfg, err)
			continue
		}
		img, err := p.Image()
		if err != nil {
			t.Fatal(err)
		}
		_, straight := img.(*image.NRGBA)
		if _, want := c.img.(*image.NRGBA); straight != want {
			t.Errorf("%s: %T", c.name, img)
		}
		if last := e.comps[c.comps-1].v[5]; c.alpha && int32(img.At(5, 0).(color.NRGBA).A) != last {
			t.Errorf("%s: %v, the opacity is %d", c.name, img.At(5, 0), last)
		}
	}
	// What the file says goes before it.
	b := jp2File(newCoding(9, 7, 1, 8, 8, 8, 8).encode(), enumerated(16), defs(0, 1, 0, 1, 0, 1, 2, 0, 2, 3, 0, 3))
	if p := mustDecode(t, b, &Options{AlphaLast: true}); !p.Alpha || int32(p.Pix[3]) != newCoding(9, 7, 1, 8).comps[0].v[0] {
		t.Errorf("the first is the opacity: %+v", p.Config)
	}
}
