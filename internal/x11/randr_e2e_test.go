package x11

import (
	"math"
	"os"
	"slices"
	"testing"
	"time"
)

// TestRandRE2E reads the monitors of a real X server (Xvfb, with
// RADUI_E2E=1 and DISPLAY set), adds one with RRSetMonitor, and gives the
// CRTC a mode with timings, checking what Monitors reports each time.
// It first removes what a killed run may have left on the server, and
// holds LockE2E throughout, so it can run in parallel with window's
// TestX11MonitorE2E on one server.
func TestRandRE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	// Held to the end: window's TestX11MonitorE2E changes the same CRTC.
	release, err := LockE2E(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	c, err := Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rr, err := c.NewRandR()
	if err != nil {
		t.Skipf("no RandR 1.2: %v", err)
	}
	if err := rr.RemoveE2ELeftovers(); err != nil {
		t.Fatalf("removing a killed run's leftovers: %v", err)
	}
	ms, err := rr.Monitors()
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) == 0 || ms[0].W == 0 || ms[0].H == 0 {
		t.Fatalf("RandR %d.%d monitors %+v", rr.Major, rr.Minor, ms)
	}
	start := len(ms)

	// A mode with timings gives a refresh rate (Xvfb's own have none).
	outs, want, restore, err := rr.SwapCrtcMode(E2EModeX11, 75)
	if err != nil {
		t.Fatalf("setting a mode: %v", err)
	}
	ms, err = rr.Monitors()
	if rerr := restore(); rerr != nil {
		t.Errorf("restoring the mode: %v", rerr)
	}
	if math.Abs(want-75) > 0.01 {
		t.Errorf("test mode at %v Hz, want 75", want)
	}
	i := slices.IndexFunc(ms, func(m Monitor) bool { return slices.Contains(m.Outputs, outs[0]) })
	if err != nil || i < 0 || math.Abs(ms[i].Refresh-want) > 1e-9 {
		t.Fatalf("monitors with a 75 Hz mode: %+v %v", ms, err)
	}
	if ms, _ = rr.Monitors(); len(ms) != start {
		t.Fatalf("monitors after restoring: %+v", ms)
	}

	if !rr.atLeast(5) {
		t.Skip("RandR older than 1.5: no RRSetMonitor")
	}
	name, err := c.InternAtom(E2EMonitorX11, false)
	if err != nil {
		t.Fatal(err)
	}
	root := c.Screen().Root
	if err := c.ChangeWindowAttributes(root, Values{{Bit: CWEventMask, Val: StructureNotifyMask}}); err != nil {
		t.Fatal(err)
	}
	c.Sync()
	c.Events()
	if err := rr.SetMonitor(Monitor{Name: name, X: 10, Y: 20, W: 300, H: 200}); err != nil {
		t.Fatal(err)
	}
	defer rr.DeleteMonitor(name)
	// RRSetMonitor is announced with a ConfigureNotify of the root
	// window (Xorg's RRSendConfigNotify), not with a RandR event.
	seen := false
	for end := time.Now().Add(2 * time.Second); !seen && time.Now().Before(end); {
		c.Wait(50 * time.Millisecond)
		for _, ev := range c.Events() {
			seen = seen || Code(ev) == EvConfigureNotify && EventWindow(ev) == root
		}
	}
	if !seen {
		t.Error("no root ConfigureNotify after RRSetMonitor")
	}
	ms, err = rr.Monitors()
	if i := slices.IndexFunc(ms, func(m Monitor) bool { return m.Name == name }); err != nil || len(ms) != start+1 || i < 0 ||
		ms[i].X != 10 || ms[i].Y != 20 || ms[i].W != 300 || ms[i].H != 200 || ms[i].Refresh != 0 {
		t.Fatalf("monitors after RRSetMonitor: %+v %v", ms, err)
	}
	if err := rr.DeleteMonitor(name); err != nil {
		t.Fatal(err)
	}
	if ms, _ = rr.Monitors(); len(ms) != start {
		t.Fatalf("monitors after RRDeleteMonitor: %+v", ms)
	}
}

// TestLockE2EHeld checks LockE2E while the lock is held: a second
// LockE2E gives up with an error after its timeout, leaves the server
// ungrabbed, and the lock can be taken again once released (twice).
func TestLockE2EHeld(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	release, err := LockE2E(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	start := time.Now()
	r2, err := LockE2E(200 * time.Millisecond)
	if err == nil {
		r2()
		t.Fatal("second LockE2E took the held lock")
	}
	if r2 != nil {
		t.Errorf("second LockE2E returned a release func with error %v", err)
	}
	if d := time.Since(start); d < 200*time.Millisecond || d > 5*time.Second {
		t.Errorf("second LockE2E gave up after %v, want about 200ms", d)
	}

	// A third connection gets a round trip: the server is not grabbed.
	c, err := Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	done := make(chan error, 1)
	go func() { done <- c.Sync() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("round trip on a third connection: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no round trip on a third connection: server left grabbed")
	}

	release()
	release() // idempotent
	r3, err := LockE2E(5 * time.Second)
	if err != nil {
		t.Fatalf("taking the lock after release: %v", err)
	}
	r3()
}
