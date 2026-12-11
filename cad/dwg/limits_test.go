package dwg

import (
	"bytes"
	"math"
	"testing"
)

// TestReadLimitsNegativeUnlimited is issue #108 (DECISIONS.md,
// 2026-12-09): a zero limit means its default, and a negative one means
// no limit. In v0.5.1 a negative limit meant its default.
func TestReadLimitsNegativeUnlimited(t *testing.T) {
	if got, want := readLimits(nil), (ReadOptions{DefaultMaxFileSize, DefaultMaxObjects, DefaultMaxEntities, DefaultMaxVertices}); got != want {
		t.Errorf("zero: %+v, want %+v", got, want)
	}
	want := ReadOptions{math.MaxInt - 1, math.MaxInt, math.MaxInt, math.MaxInt}
	for _, v := range []int{-1, math.MinInt} {
		got := readLimits(&ReadOptions{int64(v), v, v, v})
		if got != want {
			t.Errorf("%d: %+v, want %+v", v, got, want)
		}
	}
	if got := readLimits(&ReadOptions{MaxFileSize: math.MinInt64}).MaxFileSize; got != math.MaxInt-1 {
		t.Errorf("MaxFileSize MinInt64: %d", got)
	}
	b := mustWrite(t, sample())
	ref, err := Read(bytes.NewReader(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Read(bytes.NewReader(b), &ReadOptions{-1, -1, -1, -1})
	if err != nil || len(d.Entities) != len(ref.Entities) {
		t.Errorf("no limits: %v", err)
	}
}
