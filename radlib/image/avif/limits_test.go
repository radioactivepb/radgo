package avif

import (
	"testing"
)

// Issue #108 (DECISIONS.md, 2026-12-09): zero means the default and a
// negative value means no limit, for MaxPixels and MaxTotalPixels.
func TestNegativeLimitsUnlimited(t *testing.T) {
	cfg := av1CBox(probe(t, readStream(t, "still-aom.obu")).seq)
	// An 8192x8192 av01 item (2^26 pixels, over DefaultMaxPixels).
	props := []mprop{{ispeBox(8192, 8192), false}, {cfg, true}}
	big := muxStill(1, []mitem{{id: 1, typ: "av01", data: []byte{0}, props: props}})
	if _, err := (&Decoder{MaxPixels: 0}).Parse(big); err != ErrTooLarge {
		t.Fatalf("MaxPixels 0, 8192x8192: %v, want ErrTooLarge", err)
	}
	if _, err := (&Decoder{MaxPixels: -1}).Parse(big); err != nil {
		t.Fatalf("MaxPixels -1, 8192x8192: %v", err)
	}
	// MaxTotalPixels -1 alone keeps the default MaxPixels.
	if _, err := (&Decoder{MaxTotalPixels: -1}).Parse(big); err != ErrTooLarge {
		t.Fatalf("MaxTotalPixels -1, 8192x8192: %v, want ErrTooLarge", err)
	}

	// Ten frames: over a total of nine frames' pixels, but not over a
	// negative MaxTotalPixels.
	b := readStream(t, "clip-svt.obu")
	si := probe(t, b)
	first := temporalUnits(b)[0]
	tus := [][]byte{first}
	deltas := []int{1}
	for len(tus) < 10 {
		tus = append(tus, []byte{0x1A, 0x01, 0x88}) // show_existing_frame, slot 0
		deltas = append(deltas, 1)
	}
	seq := muxSequence(tus, nil, si.seq, nil, si.w, si.h, deltas, 30, -1, false)
	if _, _, err := (&Decoder{MaxTotalPixels: 9 * si.w * si.h}).DecodeAll(seq); err != ErrTooLarge {
		t.Fatalf("MaxTotalPixels of 9 frames: %v, want ErrTooLarge", err)
	}
	if a, _, err := (&Decoder{MaxTotalPixels: -1}).DecodeAll(seq); err != nil || len(a.Frames) != 10 {
		t.Fatalf("MaxTotalPixels -1: %v", err)
	}

	// Zero MaxTotalPixels with a negative MaxPixels means no total limit
	// (a caller who removes the pixel limit is not then refused one large
	// frame by DefaultMaxTotalPixels); with MaxPixels unset it is the
	// default.
	for _, c := range []struct {
		d    Decoder
		want int
	}{
		{Decoder{}, DefaultMaxTotalPixels},
		{Decoder{MaxPixels: 1 << 30}, DefaultMaxTotalPixels},
		{Decoder{MaxPixels: -1}, noLimitPixels},
		{Decoder{MaxTotalPixels: -1}, noLimitPixels},
		{Decoder{MaxTotalPixels: 5}, 5},
	} {
		if got := c.d.maxTotal(); got != c.want {
			t.Errorf("%+v: total limit %d, want %d", c.d, got, c.want)
		}
	}
}
