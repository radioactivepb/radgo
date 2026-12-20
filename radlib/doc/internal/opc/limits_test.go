package opc

import (
	"bytes"
	"math"
	"testing"
)

// TestMaxPartNegativeUnlimited is issue #108 (DECISIONS.md, 2026-12-09):
// a zero maxPart means 512 MiB, and a negative one means no limit. docx
// and xlsx pass Options.MaxPartSize here.
func TestMaxPartNegativeUnlimited(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	f, _ := w.Create("a.xml", "")
	f.Write([]byte("abc"))
	w.Close()
	for _, tc := range []struct{ in, want int64 }{{0, 512 << 20}, {-1, math.MaxInt64}, {100, 100}} {
		r, err := NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()), tc.in)
		if err != nil {
			t.Fatal(err)
		}
		if r.max != tc.want {
			t.Errorf("maxPart %d: limit %d, want %d", tc.in, r.max, tc.want)
		}
		if b, err := r.Read("a.xml"); err != nil || string(b) != "abc" {
			t.Errorf("maxPart %d: %q, %v", tc.in, b, err)
		}
	}
}
