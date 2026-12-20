package altsvc

import (
	"strconv"
	"testing"
	"time"
)

// TestMaxOriginsNegativeUnlimited is issue #108 (DECISIONS.md,
// 2026-12-09): zero MaxOrigins means the default (1000), and a negative
// value means no limit.
func TestMaxOriginsNegativeUnlimited(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ max, want int }{{0, 1000}, {-1, 1100}, {10, 10}} {
		c := &Cache{MaxOrigins: tc.max}
		for i := 0; i < 1100; i++ {
			if err := c.Store("https://o"+strconv.Itoa(i)+".test:443", `h3=":443"; ma=3600`, now); err != nil {
				t.Fatal(err)
			}
		}
		n := 0
		for i := 0; i < 1100; i++ {
			if len(c.Lookup("https://o"+strconv.Itoa(i)+".test:443", "", now)) > 0 {
				n++
			}
		}
		if n != tc.want {
			t.Errorf("MaxOrigins %d: %d origins kept, want %d", tc.max, n, tc.want)
		}
	}
}
