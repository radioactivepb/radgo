package semver

import (
	"strings"
	"testing"
)

// A negative limit means no limit (#220).
func TestNegativeLimits(t *testing.T) {
	v := "1.0.0-" + strings.Repeat("a", DefaultMaxLength)
	if _, err := ParseWith(v, &Options{MaxLength: -1}); err != nil {
		t.Errorf("MaxLength -1: %v", err)
	}
	r := strings.Repeat("1.0.0 || ", DefaultMaxRangeLength/8) + "2.0.0"
	if _, err := ParseRange(r, &Options{MaxRangeLength: -1, MaxComparators: -1}); err != nil {
		t.Errorf("MaxRangeLength and MaxComparators -1: %v", err)
	}
}
