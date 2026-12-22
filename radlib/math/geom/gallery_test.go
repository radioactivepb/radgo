package geom

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var galleryDir = flag.String("geom.gallery", "", "write SVGs of boolean, offset and Minkowski results to this directory")

// TestGallery writes one SVG per operation, the inputs drawn as outlines
// over the filled result, for a person to look at. It runs only with
// -geom.gallery.
func TestGallery(t *testing.T) {
	if *galleryDir == "" {
		t.Skip("set -geom.gallery=DIR to write the SVGs")
	}
	if err := os.MkdirAll(*galleryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewPCG(5, 6))
	star := func(x, y float64, n int, r float64) Ring {
		s := geomStarRing(rng, n, r)
		for i := range s {
			s[i] = s[i].Add(Pt(x, y))
		}
		return s
	}
	a := RingSet{Rings: []Ring{star(0, 0, 14, 40), sq(-12, -12, 12, 12).Reverse()}}
	b := RingSet{Rings: []Ring{star(25, 10, 9, 35)}}
	// write draws out over the closed input rings and the open lines.
	write := func(name, title string, out MultiPolygon, err error, lines []Ring, inputs ...[]Ring) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := out.Validate(nil); err != nil {
			t.Fatalf("%s: invalid result: %v", name, err)
		}
		path := filepath.Join(*galleryDir, name+".svg")
		if err := os.WriteFile(path, []byte(gallerySVG(title, out, lines, inputs...)), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", path)
	}
	ops := []BoolOp{OpUnion, OpIntersection, OpDifference, OpXor}
	for _, op := range ops {
		out, err := Boolean(op, a, b, nil)
		write("bool-"+op.String(), "Boolean "+op.String()+" (subject: star with a square hole; clip: star)", out, err, nil, a.Rings, b.Rings)
	}
	poly, err := Clean(a, nil)
	if err != nil {
		t.Fatal(err)
	}
	for j := JoinMiter; j <= JoinSquare; j++ {
		for _, d := range []float64{6, -4} {
			out, err := OffsetPolygons(poly, d, &OffsetOptions{Join: j})
			write(fmt.Sprintf("offset-%s-%g", j, d), fmt.Sprintf("OffsetPolygons delta %g, %s joins", d, j), out, err, nil, poly.Rings())
		}
	}
	line := Polyline{{-40, -20}, {-10, 25}, {5, -15}, {30, 20}, {45, 18}}
	for e := EndButt; e <= EndJoined; e++ {
		out, err := OffsetPolylines([]Polyline{line}, 5, e, &OffsetOptions{Join: JoinRound})
		write("polyline-"+e.String(), "OffsetPolylines width 10, round joins, "+e.String()+" ends", out, err, []Ring{Ring(line)})
	}
	small := Polygon{Outer: Ring{{-4, -3}, {5, -2}, {1, 5}}}
	out, err := MinkowskiSum(poly[0], small, nil)
	write("minkowski-sum", "MinkowskiSum of the star with a hole and a small triangle", out, err, nil, poly.Rings(), []Ring{small.Outer})
	out, err = MinkowskiSweep(small, line, nil)
	write("minkowski-sweep", "MinkowskiSweep of a small triangle along a line", out, err, []Ring{Ring(line)}, []Ring{small.Outer})
}

// gallerySVG draws out filled, each input set as a closed outline and
// the lines as open ones, y up.
func gallerySVG(title string, out MultiPolygon, lines []Ring, inputs ...[]Ring) string {
	box := out.Bounds()
	for _, rs := range append(inputs, lines) {
		for _, r := range rs {
			box = box.Union(r.Bounds())
		}
	}
	box = box.Inset(-0.05 * max(box.Dx(), box.Dy()))
	scale := 600 / max(box.Dx(), box.Dy())
	pathData := func(rs []Ring, closed bool) string {
		var sb strings.Builder
		for _, r := range rs {
			for i, p := range r {
				cmd := "L"
				if i == 0 {
					cmd = "M"
				}
				fmt.Fprintf(&sb, "%s%.4f %.4f ", cmd, (p.X-box.Min.X)*scale, (box.Max.Y-p.Y)*scale)
			}
			if closed {
				sb.WriteString("Z ")
			}
		}
		return sb.String()
	}
	w, h := box.Dx()*scale, box.Dy()*scale
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" width="%.0f" height="%.0f" viewBox="0 -30 %.4f %.4f">`+"\n", w, h+30, w, h+30)
	fmt.Fprintf(&sb, `<text x="4" y="-10" font-family="sans-serif" font-size="14">%s</text>`+"\n", title)
	fmt.Fprintf(&sb, `<path d="%s" fill="#4a90d9" fill-opacity="0.45" fill-rule="nonzero" stroke="#1f4e8c" stroke-width="1"/>`+"\n", pathData(out.Rings(), true))
	colors := []string{"#c0392b", "#27ae60"}
	for i, rs := range inputs {
		fmt.Fprintf(&sb, `<path d="%s" fill="none" stroke="%s" stroke-width="1.5" stroke-dasharray="4 3"/>`+"\n", pathData(rs, true), colors[i%len(colors)])
	}
	fmt.Fprintf(&sb, `<path d="%s" fill="none" stroke="#8e44ad" stroke-width="1.5"/>`+"\n", pathData(lines, false))
	sb.WriteString("</svg>\n")
	return sb.String()
}
