package columns

import (
	"errors"
	"io"
	"math"
	"testing"
)

// Sizes that add up past an int must be a result or ErrTooLarge: the sum
// went negative, and strings.Repeat panicked.
func TestHugeOptions(t *testing.T) {
	for _, o := range []Options{
		{Padding: math.MaxInt},
		{MinWidth: math.MaxInt},
		{MinWidth: math.MaxInt, AlignRight: []bool{true, true}},
		{MaxWidth: math.MaxInt},
		{MaxWidth: math.MaxInt, Truncate: true},
		{Padding: math.MaxInt, MinWidth: math.MaxInt, MaxWidth: math.MaxInt, Truncate: true},
	} {
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("%+v: panic: %v", o, p)
				}
			}()
			w := NewWriter(io.Discard, &o)
			io.WriteString(w, "a\tb\tc\nlonger\tb\tc\n")
			if err := w.Flush(); err != nil && !errors.Is(err, ErrTooLarge) {
				t.Errorf("%+v: %v", o, err)
			}
		}()
	}
}
