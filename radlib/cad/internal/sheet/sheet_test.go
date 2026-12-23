package sheet

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

func plain(s string, max int) string { return s[:min(len(s), max)] }

func same(s string) string { return s }

func TestNames(t *testing.T) {
	var ls []drawing.Layout
	for _, n := range []string{"model", "A", "a", "", "B/C", "A (2)", "A", " \x01"} {
		ls = append(ls, drawing.Layout{Name: n})
	}
	want := []string{"model (2)", "A", "a (2)", "Layout4", "B_C", "A (2) (2)", "A (3)", "Layout8"}
	if got := Names(ls, plain, same); !reflect.DeepEqual(got, want) {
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

// Long names are cut before the number, and names that differ in the case
// of a letter outside ASCII are taken, also once they are escaped.
func TestNamesStored(t *testing.T) {
	a := strings.Repeat("a", 300)
	ls := []drawing.Layout{{Name: a}, {Name: a + "b"}, {Name: a}, {Name: "\u00c4"}, {Name: "\u00e4"}}
	got := Names(ls, func(s string, max int) string { return plain(strings.Trim(strconv.QuoteToASCII(s), `"`), max) },
		func(s string) string { u, _ := strconv.Unquote(`"` + s + `"`); return u })
	want := []string{a[:255], a[:243] + " (2)", a[:243] + " (3)", `\u00c4`, `\u00e4 (2)`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

// Many long names that share their start take one number each, without a
// search through all the numbers taken.
func TestNamesLinear(t *testing.T) {
	var ls []drawing.Layout
	for i := range 20000 {
		ls = append(ls, drawing.Layout{Name: strings.Repeat("a", 251) + fmt.Sprintf("%04x", i/2)})
	}
	n := 0
	Names(ls, plain, func(s string) string { n++; return s })
	if n > 5*len(ls) {
		t.Errorf("%d names compared for %d sheets", n, len(ls))
	}
}

func TestCheck(t *testing.T) {
	one := drawing.Point{X: 1, Y: 1}
	for _, c := range []struct {
		l  drawing.Layout
		ok bool
	}{
		{drawing.Layout{Width: 1e-4, Height: 1e9, Max: one}, true},
		{drawing.Layout{Width: 1, Height: 1, Min: one}, true}, // swapped corners
		{drawing.Layout{Width: 1e-10, Height: 1e-10, Max: one}, false},
		{drawing.Layout{Width: 1e300, Height: 1e300, Max: one}, false},
		{drawing.Layout{Width: 1, Height: 1e-320, Max: one}, false},
		{drawing.Layout{Width: 1, Height: 1, Max: drawing.Point{X: 1}}, false},
	} {
		if err := Check([]drawing.Layout{c.l}); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.l, err)
		}
	}
}

// A sheet whose origin is inside its margins, on turned paper, at a scale.
func TestReadLayout(t *testing.T) {
	r := Read{Name: "S", Paper: Paper{Width: 200, Height: 300, Units: 1, Num: 1, Den: 1}, Rotation: 1, Corner: drawing.Point{X: -10, Y: -20}}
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
