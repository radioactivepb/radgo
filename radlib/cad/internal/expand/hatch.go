package expand

import (
	"math"
	"strings"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// ArcEdge returns the circular edge of a hatch boundary as vertices, the
// last of them its end. The angles are in degrees; those of a clockwise one
// are measured clockwise.
func ArcEdge(c drawing.Point, r, start, end float64, ccw bool) []drawing.Vertex {
	if math.IsInf(end-start, 0) {
		start, end = math.Mod(start, 360), math.Mod(end, 360)
	}
	sweep := end - start
	if sweep < 0 {
		sweep = math.Mod(sweep, 360) + 360
	}
	sweep = min(sweep, 360)
	sign := 1.0
	if !ccw {
		sign = -1
	}
	n := int(math.Ceil(sweep / 180))
	var vs []drawing.Vertex
	for i := 0; i <= n; i++ {
		v := drawing.Vertex{}
		s, k := Sincos(sign * (start + sweep*float64(i)/float64(max(n, 1))))
		v.P = drawing.Point{X: c.X + r*k, Y: c.Y + r*s}
		if i < n {
			v.Bulge = sign * math.Tan(sweep/float64(n)*math.Pi/720)
		}
		vs = append(vs, v)
	}
	return vs
}

// Join makes a ring of the edges of a hatch boundary that follow each other,
// each in either direction and with its end as the last vertex. It returns
// nil when there is a gap. It uses the memory of the paths.
func Join(paths [][]drawing.Vertex) []drawing.Vertex {
	if len(paths) == 0 {
		return nil
	}
	for _, l := range paths {
		if len(l) == 0 {
			return nil
		}
	}
	lo, hi := paths[0][0].P, paths[0][0].P
	for _, l := range paths {
		for _, v := range l {
			lo = drawing.Point{X: min(lo.X, v.P.X), Y: min(lo.Y, v.P.Y)}
			hi = drawing.Point{X: max(hi.X, v.P.X), Y: max(hi.Y, v.P.Y)}
		}
	}
	gap := lo.Dist(hi) / 1000 // more than programs round, less than shows
	near := func(p drawing.Point, l []drawing.Vertex) float64 {
		return min(p.Dist(l[0].P), p.Dist(l[len(l)-1].P))
	}
	ends := func(l []drawing.Vertex) (a, b drawing.Point) { return l[0].P, l[len(l)-1].P }
	if len(paths) > 1 {
		if a, b := ends(paths[0]); near(a, paths[1]) < near(b, paths[1]) {
			reverse(paths[0])
		}
	}
	var loop []drawing.Vertex
	first, at := ends(paths[0])
	loop = append(loop, paths[0][:len(paths[0])-1]...)
	for _, l := range paths[1:] {
		if a, b := ends(l); at.Dist(b) < at.Dist(a) {
			reverse(l)
		}
		a, b := ends(l)
		if !(at.Dist(a) <= gap) {
			return nil
		}
		loop = append(loop, l[:len(l)-1]...)
		at = b
	}
	if !(at.Dist(first) <= gap) {
		return nil
	}
	return loop
}

// reverse turns a path round, in place.
func reverse(l []drawing.Vertex) {
	for i, j := 0, len(l)-1; i < j; i, j = i+1, j-1 {
		l[i].P, l[j].P = l[j].P, l[i].P
	}
	for i, j := 0, len(l)-2; i <= j; i, j = i+1, j-1 {
		l[i].Bulge, l[j].Bulge = -l[j].Bulge, -l[i].Bulge
	}
}

// SHXFont reports whether a STYLE's font file is one of AutoCAD's stroke
// fonts, which it also names without the .shx.
func SHXFont(file string) bool {
	file = strings.ToLower(file)
	return strings.HasSuffix(file, ".shx") || (file != "" && !strings.Contains(file, "."))
}
