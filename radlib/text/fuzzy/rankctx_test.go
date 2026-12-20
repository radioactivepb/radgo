package fuzzy

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestRankContext(t *testing.T) {
	p, err := Compile("fbr", nil)
	if err != nil {
		t.Fatal(err)
	}
	m := p.NewMatcher()
	names := []string{"src/foo_bar.go", "FooBar.go", "readme.md", "fbr"}

	// Not cancelled: the same hits as Rank.
	want, _ := m.Rank(names, nil)
	got, err := m.RankContext(context.Background(), names, nil)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("RankContext = %v, %v; want %v", got, err, want)
	}

	// Cancelled before the call: no candidate is looked at.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	hits, err := m.RankFuncContext(ctx, 10, func(i int) string { calls++; return "fbr" }, nil)
	if !errors.Is(err, context.Canceled) || hits != nil || calls != 0 {
		t.Errorf("pre-cancelled: %v, %v after %d calls", hits, err, calls)
	}
	// An invalid option is still reported as such.
	if _, err := m.RankContext(context.Background(), names, &RankOptions{Tiebreak: []Tiebreak{99}}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("bad option: %v", err)
	}
}

// Cancelling during a ranking stops it within one check interval: by
// count for short candidates, by bytes for long ones (issue #171).
func TestRankContextStops(t *testing.T) {
	p, err := Compile("abc", nil)
	if err != nil {
		t.Fatal(err)
	}
	m := p.NewMatcher()
	long := strings.Repeat("xa", ctxBytes/2) // ctxBytes per candidate
	for _, tc := range []struct {
		cand     string
		maxAfter int // calls allowed after cancel
	}{
		{"abc", ctxEvery},
		{long, 1},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		calls, cancelledAt := 0, 3
		hits, err := m.RankFuncContext(ctx, 1_000_000, func(i int) string {
			calls++
			if i == cancelledAt {
				cancel()
			}
			return tc.cand
		}, nil)
		cancel()
		if !errors.Is(err, context.Canceled) || hits != nil {
			t.Fatalf("len %d: got %d hits, %v", len(tc.cand), len(hits), err)
		}
		if after := calls - (cancelledAt + 1); after > tc.maxAfter {
			t.Errorf("len %d: %d candidates read after cancel, want at most %d", len(tc.cand), after, tc.maxAfter)
		}
	}
}
