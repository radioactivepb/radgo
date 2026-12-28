package jpx

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"slices"
	"strings"
	"testing"
)

func enumerated(n int) []byte { return box("colr", []byte{1, 0, 0}, u32(n)) }

func profile(space string) []byte {
	b := make([]byte, 200)
	copy(b[16:], space)
	return b
}

// defs makes a channel definition box of numbers: channel, kind, colour.
func defs(n ...int) []byte {
	b := u16(len(n) / 3)
	for _, v := range n {
		b = append(b, u16(v)...)
	}
	return box("cdef", b)
}

func TestSpaces(t *testing.T) {
	one, three, four := newCoding(9, 7, 1, 8).encode(), newCoding(9, 7, 1, 8, 8, 8).encode(), newCoding(9, 7, 1, 8, 8, 8, 8).encode()
	for _, c := range []struct {
		name   string
		code   []byte
		header [][]byte
		space  Space
		colors int
		icc    bool
	}{
		{"none", three, nil, SpaceUnknown, 3, false},
		{"sRGB", three, [][]byte{enumerated(16)}, SpaceRGB, 3, false},
		{"grey", one, [][]byte{enumerated(17)}, SpaceGray, 1, false},
		{"sYCC", three, [][]byte{enumerated(18)}, SpaceRGB, 3, false},
		{"CMYK", four, [][]byte{enumerated(12)}, SpaceCMYK, 4, false},
		{"Lab", three, [][]byte{enumerated(14)}, SpaceOther, 3, false},
		{"Lab, then sRGB", three, [][]byte{enumerated(14), enumerated(16)}, SpaceRGB, 3, false},
		{"the first counts", three, [][]byte{enumerated(16), enumerated(14)}, SpaceRGB, 3, false},
		{"a channel too many", four, [][]byte{enumerated(16)}, SpaceRGB, 3, false},
		{"channels too few", one, [][]byte{enumerated(16)}, SpaceUnknown, 1, false},
		{"profile", three, [][]byte{box("colr", []byte{2, 0, 0}, profile("RGB "))}, SpaceRGB, 3, true},
		{"profile of CMYK", four, [][]byte{box("colr", []byte{3, 0, 0}, profile("CMYK"))}, SpaceCMYK, 4, true},
		{"profile of Lab", three, [][]byte{box("colr", []byte{2, 0, 0}, profile("Lab "))}, SpaceOther, 3, true},
		{"vendor", three, [][]byte{box("colr", []byte{4, 0, 0}, profile("RGB "))}, SpaceOther, 3, false},
		{"short", three, [][]byte{box("colr", []byte{1, 0})}, SpaceUnknown, 3, false},
	} {
		b := jp2File(c.code, c.header...)
		p := mustDecode(t, b, nil)
		if p.Space != c.space || p.Colors != c.colors || (p.ICC != nil) != c.icc {
			t.Errorf("%s: %v, %d colours, profile %v", c.name, p.Space, p.Colors, p.ICC != nil)
		}
		_, err := p.Image()
		if (err != nil) != (c.space == SpaceOther) || err != nil && !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%s: image: %v", c.name, err)
		}
		q := mustDecode(t, b, &Options{Components: true})
		if raw := mustDecode(t, c.code, nil); q.Space != SpaceUnknown || !bytes.Equal(q.Pix, raw.Pix) {
			t.Errorf("%s: components are not as stored", c.name)
		}
	}
}

// TestYCC has a picture that is red.
func TestYCC(t *testing.T) {
	for _, depth := range []int{8, 12} {
		e := &testCoding{x1: 3, y1: 2, layers: 1}
		for _, v := range []float64{0.299, 0.5 - 0.168736, 1} { // Y, Cb, Cr
			c := testComp{depth: depth, dx: 1, dy: 1}
			for range 6 {
				c.v = append(c.v, int32(v*float64(int(1)<<depth-1)+0.5))
			}
			e.comps = append(e.comps, c)
		}
		p := mustDecode(t, jp2File(e.encode(), enumerated(18)), nil)
		img, err := p.Image()
		if err != nil {
			t.Fatal(err)
		}
		r, g, b, _ := img.At(2, 1).RGBA()
		if r < 0xFD00 || g > 0x0300 || b > 0x0300 {
			t.Errorf("%d bits: %x %x %x", depth, r, g, b)
		}
	}
}

func TestPalette(t *testing.T) {
	want := original(t)
	gray := originalGrays(t)
	// Three columns: the opposite, a constant and the number itself, of 12
	// bits.
	table := []byte{1, 0, 3, 7, 7, 11}
	for i := range 256 {
		table = append(table, byte(255-i), 9, 0, byte(i))
	}
	code := read(t, "stream.j2k")
	pclr := box("pclr", table)
	cmap := box("cmap", []byte{0, 0, 1, 1, 0, 0, 1, 0, 0, 0, 1, 2})
	p := mustDecode(t, jp2File(code, enumerated(16), pclr, cmap), nil)
	if p.Colors != 3 || p.Depth != 12 || p.Width != want.Rect.Dx() {
		t.Fatalf("%+v", p.Config)
	}
	for i, v := range gray {
		x, y := i%p.Width, i/p.Width
		got := [3]int{p.sample(x, y, 0), p.sample(x, y, 1), p.sample(x, y, 2)}
		if want := [3]int{(9*4095 + 127) / 255, (int(255-v)*4095 + 127) / 255, int(v)}; got != want {
			t.Fatalf("pixel %d: %v, want %v", i, got, want)
		}
	}
	// Without a map each column is a channel.
	q := mustDecode(t, jp2File(code, enumerated(16), pclr), nil)
	if q.sample(5, 5, 0) != p.sample(5, 5, 1) || q.sample(5, 5, 1) != p.sample(5, 5, 0) {
		t.Error("the columns are not in order")
	}
	q = mustDecode(t, jp2File(code, enumerated(16), pclr, cmap), &Options{Components: true})
	if q.Colors != 1 || q.Depth != 8 || most(t, q.Pix, gray) != 0 {
		t.Errorf("the numbers of the colours: %+v", q.Config)
	}
	for name, header := range map[string][][]byte{
		"column":    {pclr, box("cmap", []byte{0, 0, 1, 3})},
		"component": {pclr, box("cmap", []byte{0, 1, 1, 0})},
		"empty":     {box("pclr", []byte{0, 0, 3, 7, 7, 7})},
		"short":     {box("pclr", table[:100])},
		"two":       {pclr, pclr},
	} {
		if _, err := Decode(context.Background(), jp2File(code, header...), nil); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDefinitions(t *testing.T) {
	e := newCoding(6, 5, 1, 8, 8, 4, 8)
	code := e.encode()
	at := func(c, i int) int {
		v := int(e.comps[c].v[i])
		if e.comps[c].depth == 4 {
			v *= 17
		}
		return v
	}
	for _, c := range []struct {
		name          string
		defs          []byte
		order         []int
		alpha, premul bool
	}{
		{"opacity last", defs(0, 0, 1, 1, 0, 2, 2, 0, 3, 3, 1, 0), []int{0, 1, 2, 3}, true, false},
		{"opacity first", defs(0, 1, 0, 1, 0, 1, 2, 0, 2, 3, 0, 3), []int{1, 2, 3, 0}, true, false},
		{"blue first", defs(0, 0, 3, 1, 0, 2, 2, 0, 1, 3, 2, 0), []int{2, 1, 0, 3}, true, true},
		{"unspecified", defs(0, 0, 1, 1, 65535, 65535, 2, 0, 2, 3, 0, 3), []int{0, 2, 3}, false, false},
		{"of one colour", defs(0, 0, 1, 1, 0, 2, 2, 0, 3, 3, 1, 2), []int{0, 1, 2}, false, false},
		{"none such", defs(0, 0, 1, 1, 0, 2, 2, 0, 3, 9, 1, 0), []int{0, 1, 2}, false, false},
	} {
		p := mustDecode(t, jp2File(code, enumerated(16), c.defs), nil)
		if p.Alpha != c.alpha || p.Premultiplied != c.premul || p.Channels() != len(c.order) || p.Space != SpaceRGB {
			t.Errorf("%s: %+v", c.name, p.Config)
			continue
		}
		for i := range 30 {
			for k, from := range c.order {
				if got, want := p.sample(i%6, i/6, k), at(from, i); got != want {
					t.Fatalf("%s: pixel %d, channel %d: %d, want %d", c.name, i, k, got, want)
				}
			}
		}
	}
	if _, err := Decode(context.Background(), jp2File(code, defs(0, 1, 0)), nil); !errors.Is(err, ErrFormat) {
		t.Errorf("only opacity: %v", err)
	}
}

func TestImage(t *testing.T) {
	pic := func(space Space, depth int, alpha, premul bool, pix ...byte) *Picture {
		p := &Picture{Config: Config{Width: 1, Height: 1, Depth: depth, Space: space, Colors: space.channels(), Alpha: alpha, Premultiplied: premul}, Pix: pix}
		return p
	}
	for _, c := range []struct {
		p    *Picture
		want color.Color
	}{
		{pic(SpaceGray, 8, false, false, 7), color.Gray{Y: 7}},
		{pic(SpaceGray, 1, false, false, 1), color.Gray{Y: 255}},
		{pic(SpaceGray, 4, false, false, 5), color.Gray{Y: 85}},
		{pic(SpaceGray, 12, false, false, 0x0F, 0xFF), color.Gray16{Y: 0xFFFF}},
		{pic(SpaceGray, 8, true, false, 7, 9), color.NRGBA{7, 7, 7, 9}},
		{pic(SpaceRGB, 8, false, false, 1, 2, 3), color.RGBA{1, 2, 3, 255}},
		{pic(SpaceRGB, 8, true, false, 1, 2, 3, 4), color.NRGBA{1, 2, 3, 4}},
		{pic(SpaceRGB, 8, true, true, 1, 2, 9, 4), color.RGBA{1, 2, 4, 4}},
		{pic(SpaceRGB, 16, false, false, 1, 2, 3, 4, 5, 6), color.RGBA64{0x102, 0x304, 0x506, 0xFFFF}},
		{pic(SpaceRGB, 16, true, false, 1, 2, 3, 4, 5, 6, 7, 8), color.NRGBA64{0x102, 0x304, 0x506, 0x708}},
		{pic(SpaceRGB, 16, true, true, 1, 2, 3, 4, 5, 6, 7, 8), color.RGBA64{0x102, 0x304, 0x506, 0x708}},
		{pic(SpaceCMYK, 8, false, false, 1, 2, 3, 4), color.CMYK{1, 2, 3, 4}},
		{pic(SpaceCMYK, 16, false, false, 1, 1, 2, 2, 3, 3, 4, 4), color.CMYK{1, 2, 3, 4}},
		{pic(SpaceCMYK, 8, true, false, 255, 0, 0, 0, 9), color.NRGBA{0, 255, 255, 9}},
		{pic(SpaceCMYK, 8, true, true, 51, 0, 0, 0, 51), color.NRGBA{0, 255, 255, 51}},
	} {
		img, err := c.p.Image()
		if err != nil || img.Bounds() != image.Rect(0, 0, 1, 1) || img.At(0, 0) != c.want {
			t.Errorf("%+v: %v, %v", c.p.Config, img, err)
		}
	}
	for n := range 6 {
		p := &Picture{Config: Config{Width: 1, Height: 1, Depth: 8, Colors: n}, Pix: make([]byte, n)}
		if _, err := p.Image(); (err == nil) != (n == 1 || n == 3 || n == 4) {
			t.Errorf("%d channels: %v", n, err)
		}
	}
}

func TestBoxes(t *testing.T) {
	code := read(t, "stream.j2k")
	want := mustDecode(t, code, nil).Pix
	head := box("jp2h", enumerated(17))
	long := slices.Concat(u32(1), []byte("jp2c"), binary.BigEndian.AppendUint64(nil, uint64(len(code)+16)), code)
	open := slices.Concat(u32(0), []byte("jp2c"), code)
	for name, b := range map[string][]byte{
		"long length":      slices.Concat(head, long),
		"to the end":       slices.Concat(head, open),
		"header at last":   slices.Concat(box("jp2c", code), head),
		"two codestreams":  slices.Concat(head, box("jp2c", code), box("jp2c", code[:50])),
		"unknown boxes":    slices.Concat(box("abcd", []byte{1}), head, box("uuid", make([]byte, 40)), long),
		"nothing after it": slices.Concat(head, box("jp2c", code), []byte{0, 0, 0}),
	} {
		if p := mustDecode(t, b, nil); p.Space != SpaceGray || !bytes.Equal(p.Pix, want) {
			t.Errorf("%s: %+v", name, p.Config)
		}
	}
	for name, b := range map[string][]byte{
		"no codestream": head, "a length too small": slices.Concat(u32(7), []byte("jp2c"), code), "not a codestream": box("jp2c", []byte(strings.Repeat("x", 50))),
	} {
		if _, err := Decode(context.Background(), b, nil); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
