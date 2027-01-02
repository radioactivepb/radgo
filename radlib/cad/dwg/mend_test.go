package dwg_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dwg"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// badDrawing returns a drawing with entities, names and strings that a file
// can't hold, among others that it can.
func badDrawing(r *rand.Rand) *drawing.Drawing {
	pick := func(s ...float64) float64 { return s[r.IntN(len(s))] }
	num := func() float64 { return pick(0, 1, -1, 2.5, 1e-12, 1e9, -720, 360, r.Float64()*100) }
	pt := func() drawing.Point { return drawing.Point{X: num(), Y: num()} }
	name := func() string {
		return []string{"", " ", "0", "Wall", "wall", " wall ", "a<b", "a>b", "^", "Ä", "ByLayer", "Standard",
			"\x01", strings.Repeat("n", 300), strings.Repeat("n", 254) + "^x", strings.Repeat("ä", 200), strings.Repeat("😀", 70)}[r.IntN(17)]
	}
	verts := func() (vs []drawing.Vertex) {
		for range r.IntN(5) {
			vs = append(vs, drawing.Vertex{P: pt(), Bulge: pick(0, 0, 1, -0.5)})
		}
		return vs
	}
	d := &drawing.Drawing{Units: drawing.Units(r.IntN(3))}
	for range r.IntN(5) {
		d.Layers = append(d.Layers, drawing.Layer{Name: name(), ACI: r.IntN(300), Linetype: name()})
		d.TextStyles = append(d.TextStyles, drawing.TextStyle{Name: name(), FontFile: strings.Repeat("f", r.IntN(2)*400)})
		lt := drawing.Linetype{Name: name(), Description: strings.Repeat("d", r.IntN(2)*40000)}
		for range r.IntN(3) * r.IntN(200) {
			lt.Pattern = append(lt.Pattern, pick(0, 1, -1))
		}
		d.Linetypes = append(d.Linetypes, lt)
	}
	for range r.IntN(12) {
		st := drawing.Style{Layer: name(), Linetype: name(), ACI: r.IntN(300) - 5}
		var e drawing.Entity
		switch r.IntN(8) {
		case 0:
			e = &drawing.Line{Style: st, P1: pt(), P2: pt()}
		case 1:
			e = &drawing.Circle{Style: st, Center: pt(), Radius: num()}
		case 2:
			e = &drawing.Arc{Style: st, Center: pt(), Radius: num(), StartAngle: num(), EndAngle: num()}
		case 3:
			e = &drawing.Polyline{Style: st, Vertices: verts(), Closed: r.IntN(2) == 0}
		case 4:
			e = &drawing.Ellipse{Style: st, Center: pt(), MajorAxis: pt(), Ratio: num(), StartParam: num(), EndParam: num()}
		case 5:
			s := &drawing.Spline{Style: st, Degree: r.IntN(4)}
			for k := range r.IntN(5) {
				s.ControlPoints = append(s.ControlPoints, pt())
				s.Knots = append(s.Knots, float64(k/2))
			}
			for range s.Degree + r.IntN(2) {
				s.Knots = append(s.Knots, pick(2, 2, 2, 1))
			}
			e = s
		case 6:
			e = &drawing.Text{Style: st, Insert: pt(), Align: pt(), Height: pick(-1, 0, 1, 2), WidthScale: pick(-1, 0, 1, 2),
				Value: strings.Repeat([]string{"", " ", "a", "ö", "a^b"}[r.IntN(5)], 1+r.IntN(2)*40000), TextStyle: name(),
				HAlign: drawing.HAlign(r.IntN(9) - 2), VAlign: drawing.VAlign(r.IntN(7) - 2)}
		case 7:
			h := &drawing.Hatch{Style: st}
			for range r.IntN(4) {
				h.Loops = append(h.Loops, verts())
			}
			e = h
		}
		d.Entities = append(d.Entities, e)
	}
	return d
}

// What dxf.Write writes, dwg.Write writes with Mend: the same entities, on
// the same layers, and as many left out.
func TestMendIsDXF(t *testing.T) {
	versions := []string{"R2000", "R2004", "R2007", "R2010", "R2013", "R2018"}
	n := 1500
	if testing.Short() {
		n = 150
	} else if testutil.RaceEnabled {
		n = 300 // one goroutine; all of them run without -race
	}
	left, refused := 0, 0
	for seed := range n {
		d := badDrawing(rand.New(rand.NewPCG(uint64(seed), 1)))
		before := badDrawing(rand.New(rand.NewPCG(uint64(seed), 1)))
		v := versions[seed%len(versions)]
		var asDXF, asDWG bytes.Buffer
		skippedDXF, skipped := map[string]int{"old": 1}, map[string]int{"old": 1}
		dxfErr := dxf.Write(&asDXF, d, &dxf.WriteOptions{Version: dxf.Version(v), Skipped: &skippedDXF})
		err := dwg.Write(&asDWG, d, &dwg.Options{Version: dwg.Version(v), Mend: true, Skipped: &skipped})
		if dxfErr != nil || err != nil {
			t.Fatalf("%d, %s: DXF %v, DWG %v", seed, v, dxfErr, err)
		}
		if !maps.Equal(skipped, skippedDXF) || len(skipped) == 0 && skipped != nil {
			t.Errorf("%d, %s: %v left out, in DXF %v", seed, v, skipped, skippedDXF)
		}
		if !reflect.DeepEqual(d, before) {
			t.Fatalf("%d, %s: Write changed the drawing", seed, v)
		}
		for _, k := range skipped {
			left += k
		}
		if dwg.Write(io.Discard, d, &dwg.Options{Version: dwg.Version(v)}) != nil {
			refused++
		}
		a, err := dxf.Read(&asDXF, nil)
		if err != nil {
			t.Fatal(err)
		}
		b, err := dwg.Read(&asDWG, nil)
		if err != nil {
			t.Fatalf("%d, %s: %v", seed, v, err)
		}
		for _, d := range []*drawing.Drawing{a, b} {
			for _, e := range d.Entities {
				if e, ok := e.(*drawing.Text); ok { // DWG works these out
					e.Insert, e.WidthScale = drawing.Point{}, 0
					e.TextStyle = strings.ToUpper(e.TextStyle) // as in the table there
					if e.HAlign == 3 || e.HAlign == drawing.AlignFit {
						e.Height, e.Rotation = 0, 0
					}
				}
			}
		}
		if len(a.Entities) != len(b.Entities) {
			t.Fatalf("%d, %s: %d entities, in DXF %d", seed, v, len(b.Entities), len(a.Entities))
		}
		for i := range a.Entities {
			if x, y := short(a.Entities[i]), short(b.Entities[i]); x != y {
				t.Errorf("%d, %s: entity %d:\nDXF %s\nDWG %s", seed, v, i, x, y)
			}
		}
		if x, y := tables(a), tables(b); x != y {
			t.Errorf("%d, %s:\nDXF %s\nDWG %s", seed, v, x, y)
		}
	}
	if left == 0 || refused < n/2 {
		t.Errorf("%d entities left out, %d of %d drawings refused without Mend", left, refused, n)
	}
}

// short is an entity as text, with its numbers rounded.
func short(e drawing.Entity) string {
	v := reflect.New(reflect.TypeOf(e).Elem())
	v.Elem().Set(reflect.ValueOf(e).Elem())
	var walk func(v reflect.Value) string
	walk = func(v reflect.Value) string {
		switch v.Kind() {
		case reflect.Float64:
			return fmt.Sprintf("%.6g", v.Float()+0)
		case reflect.Struct:
			s := ""
			for i := range v.NumField() {
				s += v.Type().Field(i).Name + ":" + walk(v.Field(i)) + " "
			}
			return "{" + s + "}"
		case reflect.Slice:
			s := ""
			for i := range v.Len() {
				s += walk(v.Index(i)) + " "
			}
			return "[" + s + "]"
		}
		return fmt.Sprintf("%v", v.Interface())
	}
	return v.Type().String() + walk(v.Elem())
}

// tables names the table entries of d.
func tables(d *drawing.Drawing) string {
	var s strings.Builder
	for _, l := range d.Layers {
		fmt.Fprintf(&s, "layer %q %q; ", l.Name, l.Linetype)
	}
	for _, l := range d.Linetypes {
		fmt.Fprintf(&s, "linetype %q %q %v; ", l.Name, l.Description, l.Pattern)
	}
	for _, l := range d.TextStyles {
		fmt.Fprintf(&s, "style %q %q; ", l.Name, l.FontFile)
	}
	return s.String()
}

func TestMendRefuses(t *testing.T) {
	line := &drawing.Line{P2: drawing.Point{X: 1}}
	circle := &drawing.Circle{}
	for name, c := range map[string]struct {
		d *drawing.Drawing
		o dwg.Options
	}{
		"NaN":              {&drawing.Drawing{Entities: []drawing.Entity{&drawing.Circle{Radius: math.NaN()}}}, dwg.Options{}},
		"nil":              {&drawing.Drawing{Entities: []drawing.Entity{line, nil}}, dwg.Options{}},
		"typed nil":        {&drawing.Drawing{Entities: []drawing.Entity{(*drawing.Line)(nil)}}, dwg.Options{}},
		"negative width":   {&drawing.Drawing{Entities: []drawing.Entity{&drawing.Polyline{Style: drawing.Style{LineWidth: -1}}}}, dwg.Options{}},
		"negative height":  {&drawing.Drawing{}, dwg.Options{TextHeight: -1}},
		"NaN height":       {&drawing.Drawing{}, dwg.Options{TextHeight: math.NaN()}},
		"infinite pattern": {&drawing.Drawing{Linetypes: []drawing.Linetype{{Name: "a", Pattern: []float64{math.Inf(1)}}}}, dwg.Options{}},
	} {
		c.d.Entities = append(c.d.Entities, circle)
		skipped := map[string]int{"old": 1}
		c.o.Mend, c.o.Skipped = true, &skipped
		if err := dwg.Write(io.Discard, c.d, &c.o); !errors.Is(err, dwg.ErrInvalid) || skipped["old"] != 1 {
			t.Errorf("%s: %v, %v", name, err, skipped)
		}
	}
}

func TestMendFile(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Circle{}, &drawing.Circle{}, &drawing.Text{Value: "a"}}}
	path := filepath.Join(t.TempDir(), "a.dwg")
	if err := dwg.WriteFile(path, d, nil); !errors.Is(err, dwg.ErrInvalid) {
		t.Errorf("without Mend: %v", err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("there is a file")
	}
	for _, h := range []float64{0, 7} {
		var skipped map[string]int
		if err := dwg.WriteFile(path, d, &dwg.Options{Mend: true, TextHeight: h, Skipped: &skipped}); err != nil || skipped["CIRCLE"] != 2 || len(skipped) != 1 {
			t.Fatal(err, skipped)
		}
		got, err := dwg.ReadFile(path, nil)
		if err != nil || len(got.Entities) != 1 || got.Entities[0].(*drawing.Text).Height != map[float64]float64{0: 2.5, 7: 7}[h] {
			t.Errorf("height %v: %v, %v", h, err, got)
		}
	}
}
