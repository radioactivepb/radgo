//go:build unix && !darwin

package tray

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// hostWatcher is a StatusNotifierWatcher that says whether a host is
// registered with it.
type hostWatcher struct {
	bus  *dbus.Client
	reg  chan string
	host atomic.Bool
	// asked, if set, gives the answer to each read of
	// IsStatusNotifierHostRegistered.
	asked func() bool
}

func startHostWatcher(t *testing.T, host bool, asked func(*hostWatcher) bool) *hostWatcher {
	t.Helper()
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	w := &hostWatcher{bus: bus, reg: make(chan string, 8)}
	w.host.Store(host)
	if asked != nil {
		w.asked = func() bool { return asked(w) }
	}
	w.export()
	w.takeName(t)
	return w
}

func (w *hostWatcher) export() {
	w.bus.Export(watcherPath, watcherIface, &dbus.Interface{
		Methods: map[string]dbus.Method{
			"RegisterStatusNotifierItem": {In: "s", Call: func(_ *dbus.Message, a []any) ([]any, error) {
				w.reg <- a[0].(string)
				return nil, nil
			}},
		},
		Props: map[string]dbus.Prop{
			"IsStatusNotifierHostRegistered": {Sig: "b", Get: func() any {
				if w.asked != nil {
					return w.asked()
				}
				return w.host.Load()
			}},
		},
	})
}

func (w *hostWatcher) takeName(t *testing.T) {
	t.Helper()
	if _, err := w.bus.RequestName(context.Background(), watcherName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
}

// hostRegisters is what a watcher does when a host comes.
func (w *hostWatcher) hostRegisters() {
	w.host.Store(true)
	w.bus.Emit(watcherPath, watcherIface, "StatusNotifierHostRegistered", "")
}

// retries sets the pause between looks for a test; an hour means that
// only signals can end the wait.
func retries(t *testing.T, d time.Duration) {
	a, b := hostRetry, hostRetryMax
	hostRetry, hostRetryMax = d, d
	t.Cleanup(func() { hostRetry, hostRetryMax = a, b })
}

type newResult struct {
	t   *Tray
	err error
}

// newWaiting calls New with WaitForHost on another goroutine.
func newWaiting(ctx context.Context) chan newResult {
	ch := make(chan newResult, 1)
	go func() {
		tr, err := New(ctx, &Options{ID: "x", Icon: "y", WaitForHost: true})
		ch <- newResult{tr, err}
	}()
	return ch
}

// stillWaiting checks that New has not returned after a moment.
func stillWaiting(t *testing.T, ch chan newResult) {
	t.Helper()
	select {
	case r := <-ch:
		t.Fatalf("New returned %v", r.err)
	case <-time.After(200 * time.Millisecond):
	}
}

func appeared(t *testing.T, ch chan newResult) *Tray {
	t.Helper()
	r := recv(t, ch)
	if r.err != nil {
		t.Fatal(r.err)
	}
	t.Cleanup(func() { r.t.Close() })
	return r.t
}

func unregistered(t *testing.T, w *hostWatcher) {
	t.Helper()
	if n := len(w.reg); n != 0 {
		t.Fatalf("%d registrations without a host", n)
	}
}

func TestWaitForHostContextEnds(t *testing.T) {
	for _, watcher := range []bool{false, true} {
		for _, want := range []error{context.Canceled, context.DeadlineExceeded} {
			name := "no watcher, " + want.Error()
			if watcher {
				name = "no host, " + want.Error()
			}
			t.Run(name, func(t *testing.T) {
				startBus(t)
				var w *hostWatcher
				if watcher {
					w = startHostWatcher(t, false, nil)
				}
				var ctx context.Context
				var cancel context.CancelFunc
				if want == context.Canceled {
					ctx, cancel = context.WithCancel(context.Background())
					time.AfterFunc(testutil.Scale(300*time.Millisecond), cancel)
				} else {
					ctx, cancel = context.WithTimeout(context.Background(), testutil.Scale(300*time.Millisecond))
				}
				defer cancel()
				r := recv(t, newWaiting(ctx))
				if r.t != nil || !errors.Is(r.err, ErrUnavailable) || !errors.Is(r.err, want) {
					t.Fatalf("got %v, %v", r.t, r.err)
				}
				if !strings.HasPrefix(r.err.Error(), "tray: ") {
					t.Errorf("message %q", r.err)
				}
				if w != nil {
					unregistered(t, w)
				}
			})
		}
	}
}

// The 5 seconds New allows a context without a deadline do not apply,
// and a watcher that appears later ends the wait.
func TestWaitForHostWatcherAppears(t *testing.T) {
	startBus(t)
	retries(t, time.Hour)
	d := defaultSetupTimeout
	defaultSetupTimeout = 50 * time.Millisecond
	t.Cleanup(func() { defaultSetupTimeout = d })
	ch := newWaiting(context.Background())
	stillWaiting(t, ch)
	w := startHostWatcher(t, true, nil)
	appeared(t, ch)
	recv(t, w.reg)
	if n := len(w.reg); n != 0 {
		t.Errorf("registered %d times more", n)
	}
}

func TestWaitForHostSignal(t *testing.T) {
	startBus(t)
	retries(t, time.Hour)
	ch := newWaiting(context.Background())
	stillWaiting(t, ch)
	w := startHostWatcher(t, false, nil)
	stillWaiting(t, ch)
	unregistered(t, w)
	w.hostRegisters()
	appeared(t, ch)
	recv(t, w.reg)
}

// A watcher that does not say when a host comes is asked again.
func TestWaitForHostNoSignal(t *testing.T) {
	startBus(t)
	retries(t, 10*time.Millisecond)
	w := startHostWatcher(t, false, nil)
	ch := newWaiting(context.Background())
	stillWaiting(t, ch)
	unregistered(t, w)
	w.host.Store(true)
	appeared(t, ch)
	recv(t, w.reg)
}

// The host comes between the first look and the wait: the watcher sends
// its signal and then an answer that is already out of date.
func TestWaitForHostBetweenLookAndWait(t *testing.T) {
	startBus(t)
	retries(t, time.Hour)
	var looks atomic.Int32
	w := startHostWatcher(t, false, func(w *hostWatcher) bool {
		if looks.Add(1) == 1 {
			w.hostRegisters()
			return false
		}
		return w.host.Load()
	})
	appeared(t, newWaiting(context.Background()))
	recv(t, w.reg)
}

// A watcher can have its name before it answers.
func TestWaitForHostWatcherNotReady(t *testing.T) {
	startBus(t)
	retries(t, 10*time.Millisecond)
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	w := &hostWatcher{bus: bus, reg: make(chan string, 8)}
	w.host.Store(true)
	w.takeName(t)
	ch := newWaiting(context.Background())
	stillWaiting(t, ch)
	w.export()
	appeared(t, ch)
	recv(t, w.reg)
}

// A watcher without the property is taken to have a host.
func TestWaitForHostNoProperty(t *testing.T) {
	startBus(t)
	_, reg := startWatcher(t)
	appeared(t, newWaiting(context.Background()))
	recv(t, reg)
}

// After the wait the item registers with a new watcher as ever.
func TestWaitForHostThenReregisters(t *testing.T) {
	startBus(t)
	w := startHostWatcher(t, true, nil)
	appeared(t, newWaiting(context.Background()))
	first := recv(t, w.reg)
	w.bus.Close()
	_, reg := startWatcher(t)
	if again := recv(t, reg); again != first {
		t.Errorf("registered %q then %q", first, again)
	}
}
