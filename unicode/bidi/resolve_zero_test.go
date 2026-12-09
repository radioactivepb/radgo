package bidi

import "testing"

// A zero Result must behave like Resolve("").
func TestZeroResult(t *testing.T) {
	var z Result
	e := Resolve("", Auto)
	if got, want := z.Offset(0), e.Offset(0); got != want || got != 0 {
		t.Errorf("zero Result Offset(0) = %d, Resolve(\"\") gives %d, want 0", got, want)
	}
	if z.Len() != 0 || z.IsMixed() || len(z.Paragraphs()) != 0 {
		t.Errorf("zero Result: Len %d, IsMixed %v, Paragraphs %v", z.Len(), z.IsMixed(), z.Paragraphs())
	}
	if runs := z.VisualRuns(0, 0); len(runs) != 0 {
		t.Errorf("VisualRuns = %v", runs)
	}
	if lv, ord := z.LineLevels(0, 0); lv != nil || ord != nil {
		t.Errorf("LineLevels = %v, %v", lv, ord)
	}
	if runs := z.VisualRuns(-1, 9); len(runs) != 0 {
		t.Errorf("VisualRuns(-1, 9) = %v", runs)
	}
	if lv, ord := z.LineLevels(-3, 9); lv != nil || ord != nil {
		t.Errorf("LineLevels(-3, 9) = %v, %v", lv, ord)
	}
	// Out of range panics the same way as for Resolve("").
	for name, r := range map[string]*Result{"zero": &z, "Resolve": e} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: Level(0) did not panic", name)
				}
			}()
			r.Level(0)
		}()
	}
}
