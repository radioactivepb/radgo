//go:build go1.25

package fswatch

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// #170: a file deleted while a virus scanner holds it answers "access
// denied" until the scanner lets go, and the poller reported that. A
// transient error is now silent until it has lasted transientReportAfter.

var errBusy = errors.New("held by a scanner")

// fakeScan stands in for rescanRoot: every scan returns snap and err.
type fakeScan struct {
	mu    sync.Mutex
	snap  map[string]entry
	err   error
	took  time.Duration // how long a scan that may retry takes
	onces []bool        // the once argument of each scan
}

func (f *fakeScan) set(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (f *fakeScan) scan(_ string, _ bool, old map[string]entry, once bool) (map[string]entry, error) {
	f.mu.Lock()
	snap, err, took := f.snap, f.err, f.took
	f.onces = append(f.onces, once)
	f.mu.Unlock()
	if !once {
		time.Sleep(took)
	}
	if err != nil {
		return nil, err
	}
	if snap == nil {
		snap = old
	}
	return snap, nil
}

// fakeTransient makes errBusy transient and rescans go to the returned
// fakeScan.
func fakeTransient(t *testing.T) *fakeScan {
	f := &fakeScan{}
	savedScan, savedTransient := rescanRoot, isTransient
	t.Cleanup(func() { rescanRoot, isTransient = savedScan, savedTransient })
	rescanRoot = f.scan
	isTransient = func(err error) bool { return errors.Is(err, errBusy) }
	return f
}

// watchFake polls n files every 100 ms. It is called in a synctest bubble,
// and the caller closes the watcher.
func watchFake(t *testing.T, n int) (*Watcher, []string) {
	dir := t.TempDir()
	w, err := New(&Options{PollInterval: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for i := range n {
		p := filepath.Join(dir, "conf"+string(rune('a'+i)))
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := w.Add(p); err != nil {
			t.Fatal(err)
		}
		files = append(files, p)
	}
	return w, files
}

// after lets d pass and returns what arrived.
func after(w *Watcher, d time.Duration) (evs []Event, errs []error) {
	end := time.After(d)
	for {
		select {
		case ev := <-w.Events:
			evs = append(evs, ev)
		case err := <-w.Errors:
			errs = append(errs, err)
		case <-end:
			return evs, errs
		}
	}
}

func TestIssue170ErrorEnds(t *testing.T) {
	for _, c := range []struct {
		name string
		snap map[string]entry
		err  error
		op   Op
	}{
		{"removed", nil, fs.ErrNotExist, Remove},
		{"written", map[string]entry{"": {size: 99}}, nil, Write},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := fakeTransient(t)
			synctest.Test(t, func(t *testing.T) {
				w, files := watchFake(t, 1)
				defer w.Close()
				f.set(errBusy)
				evs, errs := after(w, 1500*time.Millisecond)
				if len(evs) != 0 || len(errs) != 0 {
					t.Fatalf("while busy: events %v, errors %v", evs, errs)
				}
				f.mu.Lock()
				f.snap, f.err = c.snap, c.err
				f.mu.Unlock()
				evs, errs = after(w, 5*time.Second)
				if len(errs) != 0 || len(evs) != 1 || evs[0].Name != files[0] || !evs[0].Op.Has(c.op) {
					t.Errorf("afterwards: events %v, errors %v; want one %v", evs, errs, c.op)
				}
			})
		})
	}
}

func TestIssue170ErrorStays(t *testing.T) {
	f := fakeTransient(t)
	synctest.Test(t, func(t *testing.T) {
		w, _ := watchFake(t, 1)
		defer w.Close()
		for round := range 2 { // a success starts over
			f.set(errBusy)
			if evs, errs := after(w, 1900*time.Millisecond); len(evs)+len(errs) != 0 {
				t.Errorf("round %d, before 2 s: events %v, errors %v", round, evs, errs)
			}
			evs, errs := after(w, 10*time.Second)
			if len(evs) != 0 || len(errs) != 1 || !errors.Is(errs[0], errBusy) {
				t.Errorf("round %d: events %v, errors %v; want the error once", round, evs, errs)
			}
			f.set(nil)
			if evs, errs := after(w, time.Second); len(evs)+len(errs) != 0 {
				t.Errorf("round %d, after it ended: events %v, errors %v", round, evs, errs)
			}
		}
	})
}

// An error that is not transient is reported at once, each time, as before,
// and the time spent failing before it does not count afterwards.
func TestIssue170OtherError(t *testing.T) {
	f := fakeTransient(t)
	synctest.Test(t, func(t *testing.T) {
		w, _ := watchFake(t, 1)
		defer w.Close()
		f.set(errBusy)
		after(w, 1500*time.Millisecond)
		other := errors.New("disk on fire")
		f.set(other)
		if _, errs := after(w, 250*time.Millisecond); len(errs) < 2 || errs[0] != other {
			t.Errorf("other error: %v, want it at every tick", errs)
		}
		f.set(errBusy)
		if _, errs := after(w, 1500*time.Millisecond); len(errs) != 0 {
			t.Errorf("busy again: %v, want silence", errs)
		}
	})
}

// Only a root's first failing scan may retry, and Close waits for at most
// the one scan that is running.
func TestIssue170Close(t *testing.T) {
	f := fakeTransient(t)
	f.took = 150 * time.Millisecond
	synctest.Test(t, func(t *testing.T) {
		w, _ := watchFake(t, 20)
		f.set(errBusy)
		time.Sleep(200 * time.Millisecond) // inside the first round
		start := time.Now()
		w.Close()
		if d := time.Since(start); d > f.took {
			t.Errorf("Close during the first tries took %v", d)
		}
	})

	f.onces = nil
	synctest.Test(t, func(t *testing.T) {
		w, _ := watchFake(t, 3)
		after(w, 2*time.Second)
		start := time.Now()
		w.Close()
		if d := time.Since(start); d > 0 {
			t.Errorf("Close during a streak took %v", d)
		}
	})
	f.mu.Lock()
	defer f.mu.Unlock()
	retried := 0
	for _, once := range f.onces {
		if !once {
			retried++
		}
	}
	if retried != 3 || len(f.onces) <= 6 {
		t.Errorf("%d of %d scans could retry, want the first of each of 3 roots", retried, len(f.onces))
	}
}

// A root that only an event gets rescanned has no next try: its error is
// reported at once. Once it is rescanned on a timer (it became polled),
// the same streak is not reported again.
func TestIssue170EventOnly(t *testing.T) {
	f := fakeTransient(t)
	synctest.Test(t, func(t *testing.T) {
		w, files := watchFake(t, 1)
		w.Close() // only direct rescans from here
		s := w.be.(*poller).scanner
		errc := make(chan error, 8)
		s.w = &Watcher{errors: errc, done: make(chan struct{})}
		eventOnly := true
		s.eventOnly = func(string) bool { return eventOnly }
		f.set(errBusy)
		s.rescan(files[0])
		if len(errc) != 1 {
			t.Fatalf("event-only root: %d errors, want 1", len(errc))
		}
		eventOnly = false
		time.Sleep(transientReportAfter)
		s.rescan(files[0])
		if len(errc) != 1 {
			t.Errorf("then on a timer: %d errors, want still 1", len(errc))
		}
	})
}
