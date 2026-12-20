package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// recorder is a backend that records the calls it gets.
type recorder struct {
	mu    sync.Mutex
	calls []string
}

func (r *recorder) add(s string) error {
	r.mu.Lock()
	r.calls = append(r.calls, s)
	r.mu.Unlock()
	return nil
}
func (r *recorder) ready() error                        { return r.add("ready") }
func (r *recorder) status(text string) error            { return r.add("status " + text) }
func (r *recorder) watchdog() error                     { return r.add("watchdog") }
func (r *recorder) extendTimeout(d time.Duration) error { return r.add("extend " + d.String()) }
func (r *recorder) reloading() error                    { return r.add("reloading") }
func (r *recorder) stopping() error                     { return r.add("stopping") }

func (r *recorder) list() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.calls, ",")
}

func TestRunReadyAndReturn(t *testing.T) {
	r := &recorder{}
	n := &Notifier{b: r, managed: true}
	want := errors.New("boom")
	err := runSignals(func(ctx context.Context, got *Notifier) error {
		if got != n || !got.Managed() {
			t.Error("main got another Notifier")
		}
		got.Status("syncing\nREADY=1")
		return want
	}, &RunOptions{StopTimeout: time.Second}, n, nil, nil)
	if err != want {
		t.Fatalf("Run = %v, want main's error", err)
	}
	if got := r.list(); got != "ready,status syncing READY=1,stopping,extend 1s" {
		t.Fatalf("calls = %s", got)
	}
}

func TestRunManualReady(t *testing.T) {
	r := &recorder{}
	n := &Notifier{b: r}
	runSignals(func(ctx context.Context, n *Notifier) error {
		n.ExtendTimeout(0)
		n.ExtendTimeout(time.Minute)
		n.Ready()
		n.Watchdog()
		return nil
	}, &RunOptions{ManualReady: true, StopTimeout: time.Second}, n, nil, nil)
	if got := r.list(); got != "extend 1m0s,ready,watchdog,stopping,extend 1s" {
		t.Fatalf("calls = %s", got)
	}
}

func TestNilNotifier(t *testing.T) {
	var n *Notifier
	if n.Managed() || n.Ready() != nil || n.Status("x") != nil || n.Watchdog() != nil ||
		n.WatchdogInterval() != 0 || n.ExtendTimeout(time.Second) != nil {
		t.Fatal("nil Notifier is not a no-op")
	}
	n = &Notifier{}
	if n.Managed() || n.Ready() != nil {
		t.Fatal("zero Notifier is not a no-op")
	}
}

func TestRunByHand(t *testing.T) {
	// Run itself, as a program started by hand: not managed, main runs.
	for _, k := range []string{"NOTIFY_SOCKET", "INVOCATION_ID", "WATCHDOG_USEC"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	ran := false
	err := Run(func(ctx context.Context, n *Notifier) error {
		ran = true
		if ctx.Err() != nil {
			t.Error("ctx cancelled at start")
		}
		return nil
	}, nil)
	if err != nil || !ran {
		t.Fatalf("Run = %v, ran %v", err, ran)
	}
}

func TestCleanLine(t *testing.T) {
	if got := cleanLine("a\nb\x7fc", 100); got != "a b c" {
		t.Errorf("cleanLine = %q", got)
	}
	if got := cutUTF8("aé", 2); got != "a" {
		t.Errorf("cutUTF8 = %q", got)
	}
	if got := cutUTF8("abc", 0); got != "" {
		t.Errorf("cutUTF8 = %q", got)
	}
}

func TestReloadBeforeReadyAndAfterStop(t *testing.T) {
	r := &recorder{}
	n := &Notifier{b: r}
	calls := 0
	n.reload(func() { calls++ }) // not ready yet: nothing reported
	n.Ready()
	n.reload(func() { calls++ })
	n.beginStop(time.Second)
	n.reload(func() { calls++ }) // stopping: no READY
	n.Ready()
	n.beginStop(time.Second)
	if calls != 3 {
		t.Errorf("OnReload ran %d times, want 3", calls)
	}
	if got := r.list(); got != "ready,reloading,ready,stopping,extend 1s" {
		t.Fatalf("calls = %s", got)
	}
}

func TestStopResult(t *testing.T) {
	live := context.Background()
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	other := errors.New("other")
	wrapped := fmt.Errorf("serve: %w", context.Canceled)
	for _, c := range []struct {
		ctx  context.Context
		err  error
		want error
	}{
		{live, nil, nil},
		{live, context.Canceled, context.Canceled},
		{stopped, context.Canceled, nil},
		{stopped, wrapped, nil},
		{stopped, other, other},
	} {
		if got := stopResult(c.ctx, c.err); got != c.want {
			t.Errorf("stopResult(%v, %v) = %v, want %v", c.ctx.Err(), c.err, got, c.want)
		}
	}
}
