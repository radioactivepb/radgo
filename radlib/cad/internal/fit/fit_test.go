package fit

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

func TestName(t *testing.T) {
	n := strings.Repeat
	for _, c := range []struct {
		in      string
		unicode bool
		want    string
	}{
		{" a<b ", false, "a_b"},
		{n("a", 256), false, n("a", 255)},
		{n("a", 254) + "^", false, n("a", 254)}, // "^ " in a DXF file
		{n("a", 253) + "^", false, n("a", 253) + "^"},
		{n("ä", 200), false, n("ä", 36)}, // \U+00E4
		{n("ä", 200), true, n("ä", 127)},
		{n("😀", 200), false, n("😀", 18)},
		{n("😀", 200), true, n("😀", 63)},
		{n("a", 200) + n(" ", 60) + "b", true, n("a", 200)},
		{"\x01 \t", true, ""},
	} {
		if got := Name(c.in, c.unicode); got != c.want {
			t.Errorf("Name(%.20q, %v): %q, want %q", c.in, c.unicode, got, c.want)
		}
	}
}

// What needs no change is not copied.
func TestDrawingShares(t *testing.T) {
	st := drawing.Style{Layer: "0"}
	d := &drawing.Drawing{Entities: []drawing.Entity{
		&drawing.Line{Style: st},
		&drawing.Circle{Style: st, Radius: 1},
		&drawing.Ellipse{Style: st, MajorAxis: drawing.Point{X: 2}, Ratio: 0.5, EndParam: 1},
		&drawing.Text{Style: st, Height: 1, Value: "a"},
		&drawing.Hatch{Style: st, Loops: [][]drawing.Vertex{make([]drawing.Vertex, 3)}},
	}}
	got, skipped := Drawing(d, 2.5, false)
	if skipped != nil || len(got.Entities) != len(d.Entities) {
		t.Fatal(skipped, len(got.Entities))
	}
	for i, e := range got.Entities {
		if e != d.Entities[i] {
			t.Errorf("entity %d is a copy", i)
		}
	}
}
