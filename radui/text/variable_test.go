package text

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

var updateGolden = flag.Bool("update", false, "rewrite the variable font golden images in testdata/variable")

func openVF(t *testing.T) *Font {
	t.Helper()
	f, err := Open("testdata/notosansmono-vf-subset.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestFontInstance(t *testing.T) {
	f := openVF(t)
	b := f.Instance(map[string]float64{"wght": 700})
	if b == f || b.Sfnt().Style().Weight != 700 {
		t.Fatalf("bold instance %p (default %p), weight %v", b, f, b.Sfnt().Style().Weight)
	}
	if f.Instance(map[string]float64{"wght": 700.00001}) != b {
		t.Error("same normalized coordinates, different Font")
	}
	if b.Instance(map[string]float64{"wght": 700}) != b {
		t.Error("an instance's Instance does not share the default's")
	}
	if f.Instance(nil) != f || b.Instance(map[string]float64{"wght": 400}) != f || b.Instance(nil) != f {
		t.Error("the default instance is not the Font itself")
	}
	if f.Instance(map[string]float64{"wght": math.NaN(), "xxxx": 3}) != f {
		t.Error("NaN and unknown axes moved the instance")
	}
	nw := f.Instance(map[string]float64{"wght": 700, "wdth": 80})
	if nw == b || nw.Instance(map[string]float64{"wght": 700}) != b {
		t.Error("wdth not part of the instance key")
	}
	if NewFace(20, nw).Advance("W") >= NewFace(20, b).Advance("W") {
		t.Error("narrow instance is not narrower (HVAR)")
	}

	// A static font has no instances.
	d, err := Open("testdata/dejavu.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	if d.Instance(map[string]float64{"wght": 700}) != d {
		t.Error("static font: Instance is not the Font itself")
	}

	// The cache is bounded; past it Instance still works.
	for i := range maxInstances + 8 {
		g := f.Instance(map[string]float64{"wght": 101 + float64(i)})
		if w := g.Sfnt().Style().Weight; w != 101+i {
			t.Fatalf("instance %d weight %v", i, w)
		}
	}
	if len(f.insts) != maxInstances || f.instLRU.Len() != maxInstances {
		t.Errorf("%d instances kept (list %d), want %d", len(f.insts), f.instLRU.Len(), maxInstances)
	}
}

// TestFontInstanceLRU checks that the instance cache evicts the least
// recently used instance, so one in use survives a sweep through others.
func TestFontInstanceLRU(t *testing.T) {
	f := openVF(t)
	inst := func(w int) *Font { return f.Instance(map[string]float64{"wght": float64(w)}) }
	keep := inst(700)
	first := inst(101)
	var recent *Font
	for i := range 2 * maxInstances {
		if inst(700) != keep {
			t.Fatalf("step %d: the instance in use was evicted", i)
		}
		recent = inst(200 + i)
	}
	if len(f.insts) != maxInstances || f.instLRU.Len() != maxInstances {
		t.Fatalf("%d instances kept (list %d), want %d", len(f.insts), f.instLRU.Len(), maxInstances)
	}
	if inst(101) == first {
		t.Error("the least recently used instance was not evicted")
	}
	if inst(200+2*maxInstances-1) != recent || len(f.insts) != maxInstances {
		t.Error("the most recently used instance was not kept")
	}
}

func TestFontInstanceConcurrent(t *testing.T) {
	f := openVF(t)
	var wg sync.WaitGroup
	got := make([]*Font, 8)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = f.Instance(map[string]float64{"wght": 600})
		}()
	}
	wg.Wait()
	for _, g := range got {
		if g != got[0] {
			t.Fatal("concurrent calls made two instances")
		}
	}
}

// drawVF draws "Wag&" with f at 28 px, black on white, without gamma
// correction or stem darkening (#192): the goldens in testdata/variable
// check the variable outlines and advances, and stem darkening would
// also blur the ink difference between weights.
func drawVF(f *Font) *gfx.Surface {
	s := gfx.NewSurface(80, 36)
	s.Clear(gfx.RGB(255, 255, 255))
	r := NewRenderer()
	r.NoGamma, r.NoStemDarkening = true, true
	r.DrawString(s, NewFace(28, f), "Wag&", 4, 28, gfx.RGB(0, 0, 0))
	return s
}

// ink sums the darkness of s's pixels.
func ink(s *gfx.Surface) int {
	n := 0
	for y := 0; y < s.H; y++ {
		for x := 0; x < s.W; x++ {
			n += 255 - int(s.Pix[y*s.Stride+x*4+1])
		}
	}
	return n
}

// The variable font at wght 700, wdth 80 must draw as fontTools'
// instancer cuts it into a static font (radlib's
// font/sfnt/testdata/gen_variable.py): an independent reference for the
// gvar outlines and HVAR advances.
func TestVariableMatchesStaticInstance(t *testing.T) {
	static, err := Open("testdata/notosansmono-vf-w700-wd80.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	vf := openVF(t).Instance(map[string]float64{"wght": 700, "wdth": 80})
	compareGolden(t, "wght 700 wdth 80", drawVF(vf), drawVF(static), 24)
	if d := drawVF(openVF(t)); ink(d) >= ink(drawVF(static))*9/10 {
		t.Error("default instance draws as heavy as the bold one")
	}
}

// TestVariableWeightGolden draws the variable font at 300, 400 and 700
// through a Catalog-like Instance and compares with the images in
// testdata/variable (go test -run VariableWeightGolden -update rewrites
// them; review the change by eye). Heavier weights must carry more ink.
func TestVariableWeightGolden(t *testing.T) {
	f := openVF(t)
	last := 0
	for _, w := range []int{300, 400, 700} {
		s := drawVF(f.Instance(map[string]float64{"wght": float64(w)}))
		name := fmt.Sprintf("testdata/variable/wght%d.png", w)
		if *updateGolden {
			writeGray(t, name, s)
		}
		compareGolden(t, name, s, readGray(t, name), 24)
		if n := ink(s); n <= last {
			t.Errorf("wght %d: ink %d, not more than the lighter weight's %d", w, n, last)
		} else {
			last = n
		}
	}
}

// writeGray saves s's green channel as an 8-bit grey PNG (small).
func writeGray(t *testing.T, name string, s *gfx.Surface) {
	t.Helper()
	g := image.NewGray(image.Rect(0, 0, s.W, s.H))
	for y := 0; y < s.H; y++ {
		for x := 0; x < s.W; x++ {
			g.SetGray(x, y, color.Gray{s.Pix[y*s.Stride+x*4+1]})
		}
	}
	if err := os.MkdirAll("testdata/variable", 0o755); err != nil {
		t.Fatal(err)
	}
	fh, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(fh, g); err != nil {
		t.Fatal(err)
	}
	if err := fh.Close(); err != nil {
		t.Fatal(err)
	}
}

// readGray reads a grey PNG as an opaque surface.
func readGray(t *testing.T, name string) *gfx.Surface {
	t.Helper()
	fh, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	img, err := png.Decode(fh)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	s := gfx.NewSurface(b.Dx(), b.Dy())
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			v := color.GrayModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.Gray).Y
			q := s.Pix[y*s.Stride+x*4:]
			q[0], q[1], q[2], q[3] = v, v, v, 255
		}
	}
	return s
}

// A named instance (radlib's sfnt NamedInstances) is drawn through
// Instance and shares its Font with the same weight asked for by number.
func TestNamedInstanceSharesFont(t *testing.T) {
	f := openVF(t)
	n := 0
	for _, ni := range f.Sfnt().NamedInstances() {
		g := f.Instance(ni.Coords)
		if g != f.Instance(map[string]float64{"wght": ni.Coords["wght"]}) {
			t.Errorf("%s: not the Font of wght %v", ni.Name, ni.Coords["wght"])
		}
		if ni.Name == "Regular" && g != f {
			t.Error("Regular is not the default instance")
		}
		n++
	}
	if n != 9 {
		t.Errorf("%d named instances, want 9", n)
	}
}
