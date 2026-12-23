package sheet

import (
	"math"
	"reflect"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

func TestNames(t *testing.T) {
	var ls []drawing.Layout
	for _, n := range []string{"model", "A", "a", "", "B/C", "A (2)", "A", " \x01"} {
		ls = append(ls, drawing.Layout{Name: n})
	}
	want := []string{"model (2)", "A", "a (2)", "Layout4", "B_C", "A (2) (2)", "A (3)", "Layout8"}
	if got := Names(ls, CleanName); !reflect.DeepEqual(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestPaper(t *testing.T) {
	for _, c := range []struct {
		w, h  float64
		u     drawing.Units
		name  string
		units int
	}{
		{17, 11, drawing.Inches, "ANSI_B_(17.00_x_11.00_Inches)", 0},
		{11, 17, drawing.Inches, "ANSI_B_(11.00_x_17.00_Inches)", 0},
		{17 * 72, 11 * 72, drawing.Points, "ANSI_B_(17.00_x_11.00_Inches)", 0},
		{431.8, 279.4, drawing.Millimeters, "ANSI_B_(17.00_x_11.00_Inches)", 1},
		{420, 297, drawing.Millimeters, "ISO_A3_(420.00_x_297.00_MM)", 1},
		{500, 300, drawing.Millimeters, "", 1},
	} {
		if p := PaperOf(&drawing.Layout{Width: c.w, Height: c.h}, c.u); p.Name != c.name || p.Units != c.units {
			t.Errorf("%v x %v: %+v", c.w, c.h, p)
		}
	}
}

// A sheet whose origin is inside its margins, on turned paper, at a scale.
func TestReadLayout(t *testing.T) {
	r := Read{Name: "S", Paper: Paper{Width: 200, Height: 300, Units: 1, Num: 1, Den: 1}, Rotation: 1, Left: 10, Bottom: 20}
	v := Viewport{Center: drawing.Point{X: 140, Y: 80}, Width: 100, Height: 50, View: drawing.Point{X: 1000, Y: 500}, ViewHeight: 100, Flags: FlagsModel}
	l, ok := r.Layout(v)
	want := drawing.Layout{Name: "S", Width: 300, Height: 200, Min: drawing.Point{X: 700, Y: 300}, Max: drawing.Point{X: 1300, Y: 700}}
	if !ok || l != want {
		t.Errorf("%+v %v, want %+v", l, ok, want)
	}
	v.ViewHeight = math.MaxFloat64
	if l, ok := r.Layout(v); ok {
		t.Errorf("overflow: %+v", l)
	}
}
