package dwg

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/cad/drawing"
)

func sampleDrawing() *drawing.Drawing {
	d := &drawing.Drawing{Units: drawing.Millimeters}
	d.EnsureLayer("WIRES", drawing.Color{R: 255})
	d.EnsureLinetype(drawing.Linetype{Name: "P2C_DASH1", Description: "dash", Pattern: []float64{2, -1}})
	d.EnsureTextStyle(drawing.TextStyle{Name: "P2C_Arial_Bold", FontFile: "arialbd.ttf", Family: "Arial", Bold: true})
	st := drawing.Style{Layer: "WIRES", ACI: 1, Lineweight: 25}
	tc := drawing.Style{Layer: "0", ACI: 5, TrueColor: true, Color: drawing.Color{R: 10, G: 20, B: 30}, Linetype: "P2C_DASH1"}
	d.Entities = []drawing.Entity{
		&drawing.Line{Style: st, P1: drawing.Point{X: 0, Y: 0}, P2: drawing.Point{X: 100, Y: 0}},
		&drawing.Line{Style: tc, P1: drawing.Point{X: 0, Y: 5}, P2: drawing.Point{X: 100, Y: 5}},
		&drawing.Polyline{Style: st, Vertices: []drawing.Vertex{{P: drawing.Point{X: 0, Y: 10}}, {P: drawing.Point{X: 50, Y: 10}, Bulge: 0.5}, {P: drawing.Point{X: 50, Y: 40}}}},
		&drawing.Polyline{Style: st, Closed: true, Vertices: []drawing.Vertex{{P: drawing.Point{X: 1, Y: 1}}, {P: drawing.Point{X: 2, Y: 1}}, {P: drawing.Point{X: 2, Y: 2}}}},
		&drawing.Arc{Style: st, Center: drawing.Point{X: 10, Y: 10}, Radius: 5, StartAngle: 0, EndAngle: 120},
		&drawing.Circle{Style: st, Center: drawing.Point{X: 30, Y: 30}, Radius: 2.5},
		&drawing.Ellipse{Style: st, Center: drawing.Point{X: 60, Y: 60}, MajorAxis: drawing.Point{X: 10}, Ratio: 0.5, EndParam: 6.283185307179586},
		&drawing.Spline{Style: st, Degree: 3, ControlPoints: []drawing.Point{{X: 0, Y: 0}, {X: 1, Y: 2}, {X: 3, Y: 2}, {X: 4, Y: 0}}, Knots: []float64{0, 0, 0, 0, 1, 1, 1, 1}},
		&drawing.Text{Style: st, Insert: drawing.Point{X: 5, Y: 50}, Height: 2.5, Value: "TERMINAL X1:12 ÄÖÜ µ €", TextStyle: "P2C_Arial_Bold", WidthScale: 1},
		&drawing.Text{Style: st, Insert: drawing.Point{X: 5, Y: 60}, Align: drawing.Point{X: 20, Y: 60}, Height: 2.5, Rotation: 90, Value: "K1 ↯ 230V", WidthScale: 0.8, Oblique: 15, HAlign: drawing.AlignCenter},
		&drawing.Hatch{Style: st, Loops: [][]drawing.Vertex{{{P: drawing.Point{X: 70, Y: 70}}, {P: drawing.Point{X: 72, Y: 70}, Bulge: 1}, {P: drawing.Point{X: 70, Y: 70}}}}},
	}
	return d
}

func TestWriterOutputValidates(t *testing.T) {
	for _, d := range []*drawing.Drawing{{}, sampleDrawing()} {
		var buf bytes.Buffer
		if err := Write(&buf, d, nil); err != nil {
			t.Fatal(err)
		}
		rep, err := checkFile(buf.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range rep.problems {
			t.Error(p)
		}
		if rep.dangling != 0 {
			t.Errorf("%d dangling handle references", rep.dangling)
		}
		if rep.seed != rep.maxH+1 {
			t.Errorf("HANDSEED %X, max handle %X", rep.seed, rep.maxH)
		}
		t.Logf("%d bytes, %d objects, types %v", buf.Len(), rep.objects, rep.byType)
	}
}

// TestCheckFiles validates arbitrary R2000 files, e.g. CLI output:
// DWG_CHECK_FILES="a.dwg b.dwg" go test ./cad/dwg -run TestCheckFiles -v
func TestCheckFiles(t *testing.T) {
	list := strings.Fields(os.Getenv("DWG_CHECK_FILES"))
	if len(list) == 0 {
		t.Skip("set DWG_CHECK_FILES")
	}
	for _, f := range list {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		rep, err := checkFile(data)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for _, p := range rep.problems {
			t.Errorf("%s: %s", f, p)
		}
		if rep.dangling != 0 {
			t.Errorf("%s: %d dangling references", f, rep.dangling)
		}
		t.Logf("%s: %d objects ok", f, rep.objects)
	}
}

func TestWriteDeterministic(t *testing.T) {
	opt := &Options{Time: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)}
	var a, b bytes.Buffer
	if err := Write(&a, sampleDrawing(), opt); err != nil {
		t.Fatal(err)
	}
	if err := Write(&b, sampleDrawing(), opt); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Error("same input and time gave different files")
	}
}

func TestWriteErrors(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Circle{Radius: math.Inf(1)}}}
	if err := Write(io.Discard, d, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("Inf: %v", err)
	}
}
