//go:build windows && go1.25

package fswatch

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// TestRDCWReopensDuringTransient: a polled root whose scans have begun to
// fail with a transient error, still unreported, gets a handle. From then
// on only an event rescans it, so the error is reported at that moment,
// once, and not lost (#170).
func TestRDCWReopensDuringTransient(t *testing.T) {
	dir := t.TempDir()
	f := fakeTransient(t)
	var fail atomic.Bool
	fail.Store(true)
	openFault = func(string) error {
		if fail.Load() {
			return errors.New("not now")
		}
		return nil
	}
	oldAfter, oldReport := reopenAfter, transientReportAfter
	reopenAfter, transientReportAfter = 0, time.Hour
	t.Cleanup(func() { openFault, reopenAfter, transientReportAfter = nil, oldAfter, oldReport })
	w := newW(t, nil)
	if err := w.Add(dir); err != nil {
		t.Fatal(err)
	}
	f.set(errBusy)
	if evs, errs := after(w, 3*fallbackPollInterval); len(evs)+len(errs) != 0 {
		t.Fatalf("while polled: events %v, errors %v, want none", evs, errs)
	}
	fail.Store(false)
	evs, errs := after(w, 4*fallbackPollInterval)
	if p, h := polledRoots(w); p != 0 || h != 1 {
		t.Fatalf("%d roots polled, %d handles; want 0 and 1", p, h)
	}
	if len(evs) != 0 || len(errs) != 1 || !errors.Is(errs[0], errBusy) {
		t.Errorf("with the handle: events %v, errors %v, want the error once", evs, errs)
	}
}
