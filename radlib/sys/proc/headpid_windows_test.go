//go:build windows

package proc

import (
	"context"
	"syscall"
	"testing"
	"time"
)

// TestProcGroupHeadKeepsPID: while the group is open, the head's process
// ID stays the head's, ended and reaped as it is, so that a signal to the
// group can't reach another process that got the ID.
func TestProcGroupHeadKeepsPID(t *testing.T) {
	g, err := Start(procHelperCmd("succeed"))
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := g.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	// Windows frees the ID of an ended process once no handle to it is
	// open, and then opening it fails.
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(g.PID()))
	if err != nil {
		t.Fatalf("the head's PID %d is free: %v", g.PID(), err)
	}
	defer syscall.CloseHandle(h)
	var creation, exit, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		t.Fatal(err)
	}
	if start := time.Unix(0, creation.Nanoseconds()); !g.head.Start.IsZero() && !start.Equal(g.head.Start) {
		t.Errorf("PID %d is another process: started %v, the head %v", g.PID(), start, g.head.Start)
	}
}
