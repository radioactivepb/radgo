package svg

import (
	"math"
	"strconv"
	"testing"

	"git.radon.win/radon/radlib-go/v2/image/gfx"
	"git.radon.win/radon/radlib-go/v2/web/css"
)

func TestParseAngle(t *testing.T) {
	tests := []struct {
		in   string
		want float64
	}{
		{"0", 0},
		{"90", math.Pi / 2},
		{" 180 ", math.Pi},
		{"90deg", math.Pi / 2},
		{"90DEG", math.Pi / 2},
		{"200grad", math.Pi},
		{"1rad", 1},
		{"0.5turn", math.Pi},
		{"-45", -math.Pi / 4},
		{"", 0},
		{"abc", 0},
		{"xdeg", 0},
		{"1e", 0},
	}
	for _, tc := range tests {
		if got := parseAngle(tc.in); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("parseAngle(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestIsRangeErr(t *testing.T) {
	_, rangeErr := strconv.ParseFloat("1e999", 64)
	_, syntaxErr := strconv.ParseFloat("x", 64)
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"range", rangeErr, true},
		{"syntax", syntaxErr, false},
		{"nil", nil, false},
		{"other type", strconv.ErrRange, false},
	}
	for _, tc := range tests {
		if got := isRangeErr(tc.err); got != tc.want {
			t.Errorf("%s: isRangeErr = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestRefURL(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		want   string
		wantOK bool
	}{
		{"empty", "", "", true},
		{"whitespace", "  ", "", true},
		{"none", "NONE", "", true},
		{"url token", " url(#a) ", "#a", true},
		{"url quoted", "url('#b')", "#b", true},
		{"url function two args", `url("a" "b")`, "", false},
		{"other ident", "auto", "", false},
		{"none and more", "none auto", "", false},
	}
	for _, tc := range tests {
		got, ok := refURL(css.ParseComponentValues(tc.in))
		if got != tc.want || ok != tc.wantOK {
			t.Errorf("%s: refURL(%q) = %q, %v; want %q, %v", tc.name, tc.in, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestPathLength(t *testing.T) {
	line := func() *gfx.Path { return new(gfx.Path).MoveTo(0, 0).LineTo(3, 4) }
	tests := []struct {
		name string
		p    *gfx.Path
		want float64
		tol  float64
	}{
		{"empty", new(gfx.Path), 0, 0},
		{"line", line(), 5, 1e-9},
		{"closed triangle", new(gfx.Path).MoveTo(0, 0).LineTo(3, 0).LineTo(3, 4).Close(), 12, 1e-9},
		{"straight quad", new(gfx.Path).MoveTo(0, 0).QuadTo(5, 0, 10, 0), 10, 1e-9},
		{"straight cubic", new(gfx.Path).MoveTo(0, 0).CubicTo(1, 0, 2, 0, 10, 0), 10, 1e-9},
		{"two subpaths", new(gfx.Path).MoveTo(0, 0).LineTo(1, 0).MoveTo(10, 10).LineTo(10, 12), 3, 1e-9},
	}
	for _, tc := range tests {
		if got := pathLength(tc.p); math.Abs(got-tc.want) > tc.tol {
			t.Errorf("%s: pathLength = %v, want %v", tc.name, got, tc.want)
		}
	}
}
