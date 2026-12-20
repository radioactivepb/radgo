package pkcs12

import (
	"errors"
	"math"
	"testing"
)

// TestDecodeLimitsNegativeUnlimited is issue #108 (DECISIONS.md,
// 2026-12-09): a zero limit means its default, and a negative one means
// no limit. In v0.5.1 a negative limit meant its default.
func TestDecodeLimitsNegativeUnlimited(t *testing.T) {
	if got, want := decodeLimits(nil), (DecodeOptions{MaxIterations: DefaultMaxIterations, MaxTotalIterations: DefaultMaxTotalIterations, MaxBags: DefaultMaxBags}); got != want {
		t.Errorf("zero: %+v, want %+v", got, want)
	}
	for _, v := range []int{-1, math.MinInt} {
		o := decodeLimits(&DecodeOptions{AllowNoMAC: true, MaxIterations: v, MaxTotalIterations: v, MaxBags: v})
		if want := (DecodeOptions{AllowNoMAC: true, MaxIterations: math.MaxInt, MaxTotalIterations: math.MaxInt, MaxBags: math.MaxInt}); o != want {
			t.Errorf("%d: %+v, want %+v", v, o, want)
		}
		// With no total limit, nothing is ever refused for the total.
		b := budget{perKDF: o.MaxIterations, total: o.MaxTotalIterations, left: o.MaxTotalIterations}
		if err := b.charge(math.MaxInt, 3); err != nil {
			t.Errorf("%d: charge: %v", v, err)
		}
	}
	// A limited total is still charged per derivation.
	b := budget{perKDF: 10, total: 25, left: 25}
	if err := b.charge(10, 2); err != nil {
		t.Fatal(err)
	}
	if err := b.charge(10, 1); !errors.Is(err, ErrTooLarge) {
		t.Errorf("over the total: %v", err)
	}

	// More bags than DefaultMaxBags: refused by zero, read by -1.
	pb, priv := smallPFX(t, "pw", 1, DefaultMaxBags)
	data := pb.bytes(t, 1)
	if _, _, _, err := DecodeChainWith(data, "pw", nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxBags 0: got %v, want ErrTooLarge", err)
	}
	key, _, _, err := DecodeChainWith(data, "pw", &DecodeOptions{MaxBags: -1})
	if err != nil || !priv.Equal(key) {
		t.Errorf("MaxBags -1: %v", err)
	}
}
