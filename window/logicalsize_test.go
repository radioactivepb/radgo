package window

import (
	"fmt"
	"testing"
)

// logicalSize picks the nearest logical size whose framebuffer covers
// every device pixel of the window, rounding up where the nearest one
// would leave a strip along the right or bottom edge unpainted.
func TestLogicalSize(t *testing.T) {
	for _, tc := range []struct {
		px    int
		scale float64
		want  int
	}{
		{0, 1, 1}, {1, 2, 1}, {1920, 1, 1920}, {1920, 1.5, 1280}, {1001, 1.5, 667},
		{6, 1.75, 4},      // nearest is 3, whose framebuffer is 5 pixels
		{10, 2.25, 5},     // nearest is 4: 9 pixels
		{1920, 2.25, 854}, // nearest is 853: 1919 pixels
		{10, 3, 4},        // nearest is 3: 9 pixels
		{799, 3, 267},     // nearest is 266: 798 pixels
		{1000, 1.25, 800}, // exact
		{1003, 1.25, 802}, // nearest: 802 gives 1002.5, which rounds to 1003
	} {
		if got := logicalSize(tc.px, tc.scale); got != tc.want {
			t.Errorf("logicalSize(%d, %v) = %d, want %d", tc.px, tc.scale, got, tc.want)
		}
	}
	// Over a range of sizes, the framebuffer always covers the window
	// and is never more than one logical pixel bigger than needed.
	for _, s := range []float64{1, 1.25, 1.5, 1.75, 2, 2.25, 2.5, 3} {
		t.Run(fmt.Sprint(s), func(t *testing.T) {
			for px := 1; px <= 4000; px++ {
				n := logicalSize(px, s)
				if fb := scaled(n, s); fb < px {
					t.Fatalf("logicalSize(%d, %v) = %d: framebuffer %d falls short", px, s, n, fb)
				}
				if n > 1 && scaled(n-2, s) >= px {
					t.Fatalf("logicalSize(%d, %v) = %d: %d would cover it too", px, s, n, n-2)
				}
			}
		})
	}
}
