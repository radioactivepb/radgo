package cli

import (
	"errors"
	"strings"
	"testing"
)

func TestSplitLimitsAreErrTooLarge(t *testing.T) {
	for _, c := range []struct {
		line string
		want error
	}{
		{strings.Repeat("a", MaxLine+1), ErrTooLong},
		{strings.Repeat("a ", MaxWords+1), ErrTooManyWords},
	} {
		_, err := Split(c.line)
		if !errors.Is(err, c.want) || !errors.Is(err, ErrTooLarge) {
			t.Errorf("Split: %v, want %v wrapping ErrTooLarge", err, c.want)
		}
	}
	if errors.Is(ErrTooLong, ErrTooManyWords) || errors.Is(ErrUnterminated, ErrTooLarge) {
		t.Error("errors are not distinct")
	}
}
