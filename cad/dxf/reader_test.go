package dxf

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/cad/drawing"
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
// the height of their text style; tables comes before or after the
// entities.
func zeroHeightDXF(tablesFirst bool) string {
	tables := "  0\nSECTION\n  2\nTABLES\n  0\nTABLE\n  2\nSTYLE\n" +
		"  0\nSTYLE\n  2\nStandard\n 70\n0\n 40\n0.0\n  3\narial.ttf\n" +
		"  0\nSTYLE\n  2\nFixed\n 70\n0\n 40\n2.5\n  3\narial.ttf\n" +
		"  0\nSTYLE\n  2\nVar\n 70\n0\n 40\n0.0\n  3\narial.ttf\n" +
		"  0\nSTYLE\n  2\nBad\n 40\nx\n" +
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
		text("Fixed", "1.5", "own") +
		"  0\nENDSEC\n"
	if tablesFirst {
		return tables + ents + "  0\nEOF\n"
	}
	return ents + tables + "  0\nEOF\n"
}

func TestZeroHeightTextRoundTrip(t *testing.T) {
	// Height 0 is valid DXF and means the style's height. Read took 0
	// from the file and Write left the text out, so a round trip lost it.
	want := map[string]float64{"fixed": 2.5, "var": 0, "missing": 0, "standard": 0, "bad": 0, "own": 1.5}
	check := func(t *testing.T, what string, d *drawing.Drawing) {
		t.Helper()
		got := map[string]float64{}
		for _, e := range d.Entities {
			if x, ok := e.(*drawing.Text); ok {
				got[x.Value] = x.Height
			}
		}
		if len(got) != len(want) {
			t.Fatalf("%s: got %v, want %v", what, got, want)
		}
		for v, h := range want {
			if g, ok := got[v]; !ok || g != h {
				t.Errorf("%s: %q height %v (present %v), want %v", what, v, g, ok, h)
			}
		}
	}
	for _, first := range []bool{true, false} {
		t.Run(fmt.Sprintf("tablesFirst=%v", first), func(t *testing.T) {
			d, err := Read(strings.NewReader(zeroHeightDXF(first)), nil)
			if err != nil {
				t.Fatal(err)
			}
			check(t, "read", d)
			for _, v := range []Version{R2000, R2018} {
				s := writeStr(t, d, v)
				if n := strings.Count(s, "  0\nTEXT\n"); n != len(want) {
					t.Errorf("%v: %d TEXT written", v, n)
				}
				d2, err := Read(strings.NewReader(s), nil)
				if err != nil {
					t.Fatal(err)
				}
				check(t, "round trip", d2)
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

func TestWriteZeroHeightText(t *testing.T) {
	// Height 0 text is written with height 0 and its style reference.
	d := &drawing.Drawing{
		TextStyles: []drawing.TextStyle{{Name: "S", FontFile: "arial.ttf"}},
		Entities:   []drawing.Entity{&drawing.Text{Value: "x", TextStyle: "S"}, &drawing.Text{Value: "y", Height: math.Copysign(0, -1)}},
	}
	s := writeStr(t, d, R2018)
	if strings.Count(s, "  0\nTEXT\n") != 2 || !strings.Contains(s, " 40\n0.0\n  1\nx\n") || !strings.Contains(s, "  7\nS\n") {
		t.Errorf("zero-height text not written with its style:\n%s", s[strings.Index(s, "ENTITIES"):])
	}
	if strings.Contains(s, " 40\n-") {
		t.Error("negative zero written")
	}
}
