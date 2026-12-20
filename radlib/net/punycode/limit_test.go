package punycode

import (
	"errors"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func encodeNoLimit(t *testing.T, s string) string {
	t.Helper()
	e, err := Options{MaxLength: -1}.Encode(s)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// TestLengthLimit: Encode and Decode refuse labels over DefaultMaxLength
// (4096) code points with ErrTooLarge (api-review/radlib.md: an 80k-rune
// label took 6.3 s to encode). Zero MaxLength means the default, a
// negative one no limit.
func TestLengthLimit(t *testing.T) {
	if DefaultMaxLength != 4096 {
		t.Fatalf("DefaultMaxLength = %d", DefaultMaxLength)
	}
	ok := strings.Repeat("ü", 4096)
	over := strings.Repeat("ü", 4097)
	for _, o := range []Options{{}, {MaxLength: 4096}} {
		if _, err := o.Encode(ok); err != nil {
			t.Fatalf("%+v: Encode of 4096 code points: %v", o, err)
		}
		if _, err := o.Encode(over); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("%+v: Encode of 4097 code points: %v, want ErrTooLarge", o, err)
		}
		if _, err := o.Decode(encodeNoLimit(t, over)); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("%+v: Decode to 4097 code points: %v, want ErrTooLarge", o, err)
		}
		if dec, err := o.Decode(encodeNoLimit(t, ok)); err != nil || dec != ok {
			t.Fatalf("%+v: Decode to 4096 code points: %v", o, err)
		}
	}
	if _, err := Encode(over); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Encode: %v", err)
	}
	if _, err := Decode(encodeNoLimit(t, over)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Decode: %v", err)
	}
	// Basic code points count too, and are refused before decoding.
	if _, err := Decode(strings.Repeat("a", 4097) + "-"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Decode of 4097 basic code points: %v", err)
	}
	small := Options{MaxLength: 3}
	if _, err := small.Encode("üüüü"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("MaxLength 3: %v", err)
	}
	if d, err := (Options{MaxLength: -1}).Decode(encodeNoLimit(t, over)); err != nil || d != over {
		t.Fatalf("no limit: %v", err)
	}
}

// TestHostileLabelFast: the review's 80k-rune label is refused quickly.
func TestHostileLabelFast(t *testing.T) {
	s := strings.Repeat("一丁", 40000)
	start := time.Now()
	if _, err := Encode(s); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
	if d := time.Since(start); d > testutil.Scale(time.Second) {
		t.Fatalf("took %v", d)
	}
}
