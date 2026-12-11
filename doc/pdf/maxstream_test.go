package pdf

import (
	"bytes"
	"math"
	"strings"
	"testing"
)

// TestMaxStreamSizeNegativeUnlimited is issue #108 (DECISIONS.md,
// 2026-12-09): zero MaxStreamSize means 512 MiB, and a negative value
// means no limit (a cap far above any real file, so the per-page sums
// cannot overflow).
func TestMaxStreamSizeNegativeUnlimited(t *testing.T) {
	b := minimalPDF("BT /F1 12 Tf 10 50 Td (hello) Tj ET")
	for _, tc := range []struct{ in, want int64 }{
		{0, 512 << 20},
		{-1, min(math.MaxInt64/4, math.MaxInt)},
		{1 << 20, 1 << 20},
	} {
		r, err := Open(bytes.NewReader(b), int64(len(b)), &Options{MaxStreamSize: tc.in})
		if err != nil {
			t.Fatal(err)
		}
		if r.opt.MaxStreamSize != tc.want {
			t.Errorf("MaxStreamSize %d: limit %d, want %d", tc.in, r.opt.MaxStreamSize, tc.want)
		}
		if s, err := r.Text(); err != nil || !strings.Contains(s, "hello") {
			t.Errorf("MaxStreamSize %d: Text %q, %v", tc.in, s, err)
		}
	}
}
