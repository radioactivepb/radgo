package geom

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

// Conformance with Clipper2. The vectors in testdata/clipper2 hold
// inputs and Clipper2's results (see testdata/clipper2/gen/README.md).
// Results are compared by area, within the perimeter times one unit,
// and at sample points further than two units from every boundary: not
// vertex by vertex, since Clipper2 rounds crossings to the nearest
// integer and geom snap-rounds them.

type c2File struct {
	Source string            `json:"source"`
	Cases  []json.RawMessage `json:"cases"`
}

func loadClipper2(t *testing.T, name string) [][]byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "clipper2", name))
	if err != nil {
		t.Fatal(err)
	}
	var f c2File
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if f.Source == "" || len(f.Cases) == 0 {
		t.Fatalf("%s: no source or no cases", name)
	}
	out := make([][]byte, len(f.Cases))
	for i, c := range f.Cases {
		out[i] = c
	}
	return out
}

func c2Ring(xs []float64) Ring {
	r := make(Ring, len(xs)/2)
	for i := range r {
		r[i] = Pt(xs[2*i], xs[2*i+1])
	}
	return r
}

func c2Rings(xss [][]float64) []Ring {
	out := make([]Ring, len(xss))
	for i, xs := range xss {
		out[i] = c2Ring(xs)
	}
	return out
}

func c2Rule(t *testing.T, s string) FillRule {
	for r := NonZero; r <= Negative; r++ {
		if r.String() == s {
			return r
		}
	}
	t.Fatalf("unknown rule %q", s)
	return 0
}

// compareClipper2 compares our result with Clipper2's (rings with outer
// rings positive and holes negative, so NonZero gives the region).
func compareClipper2(t *testing.T, name string, ours MultiPolygon, theirs []Ring, inputs [][]Ring, rng *rand.Rand, slack float64) {
	t.Helper()
	if err := ours.Validate(nil); err != nil {
		t.Fatalf("%s: invalid result: %v", name, err)
	}
	var area, perim float64
	box := EmptyRect
	for _, r := range theirs {
		area += r.Area()
		perim += r.Perimeter()
		box = box.Union(r.Bounds())
	}
	for _, r := range ours.Rings() {
		perim = max(perim, r.Perimeter())
		box = box.Union(r.Bounds())
	}
	if d := math.Abs(ours.Area() - area); d > perim*slack+1 {
		t.Errorf("%s: area %v, Clipper2 %v (perimeter %v)", name, ours.Area(), area, perim)
	}
	if box.IsEmpty() {
		return
	}
	box = box.Inset(-5)
	all := append(append([][]Ring{}, inputs...), ours.Rings(), theirs)
	checked := 0
	for range 400 {
		p := Pt(box.Min.X+rng.Float64()*box.Dx(), box.Min.Y+rng.Float64()*box.Dy())
		if nearEdge(p, 2+slack, all...) {
			continue
		}
		checked++
		want := LocateRings(p, theirs, NonZero) == Inside
		if got := ours.Locate(p) == Inside; got != want {
			t.Errorf("%s: at %v inside=%v, Clipper2 says %v", name, p, got, want)
			return
		}
	}
	if checked < 20 {
		t.Errorf("%s: only %d sample points checked", name, checked)
	}
}

func TestClipper2Boolean(t *testing.T) {
	rng := rand.New(rand.NewPCG(19, 20))
	ops := map[string]BoolOp{"union": OpUnion, "intersection": OpIntersection, "difference": OpDifference, "xor": OpXor}
	for _, raw := range loadClipper2(t, "bool.json") {
		var c struct {
			Name, Op, Rule        string
			Subject, Clip, Result [][]float64
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		rule := c2Rule(t, c.Rule)
		s, cl := RingSet{Rings: c2Rings(c.Subject), Rule: rule}, RingSet{Rings: c2Rings(c.Clip), Rule: rule}
		out, err := Boolean(ops[c.Op], s, cl, &BoolOptions{Grid: 1})
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		compareClipper2(t, c.Name, out, c2Rings(c.Result), [][]Ring{s.Rings, cl.Rings}, rng, 1)
	}
}
