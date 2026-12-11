package httpencoding

import (
	"errors"
	"math"
	"net/http"
	"slices"
	"testing"
)

func TestParseCodings(t *testing.T) {
	for _, tc := range []struct {
		in   []string
		want []string
		err  error
	}{
		{nil, nil, nil},
		{[]string{"identity"}, nil, nil},
		{[]string{"GZIP"}, []string{"gzip"}, nil},
		{[]string{"x-gzip, , br"}, []string{"gzip", "br"}, nil},
		{[]string{"deflate", "zstd"}, []string{"deflate", "zstd"}, nil},
		{[]string{"compress"}, nil, ErrUnsupported},
		{[]string{"dcz"}, nil, ErrUnsupported},
		{[]string{"gzip, gzip, gzip, gzip, gzip"}, nil, ErrTooManyCodings},
	} {
		h := http.Header{"Content-Encoding": tc.in}
		got, err := ParseCodings(h)
		if !errors.Is(err, tc.err) || !slices.Equal(got, tc.want) {
			t.Errorf("ParseCodings(%q) = %q, %v; want %q, %v", tc.in, got, err, tc.want, tc.err)
		}
	}
}

func TestErrorsWrap(t *testing.T) {
	if !errors.Is(ErrExpansion, ErrTooLarge) || !errors.Is(ErrWindow, ErrTooLarge) {
		t.Fatal("ErrExpansion and ErrWindow must wrap ErrTooLarge")
	}
	e := &DecodeError{Coding: "br", Err: ErrCorrupt, Cause: errors.New("brotli: corrupt stream")}
	if !errors.Is(e, ErrCorrupt) || e.Error() != "httpencoding: br: corrupt encoded body: brotli: corrupt stream" {
		t.Fatalf("got %q", e.Error())
	}
}

func TestLimitsDefaults(t *testing.T) {
	var l Limits
	if l.maxDecoded() != DefaultMaxDecodedBytes || l.maxExpansion() != DefaultMaxExpansion {
		t.Fatal("zero Limits must mean the defaults")
	}
}

// TestLimitsNegativeUnlimited is issue #108 (DECISIONS.md, 2026-12-09):
// a negative Limits field means no limit.
func TestLimitsNegativeUnlimited(t *testing.T) {
	l := Limits{MaxDecodedBytes: -1, MaxExpansion: -5}
	if l.maxDecoded() != math.MaxInt64 {
		t.Errorf("negative MaxDecodedBytes: %d, want no limit", l.maxDecoded())
	}
	if l.expanded(math.MaxInt64, 1) {
		t.Error("negative MaxExpansion must not trip")
	}
}

func TestDecodeErrorNilErr(t *testing.T) {
	if got := (&DecodeError{}).Error(); got != "httpencoding: decode error" {
		t.Fatalf("got %q", got)
	}
	if len((&DecodeError{}).Unwrap()) != 0 {
		t.Fatal("Unwrap of an empty DecodeError must be empty")
	}
}

func TestExpandedNoOverflow(t *testing.T) {
	huge := &Limits{MaxExpansion: math.MaxInt}
	if huge.expanded(1<<40, 1<<10) || huge.expanded(math.MaxInt64, math.MaxInt64/2) {
		t.Fatal("MaxInt ratio must not trip")
	}
	var def Limits
	if def.expanded(ExpansionGrace, 0) {
		t.Fatal("grace bytes must not trip")
	}
	w := int64(ExpansionGrace / 1000)
	if !def.expanded(ExpansionGrace+1, 0) || def.expanded(1000*(w+1), w+1) || !def.expanded(1000*(w+2), w+1) {
		t.Fatal("ratio check wrong")
	}
	// WPT fetch/content-encoding/br/big-br-body: 49 wire bytes, 27,000,000 decoded.
	if def.expanded(27000000, 49) {
		t.Fatal("WPT big-br-body must pass")
	}
}
