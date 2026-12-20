package css

import (
	"math"
	"testing"
)

// Expected values were checked against Chrome 158 (getComputedStyle),
// allowing for its 1/64 px layout precision and its clamping of
// negative widths.
func TestMathEval(t *testing.T) {
	env := &MathEnv{Length: func(v float64, unit string) (float64, bool) {
		if unit == "em" {
			return v * 10, true
		}
		return 0, false
	}}
	for _, c := range []struct {
		in   string
		want Quantity
	}{
		{"calc(1in + 2px)", Quantity{98, "px"}},
		{"calc(10px * 3 / 2)", Quantity{15, "px"}},
		{"min(10px, 2pt, 1cm)", Quantity{8.0 / 3, "px"}},
		{"max(1mm, 3q)", Quantity{96 / 25.4, "px"}},
		{"clamp(10px, 100px, 50px)", Quantity{50, "px"}},
		{"round(17px, 5px)", Quantity{15, "px"}},
		{"round(up, 17px, 5px)", Quantity{20, "px"}},
		{"round(down, -17px, 5px)", Quantity{-20, "px"}},
		{"round(to-zero, -17px, 5px)", Quantity{-15, "px"}},
		{"round(nearest, 15px, 10px)", Quantity{20, "px"}},
		{"round(-2.5)", Quantity{-2, ""}},
		{"mod(18px, 5px)", Quantity{3, "px"}},
		{"mod(-18px, 5px)", Quantity{2, "px"}},
		{"rem(-18px, 5px)", Quantity{-3, "px"}},
		{"mod(7, -3)", Quantity{-2, ""}},
		{"rem(7, -3)", Quantity{1, ""}},
		{"mod(140deg, -90deg)", Quantity{-40, "deg"}},
		{"rem(140deg, -90deg)", Quantity{50, "deg"}},
		{"mod(5, infinity)", Quantity{5, ""}},
		{"hypot(3px, 4px)", Quantity{5, "px"}},
		{"calc(2px * pi)", Quantity{2 * math.Pi, "px"}},
		{"calc((1px + 2px) * (3 - 1))", Quantity{6, "px"}},
		{"calc(10px / (2 + 3))", Quantity{2, "px"}},
		{"abs(-4px)", Quantity{4, "px"}},
		{"sign(-3px)", Quantity{-1, ""}},
		{"calc(100px * sin(30deg))", Quantity{50, "px"}},
		{"calc(100px * cos(0.5turn))", Quantity{-100, "px"}},
		{"calc(100px * tan(45deg))", Quantity{100, "px"}},
		{"pow(2, 10)", Quantity{1024, ""}},
		{"calc(100px * log(8, 2))", Quantity{300, "px"}},
		{"calc(10px * 2 - 3px)", Quantity{17, "px"}},
		{"calc(2em + 1px)", Quantity{21, "px"}},
		{"calc(10px/2px*1px)", Quantity{5, "px"}},
		{"calc(1turn - 90deg)", Quantity{270, "deg"}},
		{"asin(1)", Quantity{90, "deg"}},
		{"acos(0.5)", Quantity{60, "deg"}},
		{"atan2(1px, -1px)", Quantity{135, "deg"}},
		{"calc(100grad)", Quantity{90, "deg"}},
		{"round(up, 1.1, 0.5)", Quantity{1.5, ""}},
		{"calc(50% + 10%)", Quantity{60, "%"}},
		{"calc(1ms * 1000)", Quantity{1, "s"}},
	} {
		v, err := ParseComponentValue(c.in)
		if err != nil {
			t.Fatal(err)
		}
		m, err := ParseMath(v)
		if err != nil {
			t.Errorf("%s: %v", c.in, err)
			continue
		}
		got, err := m.Eval(env)
		if err != nil || got.Unit != c.want.Unit || math.Abs(got.Value-c.want.Value) > 1e-9 {
			t.Errorf("%s = %v, %v; want %v", c.in, got, err, c.want)
		}
	}
	for in, want := range map[string]error{
		"calc(1px + 1s)":   ErrMathType,
		"calc(1px +1px)":   ErrMathSyntax,
		"calc(1px+ 1px)":   ErrMathSyntax,
		"calc(1vw)":        ErrUnresolved,
		"calc(10% + 1px)":  ErrMathType,
		"calc(foo)":        ErrUnresolved,
		"round(1px)":       ErrMathSyntax,
		"clamp(1, 2)":      ErrMathSyntax,
		"calc()":           ErrMathSyntax,
		"calc(1px * 1px)":  ErrMathType,
		"calc(1 2)":        ErrMathSyntax,
		"calc(1px / 1deg)": ErrMathType,
		"calc(1foo)":       ErrMathSyntax,
	} {
		v, _ := ParseComponentValue(in)
		m, err := ParseMath(v)
		if err == nil {
			_, err = m.Eval(env)
		}
		if err != want {
			t.Errorf("%s: err %v, want %v", in, err, want)
		}
	}
	// Percentages resolve against a basis when one is given.
	v, _ := ParseComponentValue("calc(50% - 10px)")
	m, _ := ParseMath(v)
	if q, err := m.Eval(&MathEnv{Percent: &Quantity{200, "px"}}); err != nil || q != (Quantity{90, "px"}) {
		t.Errorf("calc(50%% - 10px) of 200px = %v, %v", q, err)
	}
}

func mathOfSrc(t *testing.T, src string) *Math {
	t.Helper()
	vs := ParseComponentValues(src)
	m, err := ParseMath(vs[0])
	if err != nil {
		t.Fatalf("ParseMath(%q): %v", src, err)
	}
	return m
}

// TestMathSerializeRoundTrip is the regression test for #243: Serialize
// must keep the value and its type (a product under "/" keeps its
// parentheses, an infinite dimension keeps its unit).
func TestMathSerializeRoundTrip(t *testing.T) {
	for _, src := range []string{
		"calc(1px * 1px / (1px * 1px))",
		"calc(8px / (2 * 1em))",
		"calc(1px / 0)",
		"calc(-1px / 0)",
		"calc(1px + 1px / 0)",
		"calc(1em - 1px / 0)",
		"calc(1em + -1px / 0)",
		"calc(1% / 0)",
		"calc(1px * (0 / 0))",
		"calc(1em / (1em * 2em) * 1px * 1px)",
		"calc(1px + 2em)",
	} {
		m := mathOfSrc(t, src)
		env := &MathEnv{Length: func(v float64, u string) (float64, bool) { return v * 16, true }}
		want, werr := m.Eval(env)
		ser := m.Serialize()
		got, gerr := mathOfSrc(t, ser).Eval(env)
		same := werr == gerr && got.Unit == want.Unit && (got.Value == want.Value || math.IsNaN(got.Value) && math.IsNaN(want.Value))
		if !same {
			t.Errorf("%s = %v (%v); Serialize() = %s = %v (%v)", src, want, werr, ser, got, gerr)
		}
	}
}
