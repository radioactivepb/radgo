package tray

import (
	"context"
	"errors"
	"slices"
	"testing"

	systray "git.radon.win/radon/radgo/radlib/sys/tray"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// waitInstall makes New's backend appear only when the returned channel
// gives its answer, or New's ctx ends, as sys/tray does with
// WaitForHost.
func waitInstall(t *testing.T) (f *trayFake, appear chan error, made chan struct{}) {
	t.Helper()
	f, appear, made = &trayFake{}, make(chan error), make(chan struct{})
	old, oldOn := newBackend, trayOnThread
	trayOnThread = false
	newBackend = func(ctx context.Context, o *systray.Options) (backend, error) {
		defer close(made)
		if !o.WaitForHost {
			return nil, errors.New("WaitForHost not passed on")
		}
		f.mu.Lock()
		f.opts, f.menu = o, o.Menu
		f.mu.Unlock()
		select {
		case err := <-appear:
			if err != nil {
				return nil, err
			}
			return f, nil
		case <-ctx.Done():
			return nil, errors.Join(ErrUnavailable, ctx.Err())
		}
	}
	t.Cleanup(func() { newBackend, trayOnThread = old, oldOn })
	return f, appear, made
}

// With WaitForHost New returns before there is a tray, and what is set
// meanwhile shows with the icon (#683).
func TestTrayWaitForHost(t *testing.T) {
	f, appear, _ := waitInstall(t)
	h := widgettest.New(t, widget.NewLabel("x"), nil)
	var ready []error
	tr, err := New(context.Background(), h.Root(), &Options{
		WaitForHost: true, PollEvery: -1,
		Menu:    []*widget.MenuItem{{Label: "Old"}},
		OnReady: func(err error) { ready = append(ready, err) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	tr.SetIcon("first")
	tr.SetImage(nil, false)
	tr.SetIcon("second") // drops the image
	tr.SetTitle("one")
	tr.SetTitle("two")
	tr.SetStatus(NeedsAttention)
	tr.SetMenu([]*widget.MenuItem{{Label: "New"}})
	tr.Update()
	h.Frame()
	if len(ready) != 0 || len(f.calls) != 0 || f.menus != 0 {
		t.Fatalf("before the tray: ready %v, calls %v, %d menus", ready, f.calls, f.menus)
	}
	appear <- nil
	trayFrames(t, h, func() bool { return len(ready) == 1 })
	if ready[0] != nil {
		t.Errorf("OnReady(%v)", ready[0])
	}
	if want := []string{"title two", "icon second", "status NeedsAttention"}; !slices.Equal(f.calls, want) {
		t.Errorf("calls %q, want %q", f.calls, want)
	}
	if f.menus != 1 || len(f.menu) != 1 || f.menu[0].Label != "New" {
		t.Errorf("%d menus, menu %v", f.menus, f.menu)
	}
	tr.SetTooltip("now")
	if got := f.calls[len(f.calls)-1]; got != "tooltip now" {
		t.Errorf("after the tray: %q", got)
	}
	if err := tr.Close(); err != nil || !f.closed {
		t.Errorf("Close: %v, closed %v", err, f.closed)
	}
}

func TestTrayWaitForHostEnds(t *testing.T) {
	waitInstall(t)
	h := widgettest.New(t, widget.NewLabel("x"), nil)
	ctx, cancel := context.WithCancel(context.Background())
	var ready []error
	tr, err := New(ctx, h.Root(), &Options{WaitForHost: true, OnReady: func(err error) { ready = append(ready, err) }})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	trayFrames(t, h, func() bool { return len(ready) == 1 })
	if !errors.Is(ready[0], ErrUnavailable) || !errors.Is(ready[0], context.Canceled) {
		t.Errorf("OnReady(%v)", ready[0])
	}
	tr.SetTitle("still safe")
	if err := tr.Close(); err != nil {
		t.Error(err)
	}
}

// Close gives up the wait, and an icon that comes all the same is
// removed; OnReady is not called.
func TestTrayWaitForHostClose(t *testing.T) {
	for _, arrived := range []bool{false, true} {
		f, appear, made := waitInstall(t)
		h := widgettest.New(t, widget.NewLabel("x"), nil)
		called := false
		tr, err := New(context.Background(), h.Root(), &Options{WaitForHost: true, OnReady: func(error) { called = true }})
		if err != nil {
			t.Fatal(err)
		}
		if arrived {
			appear <- nil // made, but the UI goroutine has run no frame
			<-made
		}
		if err := tr.Close(); err != nil {
			t.Error(err)
		}
		<-made
		if arrived {
			trayFrames(t, h, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.closed })
		}
		h.Frame()
		if called {
			t.Errorf("arrived %v: OnReady ran after Close", arrived)
		}
	}
}
