package regex

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

// Issue #535: AppendExecUTF16Steps reports the steps of a search and
// stops it at a caller's budget.
func TestSteps535(t *testing.T) {
	re := MustCompileOniguruma(`a(?=.*z)`)
	re.BacktrackLimit, re.SearchLimit = -1, -1
	in := utf16.Encode([]rune(strings.Repeat("ab", 200) + "z"))

	want, err := re.AppendExecUTF16(nil, in, 0)
	if err != nil {
		t.Fatal(err)
	}
	got, steps, err := re.AppendExecUTF16Steps(nil, in, 0, 0)
	if err != nil || !slices.Equal(got, want) || steps <= 0 {
		t.Fatalf("no budget: %v, %d steps, %v; want %v", got, steps, err, want)
	}
	// The steps are those exec counts.
	if _, total, _ := re.exec(in, 0, 0, 0, func([]int) {}); total != steps {
		t.Errorf("steps = %d, exec counted %d", steps, total)
	}
	// A budget the search fits in changes nothing.
	got, s2, err := re.AppendExecUTF16Steps([]int{7}, in, 0, steps+1)
	if err != nil || !slices.Equal(got[1:], want) || got[0] != 7 || s2 != steps {
		t.Errorf("budget steps+1: %v, %d steps, %v", got, s2, err)
	}

	// A search with no match: the steps add up over every start.
	none := MustCompileOniguruma(`a(?=.*y)`)
	_, all, err := none.AppendExecUTF16Steps(nil, in, 0, 0)
	if err != nil || all <= 0 {
		t.Fatalf("no match: %d steps, %v", all, err)
	}
	for _, budget := range []int{1, 10, all / 2, all - 1} {
		dst := []int{1, 2}
		got, s, err := none.AppendExecUTF16Steps(dst, in, 0, budget)
		if !errors.Is(err, ErrBacktrackLimit) || s <= budget || !slices.Equal(got, dst) {
			t.Errorf("budget %d of %d: %v, %d steps, %v; want ErrBacktrackLimit, more steps than the budget, dst", budget, all, got, s, err)
		}
	}
	if _, s, err := none.AppendExecUTF16Steps(nil, in, 0, all); err != nil || s != all {
		t.Errorf("budget = all steps: %d steps, %v", s, err)
	}

	// The lower of maxSteps and SearchLimit wins.
	none.SearchLimit = 5
	if _, _, err := none.AppendExecUTF16Steps(nil, in, 0, all); !errors.Is(err, ErrBacktrackLimit) {
		t.Errorf("SearchLimit 5 under a larger maxSteps: %v, want ErrBacktrackLimit", err)
	}
}
