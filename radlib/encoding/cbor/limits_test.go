package cbor

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

// Issue #108 (DECISIONS.md, 2026-12-09): zero means the default and a
// negative value means no limit, for DecOptions.MaxDepth and
// Decoder.MaxItemSize. The decoder is recursive, so no depth limit is
// capped at noLimitDepth.
func TestNegativeLimitsUnlimited(t *testing.T) {
	nest := func(n int) []byte { return append(bytes.Repeat([]byte{0x81}, n), 0) }
	var x any
	if err := (DecOptions{MaxDepth: 0}).Unmarshal(nest(600), &x); err == nil {
		t.Fatal("MaxDepth 0, depth 600: accepted")
	}
	if err := (DecOptions{MaxDepth: -1}).Unmarshal(nest(600), &x); err != nil {
		t.Fatalf("MaxDepth -1, depth 600: %v", err)
	}
	if err := (DecOptions{MaxDepth: -1}).Unmarshal(nest(noLimitDepth), &x); err != nil {
		t.Fatalf("MaxDepth -1, depth %d: %v", noLimitDepth, err)
	}
	err := (DecOptions{MaxDepth: -1}).Unmarshal(nest(noLimitDepth+1), &x)
	if err == nil || !strings.Contains(err.Error(), "nesting too deep") {
		t.Fatalf("MaxDepth -1, depth %d: %v, want nesting too deep", noLimitDepth+1, err)
	}
	// The stream Decoder uses the same options.
	dec := NewDecoder(bytes.NewReader(nest(600)))
	dec.SetOptions(DecOptions{MaxDepth: -1})
	if err := dec.Decode(&x); err != nil {
		t.Fatalf("Decoder, MaxDepth -1, depth 600: %v", err)
	}

	// A byte string one byte over the 64 MiB default item size.
	n := 64<<20 + 1
	hdr := []byte{0x5a, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}
	stream := func() io.Reader {
		return io.MultiReader(bytes.NewReader(hdr), io.LimitReader(zeros{}, int64(n)))
	}
	var s []byte
	if err := NewDecoder(stream()).Decode(&s); err == nil {
		t.Fatal("MaxItemSize 0, 64 MiB + 1 item: accepted")
	}
	dec = NewDecoder(stream())
	dec.MaxItemSize = -1
	if err := dec.Decode(&s); err != nil || len(s) != n {
		t.Fatalf("MaxItemSize -1, 64 MiB + 1 item: %d bytes, %v", len(s), err)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
