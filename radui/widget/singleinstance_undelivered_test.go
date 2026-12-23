package widget

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/app/instance"
	"git.radon.win/radon/radgo/radui/window"
)

// When the running copy quits without taking the message, the later launch
// runs in its place.
func TestAppInstanceTakesOverFromEndingCopy(t *testing.T) {
	o := appInstanceDir(t)
	const id = "win.radon.radui.TestAppInstanceEnding"
	first, err := instanceLock(t, id, o)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, func() { first.Close() })
	second, err := startInstance(context.Background(), id, []string{"report.txt"})
	if err != nil {
		t.Fatalf("nobody has report.txt, and no copy runs: %v", err)
	}
	second.Close()
}

// shortInstanceTimeout makes startInstance give up after d.
func shortInstanceTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := instanceTimeout
	instanceTimeout = d
	t.Cleanup(func() { instanceTimeout = old })
}

// A launch while the running copy saves, after its loop has ended, waits
// and runs in its place.
func TestAppInstanceStartDuringSlowSave(t *testing.T) {
	o := appInstanceDir(t)
	const id = "win.radon.radui.TestAppInstanceSlowSave"
	first, err := instanceLock(t, id, o)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	first.StopListening()
	time.AfterFunc(1500*time.Millisecond, func() { first.Close() })
	second, err := startInstance(context.Background(), id, []string{"report.txt"})
	if err != nil {
		t.Fatalf("nobody has report.txt: %v", err)
	}
	second.Close()
}

// A save longer than startInstance waits, and a ctx that ends the wait,
// are errors other than instance.ErrRunning.
func TestAppInstanceStartGivesUp(t *testing.T) {
	o := appInstanceDir(t)
	const id = "win.radon.radui.TestAppInstanceGivesUp"
	first, err := instanceLock(t, id, o)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	first.StopListening()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	if _, err := startInstance(ctx, id, nil); !errors.Is(err, context.Canceled) || errors.Is(err, instance.ErrRunning) {
		t.Errorf("cancelled: %v", err)
	}
	shortInstanceTimeout(t, time.Second)
	if _, err := startInstance(context.Background(), id, nil); err == nil || errors.Is(err, instance.ErrRunning) {
		t.Errorf("too long: %v", err)
	}
}

// A message that reaches RunApp's loop too late for OnOpen gets no answer,
// so its sender takes over: the loop ended before running it, or ran it
// in its last turn.
func TestRunAppMessageAtQuit(t *testing.T) {
	for _, lastTurn := range []bool{false, true} {
		o := appInstanceDir(t)
		const id = "win.radon.radui.TestRunAppMessageAtQuit"
		inst, err := instanceLock(t, id, o)
		if err != nil {
			t.Fatal(err)
		}
		app := newFakeApp()
		a := lastWindowApp(t, app)
		root, err := a.OpenWindow(window.Options{}, func(*Root) Widget { return nil })
		if err != nil {
			t.Fatal(err)
		}
		go serveInstance(inst, root, func(*Root, *instance.Message) bool {
			t.Errorf("last turn %v: OnOpen called", lastTurn)
			return false
		})
		res := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			res <- instance.Send(ctx, id, o, instance.NewMessage([]string{"report.txt"}))
		}()
		posted := func() int {
			root.postMu.Lock()
			defer root.postMu.Unlock()
			return len(root.posted)
		}
		for end := time.Now().Add(10 * time.Second); posted() == 0; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("no message")
			}
		}
		opt := &RunOptions{NoAccess: true}
		if lastTurn {
			opt.OnTick = a.Quit
			app.Post(stepEvent{})
		} else {
			app.stop()
		}
		if err := a.run(context.Background(), app, opt, inst); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-res:
			if !errors.Is(err, instance.ErrNotRunning) {
				t.Errorf("last turn %v: Send: %v, want instance.ErrNotRunning", lastTurn, err)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("last turn %v: the sender still waits", lastTurn)
		}
		inst.Close()
	}
}

// openWindowsApp runs while one of its windows is open, as window.App.
type openWindowsApp struct {
	*fakeApp
	hosts []*closableHost
}

func (o *openWindowsApp) Running() bool {
	return slices.ContainsFunc(o.hosts, func(h *closableHost) bool { return !h.closed.Load() })
}

// A message that runs while no window is open is not lost when a function
// posted after it opens one, so that the loop goes on.
func TestRunAppMessageBetweenWindows(t *testing.T) {
	o := appInstanceDir(t)
	const id = "win.radon.radui.TestRunAppMessageBetweenWindows"
	inst, err := instanceLock(t, id, o)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	app := &openWindowsApp{fakeApp: newFakeApp()}
	a := lastWindowApp(t, app.fakeApp)
	a.newHost = func(window.Options) (Host, error) {
		h := &closableHost{testHost: newTestHost(10, 10), app: app.fakeApp}
		app.hosts = append(app.hosts, h)
		return h, nil
	}
	build := func(*Root) Widget { return nil }
	root, err := a.OpenWindow(window.Options{}, build)
	if err != nil {
		t.Fatal(err)
	}
	root.Post(func() { app.hosts[0].closed.Store(true) })
	opened := 0
	go serveInstance(inst, root, func(*Root, *instance.Message) bool {
		opened++
		a.Quit()
		return false
	})
	res := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res <- instance.Send(ctx, id, o, instance.NewMessage([]string{"report.txt"}))
	}()
	posted := func() int {
		root.postMu.Lock()
		defer root.postMu.Unlock()
		return len(root.posted)
	}
	for end := time.Now().Add(10 * time.Second); posted() < 2; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no message")
		}
	}
	root.Post(func() {
		if _, err := a.OpenWindow(window.Options{}, build); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.run(ctx, app, &RunOptions{NoAccess: true}, inst); err != nil {
		t.Errorf("run: %v", err)
	}
	if err := <-res; err != nil || opened != 1 {
		t.Errorf("Send: %v, OnOpen called %d times", err, opened)
	}
}
