package proc

import (
	"context"
	"testing"
	"time"
)

// TestProcKillFallback ends a tree with kill(2), as on kernels before
// pidfd_open (Linux 5.3).
func TestProcKillFallback(t *testing.T) {
	noPidfd.Lock()
	old := noPidfd.set
	noPidfd.set = true
	noPidfd.Unlock()
	defer func() {
		noPidfd.Lock()
		noPidfd.set = old
		noPidfd.Unlock()
	}()
	g, kids := procStartGroup(t, "tree:2:ignoreterm")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := EndTree(ctx, g.PID(), 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for _, k := range kids {
		if procAlive(k) {
			t.Errorf("child %d still running", k)
		}
	}
}

func TestProcClockTicks(t *testing.T) {
	if hz := clockTicks(); hz == 0 || hz > 10000 {
		t.Errorf("clockTicks = %d", hz)
	}
	if bootTime().IsZero() || time.Since(bootTime()) < 0 {
		t.Errorf("bootTime = %v", bootTime())
	}
}
