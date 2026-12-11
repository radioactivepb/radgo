package update

import (
	"context"
	"strings"
	"testing"
)

// TestMaxManifestNegativeUnlimited is issue #108 (DECISIONS.md,
// 2026-12-09): zero MaxManifest means 1 MiB, and a negative value means no
// limit, so a signed manifest over 1 MiB is read.
func TestMaxManifestNegativeUnlimited(t *testing.T) {
	f := setup(t, []byte("x"))
	f.publish(t, &Manifest{Version: "v1.0.0", Notes: strings.Repeat("n", 1<<20)})
	for _, tc := range []struct {
		max int64
		ok  bool
	}{{0, false}, {-1, true}} {
		f.u.MaxManifest = tc.max
		r, err := f.u.Check(context.Background())
		if (err == nil) != tc.ok || r != nil {
			t.Errorf("MaxManifest %d: %v, %v", tc.max, r, err)
		}
	}
}
