package wpt

import "testing"

// TestFuzzyEqual mirrors wptrunner's check_pass truth table.
func TestFuzzyEqual(t *testing.T) {
	r := func(a, b int) Range { return Range{a, b} }
	tests := []struct {
		name string
		f    Fuzzy
		d    Diff
		want bool
	}{
		{"exact, identical", Fuzzy{}, Diff{}, true},
		{"exact, one pixel off by 1", Fuzzy{}, Diff{MaxDifference: 1, TotalPixels: 1}, false},
		{"in range", Fuzzy{r(0, 2), r(0, 40)}, Diff{MaxDifference: 2, TotalPixels: 40}, true},
		{"diff over max", Fuzzy{r(0, 2), r(0, 40)}, Diff{MaxDifference: 3, TotalPixels: 1}, false},
		{"pixels over max", Fuzzy{r(0, 2), r(0, 40)}, Diff{MaxDifference: 1, TotalPixels: 41}, false},
		{"identical, min 0", Fuzzy{r(0, 2), r(0, 40)}, Diff{}, true},
		{"identical, both mins non-zero", Fuzzy{r(1, 2), r(1, 40)}, Diff{}, false},
		{"identical, pixel min 0 only", Fuzzy{r(1, 2), r(0, 40)}, Diff{}, true},
		{"identical, diff min 0 only", Fuzzy{r(0, 2), r(5, 40)}, Diff{}, true},
		{"under both mins", Fuzzy{r(2, 4), r(10, 40)}, Diff{MaxDifference: 1, TotalPixels: 5}, false},
		{"zero max, explicit 0-0;0-0", Fuzzy{r(0, 0), r(0, 0)}, Diff{MaxDifference: 1, TotalPixels: 1}, false},
	}
	for _, tc := range tests {
		if got := tc.f.Equal(tc.d); got != tc.want {
			t.Errorf("%s: Equal(%+v) under %+v = %v, want %v", tc.name, tc.d, tc.f, got, tc.want)
		}
	}
}

func TestFuzzyWiden(t *testing.T) {
	f := Fuzzy{}.Widen(Slack{MaxDifference: 300, TotalPixels: 10})
	if f.MaxDifference != (Range{0, 255}) || f.TotalPixels != (Range{0, 10}) {
		t.Errorf("Widen = %+v", f)
	}
	if g := (Fuzzy{}).Widen(Slack{MaxDifference: -1, TotalPixels: -1}); g != (Fuzzy{}) {
		t.Errorf("negative slack widened: %+v", g)
	}
}

func TestExpectMatches(t *testing.T) {
	all := []Result{ResultNone, ResultPass, ResultFail, ResultError, ResultTimeout, ResultNotRun, ResultPreconditionFailed, ResultCrash}
	for _, e := range []Expect{ExpectPass, ExpectFail, ExpectSkip, ExpectCrash, ExpectFlaky} {
		if e.Matches(ResultNone) {
			t.Errorf("%v matches NONE", e)
		}
		for _, r := range all {
			if e == ExpectSkip && e.Matches(r) {
				t.Errorf("skip matches %v", r)
			}
		}
	}
	if ExpectFail.Matches(ResultCrash) || ExpectFlaky.Matches(ResultCrash) || !ExpectCrash.Matches(ResultCrash) {
		t.Error("crash must be listed as crash")
	}
	if ExpectFail.Matches(ResultPass) || !ExpectFlaky.Matches(ResultPass) {
		t.Error("fail must reject pass; flaky must accept it")
	}
}
