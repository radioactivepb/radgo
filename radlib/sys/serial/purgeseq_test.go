package serial

import "testing"

func TestPurgedDuring(t *testing.T) {
	for _, c := range []struct {
		before, after uint64
		want          bool
	}{
		{0, 0, false}, // no purge at all: an abort means the port is lost
		{4, 4, false}, // purges done before the Write began
		{3, 3, true},  // a purge was running when the Write took its count
		{3, 4, true},  // ... and finished during the Write
		{4, 5, true},  // a purge began during the Write
		{4, 6, true},  // a whole purge ran during the Write
	} {
		if got := purgedDuring(c.before, c.after); got != c.want {
			t.Errorf("purgedDuring(%d, %d) = %v, want %v", c.before, c.after, got, c.want)
		}
	}
}
