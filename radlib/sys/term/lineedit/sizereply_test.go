package lineedit

import "testing"

func TestSizeReply(t *testing.T) {
	for _, c := range []struct {
		reply      string
		cols, rows int
		ok         bool
	}{
		{"\x1b[8;24;80t", 80, 24, true},
		{"\x1b[8;65535;65535t", 65535, 65535, true},
		{"\x1b[8;24;65536t", 0, 0, false}, // no terminal has that: the region would try each width
		{"\x1b[8;24;4611686018427387904t", 0, 0, false},
		{"\x1b[8;0;80t", 0, 0, false},
		{"\x1b[8;24;-80t", 0, 0, false},
		{"\x1b[8;24t", 0, 0, false},
		{"\x1b[4;600;800t", 0, 0, false}, // in pixels
		{"\x1b[8;24;80R", 0, 0, false},
	} {
		cols, rows, ok := sizeReply([]byte(c.reply))
		if ok != c.ok || ok && (cols != c.cols || rows != c.rows) {
			t.Errorf("%q: %d, %d, %v", c.reply, cols, rows, ok)
		}
	}
}
