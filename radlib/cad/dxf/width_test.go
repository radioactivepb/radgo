package dxf

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dwg"
)

func widePolyline(width float64) *drawing.Drawing {
	return &drawing.Drawing{Entities: []drawing.Entity{&drawing.Polyline{
		Style:    drawing.Style{ACI: 3, LineWidth: width},
		Vertices: []drawing.Vertex{{P: drawing.Point{X: 1, Y: 1}}, {P: drawing.Point{X: 5, Y: 1}, Bulge: 0.5}, {P: drawing.Point{X: 5, Y: 4}}},
	}}}
}

// TestPolylineWidth: the constant width goes through a DXF file and a DWG
// file alike (#356).
func TestPolylineWidth(t *testing.T) {
	for _, width := range []float64{0, 1e-9, 0.125, 3.5, 1e6} {
		for _, v := range []Version{R2000, R2004, R2018} {
			var a, b bytes.Buffer
			if err := Write(&a, widePolyline(width), &WriteOptions{Version: v}); err != nil {
				t.Fatal(err)
			}
			if err := dwg.Write(&b, widePolyline(width), nil); err != nil {
				t.Fatal(err)
			}
			fromDXF, err := Read(&a, nil)
			if err != nil {
				t.Fatal(err)
			}
			fromDWG, err := dwg.Read(&b, nil)
			if err != nil {
				t.Fatal(err)
			}
			x, w := fromDXF.Entities[0].EntityStyle().LineWidth, fromDWG.Entities[0].EntityStyle().LineWidth
			if x != width || w != width {
				t.Errorf("%s: width %v reads %v from DXF and %v from DWG", v, width, x, w)
			}
		}
	}
}

func TestPolylineWidthInvalid(t *testing.T) {
	for _, width := range []float64{-1, math.Inf(1), math.NaN()} {
		if err := Write(&bytes.Buffer{}, widePolyline(width), nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("DXF, width %v: %v, want ErrInvalid", width, err)
		}
		if err := dwg.Write(&bytes.Buffer{}, widePolyline(width), nil); !errors.Is(err, dwg.ErrInvalid) {
			t.Errorf("DWG, width %v: %v, want ErrInvalid", width, err)
		}
	}
	// A width of 0 is written one way.
	var a, b bytes.Buffer
	if err := errors.Join(Write(&a, widePolyline(0), nil), Write(&b, widePolyline(math.Copysign(0, -1)), nil)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) || !strings.Contains(a.String(), " 43\n0.0\n 10\n1") {
		t.Error("widths 0 and -0 give different files, or no group 43 of 0.0")
	}
	// Other entities have no width.
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Line{Style: drawing.Style{LineWidth: -1}, P2: drawing.Point{X: 1}}}}
	if err := Write(&bytes.Buffer{}, d, nil); err != nil {
		t.Errorf("a LINE with a negative width: %v", err)
	}
}

// TestReadPolylineWidth: widths at the vertices count before the constant
// one, and only as one width when they are all the same.
func TestReadPolylineWidth(t *testing.T) {
	v := func(x int, widths string) string { return fmt.Sprintf(" 10\n%d\n 20\n0\n%s", x, widths) }
	const both = " 40\n2\n 41\n2\n"
	for _, c := range []struct {
		name, body string
		want       float64
	}{
		{"none", v(0, "") + v(1, ""), 0},
		{"constant", " 43\n1.5\n" + v(0, "") + v(1, ""), 1.5},
		{"negative", " 43\n-1.5\n" + v(0, "") + v(1, ""), 0},
		{"same at each vertex", v(0, both) + v(1, both), 2},
		{"at one vertex only", " 43\n1.5\n" + v(0, both) + v(1, ""), 0},
		{"tapered", " 43\n1.5\n" + v(0, " 40\n2\n 41\n1\n") + v(1, both), 0},
		{"zero at each vertex", " 43\n1.5\n" + v(0, " 40\n0\n 41\n0\n") + v(1, " 40\n0\n 41\n0\n"), 0},
	} {
		es := readEntities(t, "  0\nLWPOLYLINE\n 90\n2\n 70\n0\n"+c.body)
		if got := es[0].EntityStyle().LineWidth; got != c.want {
			t.Errorf("%s: width %v, want %v", c.name, got, c.want)
		}
	}
}
