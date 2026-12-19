package launcher

import (
	"sync"
	"testing"
	"time"
)

// flashFake is a backend that flashes the way the Windows one does
// (#571): apply records the request, flush calls fn with no lock held.
type flashFake struct {
	launcherFake
	flash flasher
}

func (f *flashFake) apply(st state, what field) error {
	if what&fieldUrgent != 0 {
		f.flash.request(st.urgent)
	}
	return f.launcherFake.apply(st, what)
}

func (f *flashFake) close(st state) error {
	if st.urgent {
		f.flash.request(false)
	}
	return f.launcherFake.close(st)
}

func (f *flashFake) flush() { f.flash.flush() }

// noDeadlock fails the test if fn does not return in time.
func noDeadlock(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: deadlock", what)
	}
}

// TestLauncherFlashUnlocked: the flash call runs with the Entry
// unlocked, so a window procedure that FlashWindowEx re-enters (it
// sends WM_NCACTIVATE) may call the Entry's setters (#571).
func TestLauncherFlashUnlocked(t *testing.T) {
	f := &flashFake{}
	e := &Entry{st: initialState(), be: f}
	var got []bool
	f.flash.fn = func(on bool) {
		got = append(got, on)
		if on {
			// The window procedure, run inside FlashWindowEx on the
			// window's thread, withdraws the request and sets a count.
			if err := e.SetUrgent(false); err != nil {
				t.Error(err)
			}
			if err := e.SetCount(2); err != nil {
				t.Error(err)
			}
		}
	}
	noDeadlock(t, "SetUrgent from the window procedure", func() {
		if err := e.SetUrgent(true); err != nil {
			t.Error(err)
		}
	})
	if len(got) != 2 || !got[0] || got[1] {
		t.Errorf("flash calls %v, want [true false]", got)
	}
	if e.st.urgent || e.st.count != 2 {
		t.Errorf("state %+v", e.st)
	}
	// Each request is applied, even one equal to the last: a stop also
	// ends a flash started elsewhere on the window.
	got = nil
	if err := e.SetUrgent(false); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] {
		t.Errorf("SetUrgent(false) again: flash calls %v, want [false]", got)
	}
	// Close stops a flash the Entry started, after unlocking.
	f.flash.fn = func(bool) {}
	if err := e.SetUrgent(true); err != nil {
		t.Fatal(err)
	}
	got = nil
	f.flash.fn = func(on bool) {
		got = append(got, on)
		if err := e.SetUrgent(true); err != ErrClosed {
			t.Errorf("SetUrgent in Close's flash: %v, want ErrClosed", err)
		}
	}
	noDeadlock(t, "Close", func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	})
	if len(got) != 1 || got[0] {
		t.Errorf("Close: flash calls %v, want [false]", got)
	}
}

// TestLauncherFlashCoalesce: setters from many goroutines never run the
// flash call at once, and the last request is the one shown.
func TestLauncherFlashCoalesce(t *testing.T) {
	f := &flashFake{}
	e := &Entry{st: initialState(), be: f}
	var mu sync.Mutex
	var running, calls int
	var last bool
	f.flash.fn = func(on bool) {
		mu.Lock()
		running++
		if running > 1 {
			t.Error("flash calls overlap")
		}
		calls++
		mu.Unlock()
		time.Sleep(time.Millisecond)
		mu.Lock()
		running--
		last = on
		mu.Unlock()
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 20 {
				e.SetUrgent((i+j)%2 == 0)
			}
		}()
	}
	wg.Wait()
	if err := e.SetUrgent(true); err != nil {
		t.Fatal(err)
	}
	if !last || calls == 0 || calls > 161 {
		t.Errorf("last flash %v after %d calls; want true", last, calls)
	}
}
