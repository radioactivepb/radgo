//go:build linux

package window

import (
	"bytes"
	"strings"
	"testing"
)

// Wayland clipboard and drop data longer than the limit is an error, not
// the first limit bytes reported as the whole (#163); data up to the
// limit is read whole.
func TestReadAtMost(t *testing.T) {
	for _, tc := range []struct {
		n       int
		wantErr bool
	}{{0, false}, {9, false}, {10, false}, {11, true}, {1000, true}} {
		data, err := readAtMost(strings.NewReader(strings.Repeat("x", tc.n)), 10)
		if (err != nil) != tc.wantErr {
			t.Errorf("%d bytes: err = %v, want error %v", tc.n, err, tc.wantErr)
		}
		if err == nil && !bytes.Equal(data, bytes.Repeat([]byte("x"), tc.n)) {
			t.Errorf("%d bytes: read %d", tc.n, len(data))
		}
	}
	if maxReceive != 64<<20 {
		t.Errorf("maxReceive = %d", maxReceive)
	}
}
