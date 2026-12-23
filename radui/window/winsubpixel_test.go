package window

import "testing"

func TestWinSubpixel(t *testing.T) {
	for _, tc := range []struct {
		on                bool
		kind, orient, rot uint32
		want              Subpixel
	}{
		{true, 2, 1, 0, SubpixelRGB}, // the usual setting
		{true, 2, 0, 0, SubpixelBGR},
		{true, 2, 1, 2, SubpixelBGR}, // upside down
		{true, 2, 0, 2, SubpixelRGB},
		{true, 2, 1, 1, SubpixelNone}, // on its side
		{true, 2, 1, 3, SubpixelNone},
		{true, 1, 1, 0, SubpixelNone}, // standard smoothing
		{false, 2, 1, 0, SubpixelNone},
	} {
		if got := winSubpixel(tc.on, tc.kind, tc.orient, tc.rot); got != tc.want {
			t.Errorf("%+v: %d", tc, got)
		}
	}
}
