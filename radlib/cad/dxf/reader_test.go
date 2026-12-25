package dxf

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

func TestReadTableEntriesAreBounded(t *testing.T) {
	// Every table entry costs memory, and the Ensure* methods search a
	// slice, so a file of many layers was quadratic: entries count
	// against MaxVertices.
	var b strings.Builder
	b.WriteString("  0\nSECTION\n  2\nTABLES\n  0\nTABLE\n  2\nLAYER\n")
	for i := 0; i < 60000; i++ {
		fmt.Fprintf(&b, "  0\nLAYER\n  2\nL%d\n 62\n1\n", i)
	}
	b.WriteString("  0\nENDTAB\n  0\nENDSEC\n  0\nEOF\n")
	if _, err := Read(strings.NewReader(b.String()), &ReadOptions{MaxVertices: 50000}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("got %v", err)
	}
	d, err := Read(strings.NewReader(b.String()), nil)
	if err != nil || len(d.Layers) != 60000 {
		t.Errorf("default limits: %v, %d layers", err, len(d.Layers))
	}
}

func TestReadRecordSizeIsBounded(t *testing.T) {
	// One record with endless groups (here in HEADER, whose variables are
	// groups of one record) was kept whole.
	var b strings.Builder
	b.WriteString("  0\nSECTION\n  2\nHEADER\n")
	for i := 0; i < 20000; i++ {
		b.WriteString("  9\n$X\n 70\n1\n")
	}
	b.WriteString("  0\nENDSEC\n  0\nEOF\n")
	if _, err := Read(strings.NewReader(b.String()), &ReadOptions{MaxVertices: 10}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("got %v", err)
	}
}

func TestReadSkippedRecordsAreNotKept(t *testing.T) {
	// A huge record of an unmodelled type is read and dropped, so it
	// cannot trip the record limit.
	var b strings.Builder
	b.WriteString("  0\nSECTION\n  2\nENTITIES\n  0\nINSERT\n")
	for i := 0; i < 20000; i++ {
		b.WriteString(" 10\n1\n")
	}
	b.WriteString("  0\nENDSEC\n  0\nEOF\n")
	if _, err := Read(strings.NewReader(b.String()), &ReadOptions{MaxVertices: 10}); err != nil {
		t.Errorf("got %v", err)
	}
}

func TestReadDuplicateTableNames(t *testing.T) {
	// A repeated layer, linetype or style name is kept once.
	in := "  0\nSECTION\n  2\nTABLES\n  0\nTABLE\n  2\nLAYER\n"
	for i := 0; i < 3; i++ {
		in += "  0\nLAYER\n  2\nA\n  0\nLAYER\n  2\nB\n  0\nLTYPE\n  2\nD\n  0\nSTYLE\n  2\nS\n"
	}
	in += "  0\nENDTAB\n  0\nENDSEC\n  0\nEOF\n"
	d, err := Read(strings.NewReader(in), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Layers) != 2 || len(d.Linetypes) != 1 || len(d.TextStyles) != 1 {
		t.Errorf("layers %v linetypes %v styles %v", d.Layers, d.Linetypes, d.TextStyles)
	}
}

func TestReadRecordLimitFitsRichPolylines(t *testing.T) {
	// An LWPOLYLINE vertex with a bulge and widths is five groups
	// (10, 20, 40, 41, 42); a polyline at the vertex limit must read.
	const n = 5000
	var b strings.Builder
	b.WriteString("  0\nSECTION\n  2\nENTITIES\n  0\nLWPOLYLINE\n 90\n5000\n 70\n0\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, " 10\n%d\n 20\n0\n 40\n0.1\n 41\n0.1\n 42\n0.5\n", i)
	}
	b.WriteString("  0\nENDSEC\n  0\nEOF\n")
	d, err := Read(strings.NewReader(b.String()), &ReadOptions{MaxVertices: n})
	if err != nil || len(d.Entities) != 1 {
		t.Fatalf("got %v", err)
	}
}

// zeroHeightDXF is a file whose TEXT entities have height 0, which means
// the height of their text style; the tables come before or after the
// entities.
func zeroHeightDXF(tablesFirst bool) string {
	tables := "  0\nSECTION\n  2\nTABLES\n  0\nTABLE\n  2\nSTYLE\n" +
		"  0\nSTYLE\n  2\nStandard\n 70\n0\n 40\n0.0\n  3\narial.ttf\n" +
		"  0\nSTYLE\n  2\nFixed\n 70\n0\n 40\n2.5\n  3\narial.ttf\n" +
		"  0\nSTYLE\n  2\nVar\n 70\n0\n 40\n0.0\n  3\narial.ttf\n" +
		"  0\nSTYLE\n  2\nBad\n 40\nx\n" +
		"  0\nSTYLE\n  2\nShp\n 70\n1\n 40\n4\n  3\nltypeshp.shx\n" + // a shape file, not a text style
		"  0\nSTYLE\n  2\nFoo\n 70\n0\n 40\n0\n" + // the first entry of a name wins
		"  0\nSTYLE\n  2\nFOO\n 70\n0\n 40\n5\n" +
		"  0\nSTYLE\n  2\nBAR\n 70\n0\n 40\n6\n" +
		"  0\nSTYLE\n  2\nbar\n 70\n0\n 40\n0\n" +
		"  0\nENDTAB\n  0\nENDSEC\n"
	text := func(style, height, value string) string {
		s := "  0\nTEXT\n  8\n0\n 10\n1\n 20\n2\n 40\n" + height + "\n  1\n" + value + "\n"
		if style != "" {
			s += "  7\n" + style + "\n"
		}
		return s
	}
	ents := "  0\nSECTION\n  2\nENTITIES\n" +
		text("fixed", "0", "fixed") + // style names compare without regard to case
		text("Var", "0", "var") +
		text("Missing", "0.0", "missing") +
		text("", "0", "standard") +
		text("Bad", "0", "bad") +
		text("Shp", "0", "shape") +
		text("foo", "0", "foo") +
		text("Bar", "0", "bar") +
		text("Fixed", "1.5", "own") +
		"  0\nENDSEC\n"
	if tablesFirst {
		return tables + ents + "  0\nEOF\n"
	}
	return ents + tables + "  0\nEOF\n"
}

func TestZeroHeightTextRoundTrip(t *testing.T) {
	// Height 0 is valid DXF and means the style's height. Read takes the
	// style's fixed height where it has one; text whose style has none
	// reads as 0, and Write used to leave it out, so a round trip lost
	// it. Write now gives it WriteOptions.TextHeight (2.5 by default for a
	// drawing in millimetres).
	read := map[string]float64{"fixed": 2.5, "var": 0, "missing": 0, "standard": 0, "bad": 0, "shape": 0, "foo": 0, "bar": 6, "own": 1.5}
	kept := map[string]float64{"fixed": 2.5, "var": 2.5, "missing": 2.5, "standard": 2.5, "bad": 2.5, "shape": 2.5, "foo": 2.5, "bar": 6, "own": 1.5}
	check := func(t *testing.T, what string, d *drawing.Drawing, want map[string]float64) {
		t.Helper()
		got := map[string]float64{}
		for _, e := range d.Entities {
			if x, ok := e.(*drawing.Text); ok {
				got[x.Value] = x.Height
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", what, got, want)
		}
	}
	for _, first := range []bool{true, false} {
		t.Run(fmt.Sprintf("tablesFirst=%v", first), func(t *testing.T) {
			d, err := Read(strings.NewReader(zeroHeightDXF(first)), nil)
			if err != nil {
				t.Fatal(err)
			}
			check(t, "read", d, read)
			for _, v := range []Version{R2000, R2018} {
				d2, err := Read(strings.NewReader(writeStr(t, d, v)), nil)
				if err != nil {
					t.Fatal(err)
				}
				check(t, fmt.Sprintf("round trip %v", v), d2, kept)
			}
		})
	}
}

func TestZeroHeightStandardStyle(t *testing.T) {
	// Text with no style group uses Standard, whose fixed height applies.
	in := "  0\nSECTION\n  2\nTABLES\n  0\nTABLE\n  2\nSTYLE\n" +
		"  0\nSTYLE\n  2\nSTANDARD\n 40\n3\n  0\nENDTAB\n  0\nENDSEC\n" +
		"  0\nSECTION\n  2\nENTITIES\n  0\nTEXT\n 40\n0\n  1\nx\n  0\nENDSEC\n  0\nEOF\n"
	d, err := Read(strings.NewReader(in), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Entities) != 1 || d.Entities[0].(*drawing.Text).Height != 3 {
		t.Errorf("got %+v", d.Entities)
	}
}

func TestZeroHeightTextWrite(t *testing.T) {
	// TEXT with Height 0 (the style's height, which drawing.TextStyle
	// does not record) is written at WriteOptions.TextHeight, or by default
	// at AutoCAD's default $TEXTSIZE for the drawing's units.
	for _, tc := range []struct {
		units drawing.Units
		opt   float64
		want  float64
	}{
		{drawing.Millimeters, 0, 2.5},
		{drawing.Inches, 0, 0.2},
		{drawing.Points, 0, 2.5 * 72 / 25.4},
		{drawing.Millimeters, 5, 5},
		{drawing.Inches, 0.125, 0.125},
	} {
		d := &drawing.Drawing{Units: tc.units, Entities: []drawing.Entity{
			&drawing.Text{Value: "zero"}, &drawing.Text{Height: 1, Value: "own"},
		}}
		var buf bytes.Buffer
		if err := Write(&buf, d, &WriteOptions{TextHeight: tc.opt}); err != nil {
			t.Fatal(err)
		}
		d2, err := Read(&buf, nil)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]float64{}
		for _, e := range d2.Entities {
			if x, ok := e.(*drawing.Text); ok {
				got[x.Value] = x.Height
			}
		}
		if want := map[string]float64{"zero": tc.want, "own": 1}; !reflect.DeepEqual(got, want) {
			t.Errorf("%v, TextHeight %v: got %v, want %v", tc.units, tc.opt, got, want)
		}
	}
	var buf bytes.Buffer
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Text{Value: "x"}}}
	for _, bad := range []float64{-1, math.NaN(), math.Inf(1)} {
		if err := Write(&buf, d, &WriteOptions{TextHeight: bad}); !errors.Is(err, ErrInvalid) {
			t.Errorf("TextHeight %v: err %v, want ErrInvalid", bad, err)
		}
	}
}
