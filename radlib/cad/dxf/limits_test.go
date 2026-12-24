package dxf

import (
	"math"
	"strings"
	"testing"
)

// TestReadLimitsNegativeUnlimited is issue #108 (DECISIONS.md,
// 2026-12-09): a zero limit means its default, and a negative one means
// no limit. In v0.5.1 a negative limit meant its default.
func TestReadLimitsNegativeUnlimited(t *testing.T) {
	if got, want := readLimits(nil), (ReadOptions{MaxEntities: DefaultMaxEntities, MaxVertices: DefaultMaxVertices, MaxLineLength: DefaultMaxLineLength}); got != want {
		t.Errorf("zero: %+v, want %+v", got, want)
	}
	for _, v := range []int{-1, math.MinInt} {
		if got, want := readLimits(&ReadOptions{MaxEntities: v, MaxVertices: v, MaxLineLength: v}), (ReadOptions{MaxEntities: math.MaxInt, MaxVertices: math.MaxInt, MaxLineLength: math.MaxInt}); got != want {
			t.Errorf("%d: %+v, want %+v", v, got, want)
		}
	}
	// A line over DefaultMaxLineLength.
	long := "  0\nSECTION\n  2\nENTITIES\n  0\nTEXT\n  1\n" + strings.Repeat("x", DefaultMaxLineLength+1) + "\n  0\nENDSEC\n  0\nEOF\n"
	if _, err := Read(strings.NewReader(long), nil); err == nil {
		t.Error("MaxLineLength 0: long line accepted")
	}
	if _, err := Read(strings.NewReader(long), &ReadOptions{MaxLineLength: -1}); err != nil {
		t.Errorf("MaxLineLength -1: %v", err)
	}
	// A kept record may hold 8 groups per vertex allowed; with no
	// vertex limit that count must not overflow into a small one.
	var b strings.Builder
	b.WriteString("  0\nSECTION\n  2\nHEADER\n")
	for i := 0; i < 20000; i++ {
		b.WriteString("  9\n$X\n 70\n1\n")
	}
	b.WriteString("  0\nENDSEC\n  0\nEOF\n")
	if _, err := Read(strings.NewReader(b.String()), &ReadOptions{MaxVertices: -1}); err != nil {
		t.Errorf("MaxVertices -1, record of 40000 groups: %v", err)
	}
	if got := recordLimit(math.MaxInt); got != math.MaxInt {
		t.Errorf("recordLimit(MaxInt) = %d", got)
	}
	if got := recordLimit(DefaultMaxVertices); got != 8*DefaultMaxVertices+4096 {
		t.Errorf("recordLimit(default) = %d", got)
	}
}
