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

// TestMaxStreamSizeMaxInt64 is from the #165 pattern sweep (Addendum 20,
// V3 class): MaxStreamSize math.MaxInt64 made the inflate limit max+1
// wrap negative (with no MaxDecodeTotal), so every Flate stream decoded
// to nothing. Values above the no-limit cap now mean no limit, as a
// negative value does.
func TestMaxStreamSizeMaxInt64(t *testing.T) {
	data := budgetPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		flateStream("", []byte("BT /F1 12 Tf 10 50 Td (hello) Tj ET")),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	)
	for _, max := range []int64{-1, math.MaxInt64} {
		r, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxStreamSize: max, MaxDecodeTotal: -1})
		if err != nil {
			t.Fatal(err)
		}
		if r.opt.MaxStreamSize != noLimitStream {
			t.Errorf("MaxStreamSize %d: limit %d, want %d", max, r.opt.MaxStreamSize, int64(noLimitStream))
		}
		if s, err := r.Text(); err != nil || !strings.Contains(s, "hello") {
			t.Errorf("MaxStreamSize %d: Text %q, %v", max, s, err)
		}
	}
}
