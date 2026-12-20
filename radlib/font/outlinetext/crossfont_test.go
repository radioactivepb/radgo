package outlinetext

import (
	"math"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// layout draws s with face f as separate polygons per glyph, like outline.
func layout(f *face, s string, em, a float64, at drawing.Point, key string) []Poly {
	byRune := map[string]*template{}
	for _, g := range f.glyphs {
		if _, ok := byRune[g.r]; !ok {
			byRune[g.r] = g
		}
	}
	var polys []Poly
	x := 0.0
	for _, r := range s {
		g := byRune[string(r)]
		if g == nil {
			x += f.spaceAdv * em
			continue
		}
		var rings [][]drawing.Point
		for _, rg := range g.rings {
			q := make([]drawing.Point, len(rg))
			for i, p := range rg {
				q[i] = unrotPt(drawing.Point{X: x + p.X*em, Y: p.Y * em}, a).Add(at)
			}
			rings = append(rings, q)
		}
		polys = append(polys, Poly{Rings: rings, Key: key})
		x += g.adv * em
	}
	return polys
}

var crossCorpus = []string{
	"TB6-L1 F1-2", "THERMOSTAT SET TO 80°F", "SOV12", "1.2KΩ 20W", "MOTOR STARTER M1",
	"Control Panel (CP-3)", "24VAC 60Hz", "WIRE #14 AWG", "Relay CR4 & CR5", "NOTE: SEE DWG E-101",
	"quick brown fox jumps", "PUMP P-7A/B", "50% OPEN", "Qty 4 @ $12.50", "Zone 3; Rev. B",
	"GND", "L1 L2 L3", "XFMR 480/120V", "Ground fault {GFCI}", "jumper wire, typ.",
}

// crossRead draws the corpus with the font file at path and reads it with
// the bundled templates, returning exact lines and characters right.
// With noShape the hole and solidity checks are off.
func crossRead(t *testing.T, path string, noShape bool) (exact, lines, chars, total int) {
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	src, err := loadFace("src", data, false)
	if err != nil {
		t.Fatal(err)
	}
	o := Options{NoSystemFonts: true, MaxCapH: 40, MinCapH: 1, TouchEps: 0.03}
	if noShape {
		o.ShapeTol, o.MaxPairSolidity, o.NoHoleMatch = -1, 1, true
	}
	rz, err := New(&o)
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range crossCorpus {
		for _, a := range []float64{0, math.Pi / 2} {
			polys := layout(src, s, 5, a, drawing.Point{X: 100, Y: 50 + 20*float64(i)}, "k")
			for k := range polys {
				polys[k].Tag = k
			}
			runs, err := rz.Recognize(polys)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range runs {
				got = append(got, r.Text())
			}
			g := strings.Join(got, " ")
			lines++
			if g == s {
				exact++
			}
			total += len(s)
			for k := 0; k < len(s) && k < len(g); k++ {
				if s[k] == g[k] {
					chars++
				}
			}
		}
	}
	return
}

// Text drawn in fonts other than the bundled template font reads at
// least as well with the fill prefilter as without it, and with the
// hole and solidity checks as without them. It takes about two
// minutes and needs the fonts installed; run it with
// OUTLINETEXT_CROSSFONT=1. (Carlito, a humanist face the package does
// not support, reads one line worse: a bracket at MinScore drops out.)
func TestCrossFontPrefilter(t *testing.T) {
	if os.Getenv("OUTLINETEXT_CROSSFONT") == "" {
		t.Skip("set OUTLINETEXT_CROSSFONT=1")
	}
	defer func(tol float64) { fillTol = tol }(fillTol)
	for _, p := range []string{"freefont/FreeSans.ttf", "freefont/FreeSansBold.ttf", "dejavu/DejaVuSans.ttf"} {
		path := "/usr/share/fonts/truetype/" + p
		if _, err := os.Stat(path); err != nil {
			t.Log("not installed:", path)
			continue
		}
		fillTol = 10 // off
		e0, _, c0, _ := crossRead(t, path, false)
		fillTol = 0.3
		e1, l, c1, n := crossRead(t, path, false)
		t.Logf("%s: lines %d -> %d of %d, chars %d -> %d of %d", p, e0, e1, l, c0, c1, n)
		if e1 < e0 || c1 < c0 {
			t.Errorf("%s: the prefilter lost accuracy", p)
		}
		// the hole and solidity checks (holes.go) must not lose any
		// either: measured the same for FreeSans and FreeSans Bold, two
		// lines better for DejaVu Sans
		e2, _, c2, _ := crossRead(t, path, true)
		t.Logf("%s: shape checks off: lines %d, chars %d", p, e2, c2)
		if e1 < e2 || c1 < c2 {
			t.Errorf("%s: the shape checks lost accuracy", p)
		}
	}
}
