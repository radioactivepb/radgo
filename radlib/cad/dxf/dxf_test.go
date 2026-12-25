package dxf

import (
	"bytes"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

func sample() *drawing.Drawing {
	d := &drawing.Drawing{Units: drawing.Inches, Min: drawing.Point{}, Max: drawing.Point{X: 17, Y: 11}}
	d.EnsureLayer("WIRES", drawing.Color{R: 255})
	d.EnsureLayer("TEXT", drawing.Color{G: 255})
	d.EnsureLinetype(drawing.Linetype{Name: "DASHED", Description: "Dashed", Pattern: []float64{0.5, -0.25}})
	d.EnsureTextStyle(drawing.TextStyle{Name: "P2C_Arial", FontFile: "arial.ttf", Family: "Arial", Bold: true})
	w := drawing.Style{Layer: "WIRES", ACI: 1, Lineweight: 25}
	d.Entities = []drawing.Entity{
		&drawing.Line{Style: w, P1: drawing.Point{X: 1, Y: 1}, P2: drawing.Point{X: 5, Y: 1}},
		&drawing.Line{Style: drawing.Style{Layer: "WIRES", ACI: 5, Linetype: "DASHED", Hairline: true}, P1: drawing.Point{X: 1, Y: 2}, P2: drawing.Point{X: 5, Y: 2}},
		&drawing.Circle{Style: w, Center: drawing.Point{X: 8, Y: 5}, Radius: 1.5},
		&drawing.Arc{Style: w, Center: drawing.Point{X: 3, Y: 6}, Radius: 1, StartAngle: 30, EndAngle: 150},
		&drawing.Polyline{Style: w, Closed: true, Vertices: []drawing.Vertex{{P: drawing.Point{X: 10, Y: 1}}, {P: drawing.Point{X: 12, Y: 1}, Bulge: 0.5}, {P: drawing.Point{X: 12, Y: 3}}}},
		&drawing.Ellipse{Style: w, Center: drawing.Point{X: 14, Y: 8}, MajorAxis: drawing.Point{X: 2}, Ratio: 0.5, StartParam: 0, EndParam: 2 * math.Pi},
		&drawing.Spline{Style: w, Degree: 3, ControlPoints: []drawing.Point{{X: 1, Y: 8}, {X: 2, Y: 10}, {X: 3, Y: 7}, {X: 4, Y: 9}}, Knots: []float64{0, 0, 0, 0, 1, 1, 1, 1}},
		&drawing.Text{Style: drawing.Style{Layer: "TEXT", ACI: 3}, Insert: drawing.Point{X: 1, Y: 4}, Height: 0.125, Value: "MOTOR M1 480V ±5% Ω", TextStyle: "P2C_Arial", WidthScale: 0.9},
		&drawing.Text{Style: drawing.Style{Layer: "TEXT", ACI: 3}, Insert: drawing.Point{X: 6, Y: 4}, Align: drawing.Point{X: 6, Y: 4}, Height: 0.1, Rotation: 90, Value: "TB1-14", HAlign: drawing.AlignCenter},
		&drawing.Hatch{Style: drawing.Style{Layer: "WIRES", ACI: 1}, Loops: [][]drawing.Vertex{
			{{P: drawing.Point{X: 0, Y: 0}}, {P: drawing.Point{X: 1, Y: 0}}, {P: drawing.Point{X: 1, Y: 1}}, {P: drawing.Point{X: 0, Y: 1}}},
			{{P: drawing.Point{X: 0.25, Y: 0.25}}, {P: drawing.Point{X: 0.75, Y: 0.25}, Bulge: 1}, {P: drawing.Point{X: 0.25, Y: 0.75}}},
		}},
	}
	return d
}

// normalize maps what Write leaves implicit to what Read reports.
func normalize(d *drawing.Drawing) {
	for _, e := range d.Entities {
		st := e.EntityStyle()
		if st.Layer == "0" {
			st.Layer = ""
		}
		st.Color = drawing.Color{}
		st.TrueColor = false
		switch t := e.(type) {
		case *drawing.Text:
			if t.WidthScale == 1 {
				t.WidthScale = 0
			}
		case *drawing.Arc:
			t.StartAngle = math.Mod(t.StartAngle+360, 360)
			t.EndAngle = math.Mod(t.EndAngle+360, 360)
		}
	}
	for i := range d.Layers {
		d.Layers[i].ACI = drawing.NearestACI(d.Layers[i].Color)
		d.Layers[i].Color = drawing.ACIColor(d.Layers[i].ACI)
	}
}

func TestRoundTrip(t *testing.T) {
	for _, v := range []Version{R2000, R2004, R2007, R2010, R2013, R2018} {
		d := sample()
		var buf bytes.Buffer
		if err := Write(&buf, d, &WriteOptions{Version: v}); err != nil {
			t.Fatal(v, err)
		}
		got, err := Read(&buf, nil)
		if err != nil {
			t.Fatal(v, err)
		}
		want := sample()
		normalize(want)
		normalize(got)
		want.TextStyles[0].FontFile = "arialbd.ttf" // the bold face's
		// Layer "0" is added by the writer.
		if len(got.Layers) > 0 && got.Layers[0].Name == "0" {
			got.Layers = got.Layers[1:]
		}
		if !reflect.DeepEqual(got.Layers, want.Layers) {
			t.Errorf("%s layers: got %+v want %+v", v, got.Layers, want.Layers)
		}
		if !reflect.DeepEqual(got.Linetypes, want.Linetypes) || !reflect.DeepEqual(got.TextStyles, want.TextStyles) {
			t.Errorf("%s tables: got %+v %+v", v, got.Linetypes, got.TextStyles)
		}
		if got.Units != want.Units || got.Max != want.Max {
			t.Errorf("%s header: units %v max %v", v, got.Units, got.Max)
		}
		if len(got.Entities) != len(want.Entities) {
			t.Fatalf("%s: %d entities, want %d", v, len(got.Entities), len(want.Entities))
		}
		for i := range want.Entities {
			if !reflect.DeepEqual(got.Entities[i], want.Entities[i]) {
				t.Errorf("%s entity %d:\n got %+v\nwant %+v", v, i, got.Entities[i], want.Entities[i])
			}
		}
	}
}

func TestWriteErrors(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Line{P2: drawing.Point{X: math.NaN()}}}}
	if err := Write(&bytes.Buffer{}, d, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("NaN: %v", err)
	}
	if err := Write(&bytes.Buffer{}, &drawing.Drawing{}, &WriteOptions{Version: "AC1009"}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("version: %v", err)
	}
	if err := Write(&bytes.Buffer{}, &drawing.Drawing{Entities: []drawing.Entity{nil}}, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("nil entity: %v", err)
	}
}

func TestReadLimits(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, sample(), nil); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	if _, err := Read(bytes.NewReader(b), &ReadOptions{MaxEntities: 3}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxEntities: %v", err)
	}
	if _, err := Read(bytes.NewReader(b), &ReadOptions{MaxVertices: 5}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxVertices: %v", err)
	}
	long := "  0\nSECTION\n  2\nENTITIES\n  0\nTEXT\n  1\n" + strings.Repeat("x", 300) + "\n  0\nENDSEC\n  0\nEOF\n"
	if _, err := Read(strings.NewReader(long), &ReadOptions{MaxLineLength: 100}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxLineLength: %v", err)
	}
	var se *SyntaxError
	if _, err := Read(strings.NewReader("  0\nSECTION\nxx\nHEADER\n"), nil); !errors.As(err, &se) {
		t.Errorf("syntax: %v", err)
	}
	if _, err := Read(strings.NewReader("AutoCAD Binary DXF\r\n\x1a\x00"), nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("binary: %v", err)
	}
}

func TestReadText(t *testing.T) {
	// An R2000 file in code page 1252 with an escape and control codes.
	in := "  0\nSECTION\n  2\nHEADER\n  9\n$ACADVER\n  1\nAC1015\n  9\n$DWGCODEPAGE\n  3\nANSI_1252\n  0\nENDSEC\n" +
		"  0\nSECTION\n  2\nENTITIES\n  0\nTEXT\n  8\n0\n 10\n1\n 20\n2\n 40\n0.2\n  1\n\xb5F 45%%d \\U+03A9 %%p1 100%%%\n  0\nENDSEC\n  0\nEOF\n"
	d, err := Read(strings.NewReader(in), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Entities[0].(*drawing.Text).Value; got != "µF 45° Ω ±1 100%" {
		t.Errorf("got %q", got)
	}
}

// ezdxfPython returns the Python interpreter named by DXF_EZDXF ("1"
// means python3), or skips the test.
func ezdxfPython(t *testing.T) string {
	t.Helper()
	py := os.Getenv("DXF_EZDXF")
	if py == "" {
		t.Skip("set DXF_EZDXF=1 (or to a Python with ezdxf) to run the ezdxf audit")
	}
	if py == "1" {
		py = "python3"
	}
	return py
}

// TestEzdxfAudit checks Write's output with ezdxf's auditor. Set
// DXF_EZDXF=1 with Python 3 and ezdxf installed (pip install ezdxf).
func TestEzdxfAudit(t *testing.T) {
	py := ezdxfPython(t)
	dir := t.TempDir()
	for _, v := range []Version{R2000, R2004, R2007, R2010, R2013, R2018} {
		p := filepath.Join(dir, string(v)+".dxf")
		if err := WriteFile(p, sample(), &WriteOptions{Version: v}); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(py, "-I", "-c", `
import sys, ezdxf
doc = ezdxf.readfile(sys.argv[1])
a = doc.audit()
print(len(a.errors), len(a.fixes))
for e in a.errors: print(e.message)
for e in a.fixes: print(e.message)
sys.exit(1 if a.errors or a.fixes else 0)`, p).CombinedOutput()
		if err != nil {
			t.Errorf("%s: %v\n%s", v, err, out)
		}
	}
}

func FuzzRead(f *testing.F) {
	var buf bytes.Buffer
	Write(&buf, sample(), &WriteOptions{Version: R2000})
	f.Add(buf.Bytes())
	var sheets bytes.Buffer
	Write(&sheets, sheetDrawing(drawing.Inches), &WriteOptions{Version: R2000})
	f.Add(sheets.Bytes())
	f.Add([]byte("  0\nSECTION\n  2\nENTITIES\n  0\nHATCH\n 91\n2\n 92\n2\n 93\n5\n  0\nEOF\n"))
	f.Add([]byte("  0\nSECTION\n  2\nENTITIES\n  0\nARC\n 10\n1\n 40\n2\n 50\n30\n 51\n10\n210\n0.3\n220\n-0.2\n230\n0.9\n  0\nELLIPSE\n 11\n4\n 40\n0.5\n 42\n1\n230\n-1\n  0\nEOF\n"))
	f.Add([]byte("0\nSECTION\n2\nTABLES\n0\nTABLE\n2\nLAYER\n0\nLAYER\n2\nA\n70\n5\n62\n-7\n420\n255\n6\nD\n290\n0\n370\n26\n0\nLAYER\n2\n0\n70\nx\n62\n300\n370\n-1\n0\nLTYPE\n2\nD\n49\n1\n0\nEOF\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		d, err := Read(bytes.NewReader(b), &ReadOptions{MaxEntities: 1000, MaxVertices: 10000})
		if err != nil {
			return
		}
		// The layers can be written, and read back the same once they
		// went through Write.
		tables := &drawing.Drawing{Layers: d.Layers, Linetypes: d.Linetypes}
		var gen [2][]drawing.Layer
		for i := range gen {
			var buf bytes.Buffer
			if err := Write(&buf, tables, nil); err != nil {
				t.Fatal(err)
			}
			g, err := Read(&buf, nil)
			if err != nil {
				t.Fatal(err)
			}
			tables, gen[i] = &drawing.Drawing{Layers: g.Layers, Linetypes: g.Linetypes}, g.Layers
		}
		if !reflect.DeepEqual(gen[0], gen[1]) {
			t.Fatalf("layers\n%+v\nthen\n%+v", gen[0], gen[1])
		}
		if len(d.Layouts) == 0 {
			return
		}
		var buf bytes.Buffer
		if err := Write(&buf, &drawing.Drawing{Units: d.Units, Layouts: d.Layouts}, &WriteOptions{Version: R2000}); err != nil {
			t.Fatal(err)
		}
		if g, err := Read(&buf, nil); err != nil || len(g.Layouts) != len(d.Layouts) {
			t.Fatalf("%d sheets, want %d: %v", len(g.Layouts), len(d.Layouts), err)
		}
	})
}
