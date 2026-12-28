package jpx

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// decodeFile decodes b, and fails the test if that fails.
func mustDecode(t testing.TB, b []byte, opt *Options) *Picture {
	t.Helper()
	p, err := Decode(context.Background(), b, opt)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// original gives the pixels of picture.png, which the files in testdata hold.
func original(t testing.TB) *image.NRGBA {
	t.Helper()
	f, err := os.Open("testdata/picture.png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	m := image.NewNRGBA(img.Bounds())
	for y := range m.Rect.Dy() {
		for x := range m.Rect.Dx() {
			m.Set(x, y, img.At(x, y))
		}
	}
	return m
}

// grayOf gives the shades of gray of three colours, as Pillow makes them.
func grayOf(r, g, b uint8) uint8 {
	return uint8((19595*uint32(r) + 38470*uint32(g) + 7471*uint32(b) + 1<<15) >> 16)
}

func read(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// grays gives the samples of p as shades of gray from 0 to 255.
func grays(t testing.TB, p *Picture) []uint8 {
	t.Helper()
	img, err := p.Image()
	if err != nil {
		t.Fatal(err)
	}
	var out []uint8
	for y := range p.Height {
		for x := range p.Width {
			switch c := img.At(x, y).(type) {
			case color.Gray:
				out = append(out, c.Y)
			case color.Gray16:
				out = append(out, to8(uint32(c.Y)))
			default:
				n := color.NRGBAModel.Convert(c).(color.NRGBA)
				out = append(out, grayOf(n.R, n.G, n.B))
			}
		}
	}
	return out
}

// most returns the largest difference between two rows of samples.
func most(t testing.TB, got, want []uint8) (d int) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d samples, want %d", len(got), len(want))
	}
	for i, v := range want {
		n := int(v) - int(got[i])
		d = max(d, n, -n)
	}
	return d
}

func originalGrays(t testing.TB) (out []uint8) {
	for p := original(t).Pix; len(p) > 0; p = p[4:] {
		out = append(out, grayOf(p[0], p[1], p[2]))
	}
	return out
}

func TestDecode(t *testing.T) {
	orig := original(t)
	want := originalGrays(t)
	files, _ := filepath.Glob("testdata/*.j*")
	if len(files) < 18 {
		t.Fatalf("only %d files", len(files))
	}
	for _, f := range files {
		name := filepath.Base(f)
		t.Run(name, func(t *testing.T) {
			b := read(t, name)
			p := mustDecode(t, b, nil)
			allow := 0
			if strings.HasPrefix(name, "lossy") {
				allow = 4 // written at 50 dB
			}
			if d := most(t, grays(t, p), want); d > allow {
				t.Errorf("differs by %d", d)
			}
			cfg, err := DecodeConfig(b, nil)
			if err != nil || cfg.Width != 117 || cfg.Height != 83 || cfg.Colors != p.Colors || cfg.Depth != p.Depth || cfg.Alpha != p.Alpha || cfg.Space != p.Space {
				t.Errorf("config %+v, %v; the picture has %+v", cfg, err, p.Config)
			}
			if p.Alpha != (name == "alpha.jp2") {
				t.Error("opacity:", p.Alpha)
			}
			if n := len(p.Pix); n != p.Width*p.Height*p.Channels()*p.SampleBytes() {
				t.Errorf("%d bytes", n)
			}
			if p.Colors == 3 {
				for i := range p.Width * p.Height {
					for c := range 3 {
						if d := int(p.Pix[i*p.Channels()+c]) - int(orig.Pix[4*i+c]); d > 3*allow || d < -3*allow {
							t.Fatalf("pixel %d, colour %d: %d, want %d", i, c, p.Pix[i*p.Channels()+c], orig.Pix[4*i+c])
						}
					}
				}
			}
			if p.Alpha && (p.Pix[3] > 5 || p.Pix[len(p.Pix)-1] < 250) {
				t.Error("opacity is", p.Pix[3], p.Pix[len(p.Pix)-1])
			}
		})
	}
}

// box makes a box of a JP2 file.
func box(kind string, parts ...[]byte) []byte {
	b := bytes.Join(parts, nil)
	return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(b)+8)), kind...), b...)
}

// jp2File puts a codestream into a JP2 file with these boxes in its header.
func jp2File(code []byte, header ...[]byte) []byte {
	return slices.Concat(box("jP  ", []byte{13, 10, 0x87, 10}), box("jp2h", header...), box("jp2c", code))
}

// noise gives w x h samples of depth bits: a slope with some noise on it.
func noise(w, h, depth int, signed bool, seed uint64) []int32 {
	out := make([]int32, w*h)
	for i := range out {
		seed = seed*6364136223846793005 + 1442695040888963407
		v := (int64(i%w+i/w)<<depth/int64(w+h) + 1) >> 1
		v += int64(seed>>40) % (2 + 1<<depth/5)
		v = min(v, 1<<depth-1)
		if signed {
			v -= 1 << (depth - 1)
		}
		out[i] = int32(v)
	}
	return out
}

// coding makes a picture of components of these depths, all of full size.
func newCoding(w, h, levels int, depths ...int) *testCoding {
	e := &testCoding{x1: w, y1: h, levels: levels, layers: 1}
	for i, d := range depths {
		e.comps = append(e.comps, testComp{depth: d, dx: 1, dy: 1, v: noise(w, h, d, false, uint64(i+1))})
	}
	return e
}

// sample gives sample c of the pixel x, y.
func (p *Picture) sample(x, y, c int) int {
	at := (y*p.Width+x)*p.Channels() + c
	if p.SampleBytes() == 2 {
		return int(binary.BigEndian.Uint16(p.Pix[2*at:]))
	}
	return int(p.Pix[at])
}

// check compares the components of what e wrote with what was decoded.
func (e *testCoding) check(t *testing.T, p *Picture) {
	t.Helper()
	if p.Width != e.x1-e.x0 || p.Height != e.y1-e.y0 || p.Colors != len(e.comps) || p.Alpha {
		t.Fatalf("%+v", p.Config)
	}
	for i, c := range e.comps {
		x0, y0, w := ceilDiv(e.x0, c.dx), ceilDiv(e.y0, c.dy), ceilDiv(e.x1, c.dx)-ceilDiv(e.x0, c.dx)
		for y := range p.Height {
			for x := range p.Width {
				v := int(c.v[max(0, (y+e.y0)/c.dy-y0)*w+max(0, (x+e.x0)/c.dx-x0)])
				if c.signed {
					v += 1 << (c.depth - 1)
				}
				if top := 1<<p.Depth - 1; c.depth != p.Depth {
					v = int((int64(v)*int64(top) + int64(1<<c.depth-1)/2) / int64(1<<c.depth-1))
				}
				if got := p.sample(x, y, i); got != v {
					t.Fatalf("component %d, %d, %d: %d, want %d", i, x, y, got, v)
				}
			}
		}
	}
}

func testCodings() map[string]*testCoding {
	m := map[string]*testCoding{
		"gray":      newCoding(61, 47, 3, 8),
		"one bit":   newCoding(40, 30, 0, 1),
		"12 bits":   newCoding(70, 9, 2, 12),
		"rgb16":     newCoding(50, 40, 4, 16, 16, 16),
		"24 bits":   newCoding(33, 20, 1, 24),
		"depths":    newCoding(31, 32, 2, 8, 5, 10),
		"mct":       newCoding(64, 65, 2, 8, 8, 8),
		"ppm":       newCoding(90, 70, 2, 8, 8, 8),
		"ppt":       newCoding(90, 70, 2, 8, 8, 8),
		"ppt marks": newCoding(90, 70, 1, 8),
		"layers":    newCoding(100, 80, 2, 9),
		"styles":    newCoding(100, 80, 2, 8),
		"precincts": newCoding(150, 140, 1, 8),
		"signed":    newCoding(40, 40, 2, 8, 8),
		"offset":    newCoding(40, 40, 3, 8),
		"thin":      newCoding(1, 100, 4, 8),
		"420":       newCoding(50, 41, 2, 8, 8, 8),
		"tiles 420": newCoding(75, 61, 2, 8, 8, 8),
	}
	m["mct"].mct = true
	m["ppm"].ppm, m["ppm"].tw, m["ppm"].th = true, 40, 40
	m["ppt"].ppt, m["ppt"].tw, m["ppt"].th = true, 40, 40
	m["ppt marks"].ppt, m["ppt marks"].marks = true, true
	m["layers"].layers, m["layers"].style, m["layers"].marks = 5, styleTermAll, true
	m["styles"].style = styleTermAll | styleReset | styleCausal | styleSegments
	m["precincts"].precinct = 0x65
	m["gray"].block, m["rgb16"].block = 2, 1
	for i := range m["signed"].comps {
		m["signed"].comps[i].signed = true
		m["signed"].comps[i].v = noise(40, 40, 8, true, uint64(i))
	}
	for name, from := range map[string][2]int{"offset": {7, 11}, "420": {3, 5}, "tiles 420": {5, 7}} {
		e := m[name]
		e.x0, e.y0, e.x1, e.y1 = from[0], from[1], e.x1+from[0], e.y1+from[1]
		if name == "offset" {
			continue
		}
		for i := 1; i < 3; i++ {
			c := &e.comps[i]
			c.dx, c.dy = 2, i
			c.v = noise(ceilDiv(e.x1, 2)-ceilDiv(e.x0, 2), ceilDiv(e.y1, i)-ceilDiv(e.y0, i), 8, false, uint64(i))
		}
	}
	m["tiles 420"].tw, m["tiles 420"].th = 33, 21
	return m
}

func TestDecodeCodings(t *testing.T) {
	for name, e := range testCodings() {
		t.Run(name, func(t *testing.T) {
			b := e.encode()
			if dir := os.Getenv("JPX_WRITE"); dir != "" { // for other decoders
				os.WriteFile(filepath.Join(dir, strings.ReplaceAll(name, " ", "_")+".j2k"), b, 0o644)
			}
			if name == "24 bits" { // rounded to 16
				p := mustDecode(t, b, nil)
				for i, v := range e.comps[0].v {
					if got, want := p.sample(i%33, i/33, 0), int((int64(v)*65535+(1<<23))/(1<<24-1)); got < want-1 || got > want+1 {
						t.Fatalf("sample %d: %d, want %d", i, got, want)
					}
				}
				return
			}
			e.check(t, mustDecode(t, b, nil))
		})
	}
}
