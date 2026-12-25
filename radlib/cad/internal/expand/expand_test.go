package expand

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/internal/arcsweep"
)

func pt(x, y float64) drawing.Point { return drawing.Point{X: x, Y: y} }

// points samples an entity at n+1 even steps of its own parameter.
func points(e drawing.Entity, n int) (ps []drawing.Point) {
	ellipse := func(c, u, v drawing.Point, a, sweep float64) {
		for i := 0; i <= n; i++ {
			s, k := math.Sincos(a + sweep*float64(i)/float64(n))
			ps = append(ps, c.Add(u.Scale(k)).Add(v.Scale(s)))
		}
	}
	outline := func(vs []drawing.Vertex, closed bool) {
		for i, v := range vs {
			ps = append(ps, v.P)
			if v.Bulge == 0 || (i == len(vs)-1 && !closed) {
				continue
			}
			q := vs[(i+1)%len(vs)].P
			c, r, a1, a2 := drawing.BulgeArc(v.P, q, v.Bulge)
			sweep := arcsweep.Sweep(a1, a2)
			for j := 0; j <= n; j++ {
				s, k := math.Sincos((a1 + sweep*float64(j)/float64(n)) * math.Pi / 180)
				ps = append(ps, pt(c.X+r*k, c.Y+r*s))
			}
		}
	}
	switch e := e.(type) {
	case *drawing.Line:
		return []drawing.Point{e.P1, e.P2}
	case *drawing.Circle:
		ellipse(e.Center, pt(e.Radius, 0), pt(0, e.Radius), 0, 2*math.Pi)
	case *drawing.Arc:
		ellipse(e.Center, pt(e.Radius, 0), pt(0, e.Radius), e.StartAngle*math.Pi/180, arcsweep.Sweep(e.StartAngle, e.EndAngle)*math.Pi/180)
	case *drawing.Ellipse:
		sweep, _ := ParamSweep(e.StartParam, e.EndParam)
		ellipse(e.Center, e.MajorAxis, pt(-e.MajorAxis.Y*e.Ratio, e.MajorAxis.X*e.Ratio), e.StartParam, sweep)
	case *drawing.Polyline:
		outline(e.Vertices, e.Closed)
	case *drawing.Hatch:
		for _, l := range e.Loops {
			outline(l, true)
		}
	case *drawing.Spline:
		return append(ps, e.ControlPoints...)
	}
	return ps
}

// far returns the largest distance of a point of a to the points of b.
func far(a, b []drawing.Point) float64 {
	worst := 0.0
	for _, p := range a {
		d := math.Inf(1)
		for _, q := range b {
			d = min(d, p.Dist(q))
		}
		worst = max(worst, d)
	}
	return worst
}

var matrices = map[string]Matrix{
	"identity": Identity,
	"turn":     {A: 0.6, B: 0.8, C: -0.8, D: 0.6, E: 3, F: -4},
	"scale":    {A: 2, D: 2, E: 1},
	"mirror x": {A: -1, D: 1},
	"mirror":   {A: 1.2, B: 1.6, C: 1.6, D: -1.2, E: 5, F: 5},
	"stretch":  {A: 3, D: 1},
	"both":     {A: -1.8, B: 2.4, C: 0.4, D: 0.3, E: 1, F: 2},
	"shear":    {A: 1, C: 0.7, D: 1.5},
}

// TestTransform checks that the points of the mapped entity are the mapped
// points of the entity, both ways.
func TestTransform(t *testing.T) {
	vs := []drawing.Vertex{{P: pt(0, 0), Bulge: 0.4}, {P: pt(4, 1)}, {P: pt(5, 5), Bulge: -1}, {P: pt(1, 4), Bulge: 2.5}}
	entities := []drawing.Entity{
		&drawing.Line{P1: pt(1, 2), P2: pt(3, -4)},
		&drawing.Circle{Center: pt(1, 1), Radius: 2},
		&drawing.Arc{Center: pt(1, 1), Radius: 2, StartAngle: 300, EndAngle: 45},
		&drawing.Arc{Radius: 2, StartAngle: 10, EndAngle: 350},
		&drawing.Ellipse{Center: pt(-1, 1), MajorAxis: pt(2, 1), Ratio: 0.4, StartParam: 5, EndParam: 1},
		&drawing.Ellipse{MajorAxis: pt(0, 3), Ratio: 0.5, EndParam: 2 * math.Pi},
		&drawing.Polyline{Vertices: vs, Closed: true},
		&drawing.Polyline{Vertices: vs},
		&drawing.Hatch{Loops: [][]drawing.Vertex{vs, {{P: pt(9, 0), Bulge: 1}, {P: pt(8, 0), Bulge: 1}}}},
		&drawing.Spline{Degree: 1, ControlPoints: []drawing.Point{pt(0, 0), pt(1, 5)}, Knots: []float64{0, 0, 1, 1}},
	}
	for name, m := range matrices {
		for i, e := range entities {
			before := fmt.Sprintf("%+v", e)
			got := Transform(e, m)
			if got == nil {
				t.Errorf("%s, %T %d: nil", name, e, i)
				continue
			}
			// Compared with dense samples of the other: to about a step's
			// square, for the parameters differ.
			want, dense := points(e, 40), points(e, 1500)
			for i := range want {
				want[i] = m.Apply(want[i])
			}
			for i := range dense {
				dense[i] = m.Apply(dense[i])
			}
			if d := far(want, points(got, 1500)); d > 0.03 {
				t.Errorf("%s, %T %d: a point is %v away", name, e, i, d)
			}
			if d := far(points(got, 40), dense); d > 0.03 {
				t.Errorf("%s, %T %d: a point too many, %v away", name, e, i, d)
			}
			if after := fmt.Sprintf("%+v", e); after != before {
				t.Errorf("%s, %T: the original changed", name, e)
			}
			if n := cost(e, m); n != len(vertices(got)) {
				t.Errorf("%s, %T %d: cost %d, has %d", name, e, i, n, len(vertices(got)))
			}
		}
	}
}

func vertices(e drawing.Entity) []struct{} {
	n := 0
	switch e := e.(type) {
	case *drawing.Polyline:
		n = len(e.Vertices)
	case *drawing.Hatch:
		n = len(e.Loops)
		for _, l := range e.Loops {
			n += len(l)
		}
	case *drawing.Spline:
		n = len(e.ControlPoints) + len(e.Knots)
	}
	return make([]struct{}, n)
}

func TestTransformTypes(t *testing.T) {
	stretch, mirror := matrices["stretch"], matrices["mirror"]
	if _, ok := Transform(&drawing.Circle{Radius: 1}, stretch).(*drawing.Ellipse); !ok {
		t.Error("a stretched circle is no ellipse")
	}
	if c, ok := Transform(&drawing.Circle{Radius: 1}, mirror).(*drawing.Circle); !ok || math.Abs(c.Radius-2) > 1e-12 {
		t.Error("a mirrored circle is no circle")
	}
	p := Transform(&drawing.Polyline{Style: drawing.Style{LineWidth: 2}, Vertices: make([]drawing.Vertex, 2)}, mirror).(*drawing.Polyline)
	if math.Abs(p.LineWidth-4) > 1e-12 {
		t.Errorf("width %v, want 4", p.LineWidth)
	}
	big := Matrix{A: 1e300, D: 1e300}
	for _, e := range []drawing.Entity{
		&drawing.Line{P2: pt(1e30, 0)}, &drawing.Circle{Radius: 1e30}, &drawing.Arc{Radius: 1e30, EndAngle: 9},
		&drawing.Polyline{Vertices: []drawing.Vertex{{P: pt(1e30, 0)}}}, &drawing.Text{Height: 1e30, Value: "x"},
	} {
		if got := Transform(e, big); got != nil {
			t.Errorf("%T: %+v is not finite", e, got)
		}
	}
	for _, m := range []Matrix{{}, {A: 1}, {A: 1, D: math.NaN()}, {A: 1, D: 1, E: math.Inf(1)}} {
		if m.Valid() {
			t.Errorf("%+v is valid", m)
		}
	}
}

// box returns the corners of a text's box, taking width 1 per letter at
// height 1, from the left end of the baseline.
func box(t *drawing.Text) []drawing.Point {
	ws := t.WidthScale
	if ws == 0 {
		ws = 1
	}
	s, c := Sincos(t.Rotation)
	x := pt(c, s).Scale(ws * t.Height * float64(len(t.Value)))
	y := pt(-s, c).Add(pt(c, s).Scale(math.Tan(t.Oblique * math.Pi / 180))).Scale(t.Height)
	at := t.Insert
	if t.HAlign != 0 || t.VAlign != 0 {
		at = t.Align
	}
	at = at.Sub(x.Scale([]float64{0, 0.5, 1}[t.HAlign])).Sub(y.Scale([]float64{0, 0, 0.5, 1}[t.VAlign]))
	return []drawing.Point{at, at.Add(x), at.Add(x).Add(y), at.Add(y)}
}

func TestTransformText(t *testing.T) {
	for name, m := range matrices {
		for i := 0; i < 24; i++ {
			e := &drawing.Text{Insert: pt(1, 2), Align: pt(3, 1), Height: 2, WidthScale: 0.8, Rotation: float64(i) * 31, Value: "abc",
				HAlign: drawing.HAlign(i % 3), VAlign: drawing.VAlign(i / 3 % 4)}
			got := Transform(e, m).(*drawing.Text)
			want := box(e)
			for i := range want {
				want[i] = m.Apply(want[i])
			}
			if d := far(want, box(got)); d > 1e-9 {
				t.Errorf("%s, %+v: the box is %v off", name, *e, d)
			}
		}
	}
	// Slanted text is upright and leans the same way when mirrored.
	got := Transform(&drawing.Text{Height: 1, Oblique: 15, Value: "a"}, matrices["mirror x"]).(*drawing.Text)
	if got.Oblique != 15 || got.HAlign != drawing.AlignRight || got.Rotation != 0 {
		t.Errorf("mirrored: %+v", got)
	}
	// Fit text runs between its points in reading order.
	got = Transform(&drawing.Text{Align: pt(5, 0), Height: 1, HAlign: drawing.AlignFit, Value: "a"}, matrices["mirror x"]).(*drawing.Text)
	if got.Insert != pt(-5, 0) || got.Align != pt(0, 0) {
		t.Errorf("fit, mirrored: %+v", got)
	}
}

func line(st drawing.Style) Item {
	return Item{Kind: "LINE", Entity: &drawing.Line{Style: st, P2: pt(1, 0)}}
}

func put(name string, st drawing.Style, m Matrix) Item {
	return Item{Kind: "INSERT", Insert: &Insert{Block: name, Style: st, M: m}}
}

func TestLooks(t *testing.T) {
	byLayer := drawing.Style{ACI: drawing.ACIByLayer, Lineweight: drawing.LineweightByLayer}
	byBlock := drawing.Style{ACI: drawing.ACIByBlock, Lineweight: drawing.LineweightByBlock, Linetype: "ByBlock"}
	on := func(st drawing.Style, layer string) drawing.Style { st.Layer = layer; return st }
	red := drawing.Color{R: 255}
	layers := map[string]*drawing.Layer{
		"WALL": {Name: "Wall", ACI: 3, Color: drawing.ACIColor(3), Lineweight: 35, Linetype: "DASHED"},
		"TRUE": {Name: "True", Color: red, TrueColor: true},
		"0":    {Name: "0", ACI: 7, Color: drawing.ACIColor(7)},
		"ICE":  {Name: "Ice", ACI: 5, Color: drawing.ACIColor(5), Frozen: true},
	}
	own := drawing.Style{Layer: "Wall", ACI: 1, Color: red, Lineweight: 50, Linetype: "DOT"}
	for _, c := range []struct {
		name           string
		insert, entity drawing.Style
		want           drawing.Style
	}{
		{"its own", on(byLayer, "Wall"), on(own, "x"), on(own, "x")},
		{"layer 0", on(byLayer, "Wall"), byLayer, on(byLayer, "Wall")},
		{"layer 0 in an insert on layer 0", byLayer, byLayer, byLayer},
		{"ByBlock, insert explicit", own, byBlock, own},
		{"ByBlock, insert ByLayer, same layer", on(byLayer, "Wall"), on(byBlock, "WALL"), on(byLayer, "WALL")},
		{"ByBlock, insert ByLayer, other layer", on(byLayer, "Wall"), on(byBlock, "x"),
			drawing.Style{Layer: "x", ACI: 3, Color: drawing.ACIColor(3), Lineweight: 35, Linetype: "DASHED"}},
		{"ByBlock, insert ByLayer on a layer with a true colour", on(byLayer, "True"), on(byBlock, "x"),
			drawing.Style{Layer: "x", ACI: drawing.NearestACI(red), Color: red, TrueColor: true, Linetype: "Continuous"}},
		{"ByBlock, insert on a layer the file lacks", on(byLayer, "none"), on(byBlock, "x"),
			drawing.Style{Layer: "x", ACI: 7, Color: drawing.ACIColor(7), Linetype: "Continuous"}},
		{"ByBlock in an insert that is ByBlock", on(byBlock, "Wall"), on(byBlock, "x"), on(byBlock, "x")},
		{"frozen insert", on(byLayer, "Ice"), on(byLayer, "Wall"),
			drawing.Style{Layer: "Ice", ACI: 3, Color: drawing.ACIColor(3), Lineweight: 35, Linetype: "DASHED"}},
		{"layer 0 in a frozen insert", on(byLayer, "Ice"), byLayer, on(byLayer, "Ice")},
	} {
		x := Expander{Layers: layers, MaxEntities: 10, MaxVertices: 10, Blocks: map[string]*Block{"B": {Items: []Item{line(c.entity)}}}}
		in := put("b", c.insert, Identity)
		in.Insert.Attribs = []Item{line(c.entity)}
		es, err := x.Run(&Block{Items: []Item{in}})
		if err != nil || len(es) != 2 {
			t.Fatal(c.name, es, err)
		}
		for i, e := range es {
			if got := *e.EntityStyle(); got != c.want {
				t.Errorf("%s, %d:\n got %+v\nwant %+v", c.name, i, got, c.want)
			}
		}
	}
	// Layer 0 can be the frozen one.
	z := Expander{MaxEntities: 10, MaxVertices: 10, Blocks: map[string]*Block{"B": {Items: []Item{line(on(byLayer, "Wall")), line(byLayer)}}},
		Layers: map[string]*drawing.Layer{"WALL": layers["WALL"], "0": {Name: "0", Frozen: true}}}
	hidden, err := z.Run(&Block{Items: []Item{put("b", byLayer, Identity)}})
	if err != nil || hidden[0].EntityStyle().Layer != "" || hidden[0].EntityStyle().ACI != 3 || *hidden[1].EntityStyle() != byLayer {
		t.Errorf("on a frozen layer 0: %+v, %v", hidden[0], err)
	}
	// Nested: layer 0 and ByBlock go up through two inserts, and what an
	// outer frozen insert hides stays hidden.
	x := Expander{Layers: layers, MaxEntities: 10, MaxVertices: 10, Blocks: map[string]*Block{
		"IN":  {Items: []Item{line(byBlock)}},
		"OUT": {Items: []Item{put("in", byBlock, Identity), put("in", on(byLayer, "Wall"), Identity)}},
	}}
	es, err := x.Run(&Block{Items: []Item{put("out", own, Identity), put("out", on(byLayer, "Ice"), Identity)}})
	if err != nil || len(es) != 4 {
		t.Fatal(es, err)
	}
	if got := *es[0].EntityStyle(); got != own {
		t.Errorf("nested: %+v", got)
	}
	if got := *es[3].EntityStyle(); got.Layer != "Ice" || got.ACI != 3 {
		t.Errorf("nested in a frozen insert: %+v", got)
	}
}

func TestPlace(t *testing.T) {
	st := drawing.Style{}
	in := put("B", st, Matrix{A: 2, D: 2, E: 10})
	in.Insert.Cols, in.Insert.Rows, in.Insert.Col, in.Insert.Row = 2, 2, pt(100, 0), pt(0, 1000)
	x := Expander{MaxEntities: 99, MaxVertices: 99, Blocks: map[string]*Block{"B": {Base: pt(1, 0), Items: []Item{line(st)}}}}
	es, err := x.Run(&Block{Items: []Item{line(st), in, line(st)}})
	if err != nil {
		t.Fatal(err)
	}
	var got []drawing.Point
	for _, e := range es {
		got = append(got, e.(*drawing.Line).P1)
	}
	if want := []drawing.Point{pt(0, 0), pt(8, 0), pt(108, 0), pt(8, 1000), pt(108, 1000), pt(0, 0)}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestLimits(t *testing.T) {
	st := drawing.Style{}
	run := func(entities, vertices int, blocks map[string]*Block, top ...Item) (int, map[string]int, error) {
		var left Tally
		x := Expander{MaxEntities: entities, MaxVertices: vertices, Blocks: blocks, LeftOut: &left}
		es, err := x.Run(&Block{Items: top})
		return len(es), left.Map(), err
	}
	// 100 levels of ten inserts each, of a line, of nothing, and of only
	// something left out.
	for name, leaf := range map[string]*Block{"line": {Items: []Item{line(st)}}, "empty": {}, "left out": {LeftOut: Counts{{0, 1}}}} {
		blocks := map[string]*Block{"0": leaf}
		for i := 1; i <= 100; i++ {
			b := &Block{}
			for range 10 {
				b.Items = append(b.Items, put(fmt.Sprint(i-1), st, Identity))
			}
			blocks[fmt.Sprint(i)] = b
		}
		if name == "left out" {
			var left Tally
			left.ID("X")
			x := Expander{MaxEntities: 1000, MaxVertices: 1000, Blocks: blocks, LeftOut: &left}
			if _, err := x.Run(&Block{Items: []Item{put("100", st, Identity)}}); !errors.Is(err, ErrEntities) {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if _, _, err := run(1000, 1000, blocks, put("100", st, Identity)); !errors.Is(err, ErrEntities) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// An array of more copies than a 32-bit int holds.
	in := put("B", st, Identity)
	in.Insert.Cols, in.Insert.Rows = math.MaxInt32, math.MaxInt32
	if _, _, err := run(1000, 1000, map[string]*Block{"B": {Items: []Item{line(st)}}}, in); !errors.Is(err, ErrEntities) {
		t.Errorf("array: %v", err)
	}
	// Blocks that hold themselves.
	n, left, err := run(1000, 1000, map[string]*Block{
		"A": {Items: []Item{line(st), put("B", st, Identity)}}, "B": {Items: []Item{put("A", st, Identity), line(st)}},
	}, put("A", st, Identity))
	if n != 2 || left["INSERT"] != 1 || err != nil {
		t.Errorf("cycle: %d entities, %v, %v", n, left, err)
	}
	// A chain deeper than MaxDepth, and one just as deep.
	for _, depth := range []int{MaxDepth, MaxDepth + 1, 100_000} {
		blocks := map[string]*Block{"0": {Items: []Item{line(st)}}}
		for i := 1; i < depth; i++ {
			blocks[fmt.Sprint(i)] = &Block{Items: []Item{put(fmt.Sprint(i-1), st, Identity)}}
		}
		n, left, err := run(1e6, 1e6, blocks, put(fmt.Sprint(depth-1), st, Identity))
		if want := depth <= MaxDepth; err != nil || (n == 1) != want || (left["INSERT"] == 0) != want {
			t.Errorf("depth %d: %d entities, %v, %v", depth, n, left, err)
		}
	}
	// Vertices, also of arcs that become many under a stretch.
	round := Item{Entity: &drawing.Polyline{Vertices: []drawing.Vertex{{P: pt(0, 0), Bulge: 1}, {P: pt(1, 0), Bulge: 1}}, Closed: true}}
	blocks := map[string]*Block{"B": {Items: []Item{round}}}
	if _, _, err := run(99, 2, blocks, put("B", st, Identity)); err != nil {
		t.Error(err)
	}
	if _, _, err := run(99, 31, blocks, put("B", st, matrices["stretch"])); !errors.Is(err, ErrVertices) {
		t.Error(err)
	}
	if _, _, err := run(99, 32, blocks, put("B", st, matrices["stretch"])); err != nil {
		t.Error(err)
	}
	// Lines of text, none of which is kept.
	if _, _, err := run(9, 9, nil, Item{MText: &MText{Value: strings.Repeat("a\\P", 10), Height: 1, M: Identity}}); !errors.Is(err, ErrEntities) {
		t.Error(err)
	}
	// Missing blocks, scales of zero, and what is left in a block, per copy.
	var leftOut Tally
	id := leftOut.ID("RAY")
	twice := put("B", st, Identity)
	twice.Insert.Cols = 2
	x := Expander{MaxEntities: 99, MaxVertices: 99, LeftOut: &leftOut, Blocks: map[string]*Block{"B": {LeftOut: Counts{{id, 3}}}}}
	if _, err := x.Run(&Block{Items: []Item{put("none", st, Identity), put("B", st, Matrix{A: 1}), twice}}); err != nil {
		t.Error(err)
	}
	if got := fmt.Sprint(leftOut.Map()); got != "map[INSERT:2 RAY:6]" {
		t.Error(got)
	}
}

func TestTally(t *testing.T) {
	var a Tally
	if a.Map() != nil {
		t.Error("the zero Tally counts something")
	}
	for i := range 1000 {
		a.Add(fmt.Sprint("T", i))
	}
	a.Add("T0")
	if m := a.Map(); len(m) != maxKinds+1 || m["T0"] != 2 || m[Other] != 1000-maxKinds {
		t.Errorf("%d types, T0 %d, other %d", len(m), m["T0"], m[Other])
	}
	var c Counts
	for _, id := range []int{7, 3, 7} {
		c.Add(id)
	}
	if fmt.Sprint(c) != "[{7 2} {3 1}]" {
		t.Error(c)
	}
	a.addAll(Counts{{0, math.MaxInt}})
	if m := a.Map(); m["T0"] != math.MaxInt {
		t.Error("overflow", m["T0"])
	}
	(*Tally)(nil).Add("X")
}

func TestJoinedMatrix(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	f := func() float64 { return r.Float64()*20 - 10 }
	for range 100 {
		a, b, p := Matrix{f(), f(), f(), f(), f(), f()}, Matrix{f(), f(), f(), f(), f(), f()}, pt(f(), f())
		if d := a.Mul(b).Apply(p).Dist(a.Apply(b.Apply(p))); d > 1e-9 {
			t.Fatal(d)
		}
	}
}

// TestForFile: a plan with 1,500 trees of 8,000 points each is read whatever
// the program that wrote it, though a compressed DWG of it is some 100 KB.
func TestForFile(t *testing.T) {
	const e, v = 1 << 20, 1 << 24
	if _, vertices := ForFile(100<<10, e, v); vertices < 1500*8000 {
		t.Errorf("%d vertices for 100 KB", vertices)
	}
	if entities, vertices := ForFile(200, e, v); entities > 300000 || vertices > 3<<20 {
		t.Errorf("%d entities and %d vertices for 200 bytes", entities, vertices)
	}
	if entities, vertices := ForFile(1<<62, e, v); entities != e || vertices != v {
		t.Errorf("%d entities and %d vertices for a huge file", entities, vertices)
	}
}
