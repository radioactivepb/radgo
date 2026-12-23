package widget

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/app/instance"
	"git.radon.win/radon/radgo/radui/window"
)

func TestLastWindowPolicyKeeps(t *testing.T) {
	for _, c := range []struct {
		p    LastWindowPolicy
		goos string
		want bool
	}{
		{QuitAfterLastWindow, "darwin", false},
		{QuitAfterLastWindow, "linux", false},
		{KeepRunningOnMacOS, "darwin", true},
		{KeepRunningOnMacOS, "windows", false},
		{KeepRunning, "linux", true},
		{KeepRunning, "darwin", true},
	} {
		if got := c.p.keeps(c.goos); got != c.want {
			t.Errorf("%d on %s: %v", c.p, c.goos, got)
		}
	}
}

// lastWindowRun runs a's loop on a fake app that keeps running with no
// window (as window.App with SetKeepRunning), calling turn after each
// loop turn until it returns true, and fails the test if the loop has
// not ended 10 s later.
func lastWindowRun(t *testing.T, a *App, app *fakeApp, turn func(n int) bool) {
	t.Helper()
	n := 0
	opt := &RunOptions{NoAccess: true, OnTick: func() {
		n++
		if !turn(n) {
			app.Post(stepEvent{})
		}
	}}
	done := make(chan error, 1)
	go func() { done <- runSet(context.Background(), app, opt, a.set) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		app.stop()
		app.Post(stepEvent{})
		t.Fatal("the loop did not end")
	}
}

// lastWindowApp is an App whose windows are closableHosts of app.
func lastWindowApp(t *testing.T, app *fakeApp) *App {
	a := appWinTestApp(t, testTheme(t, Light), false)
	a.newHost = func(o window.Options) (Host, error) {
		return &closableHost{testHost: newTestHost(10, 10), app: app}, nil
	}
	return a
}

// A QuitEvent ends the loop once every window has closed; a window
// whose OnClose refused calls it off and keeps the app running.
func TestLastWindowQuitEvent(t *testing.T) {
	app := newFakeApp()
	a := lastWindowApp(t, app)
	build := func(*Root) Widget { return nil }
	one, _ := a.OpenWindow(window.Options{}, build)
	two, _ := a.OpenWindow(window.Options{}, build)
	quitTurn := 0
	lastWindowRun(t, a, app, func(n int) bool {
		switch n {
		case 1:
			one.host.(*closableHost).closed.Store(true)
			app.Post(window.QuitEvent{}) // two is still open
		case 2:
			two.OnClose = func() bool { return false }
			two.Close() // refused: the quit is off
		case 3:
		case 4:
			if len(a.Roots()) != 1 {
				t.Errorf("%d windows", len(a.Roots()))
			}
			two.host.(*closableHost).closed.Store(true)
		case 5, 6:
			// No window and no QuitEvent: the app keeps running.
		case 7:
			quitTurn = n
			app.Post(window.QuitEvent{})
			return true
		default:
			if n > 8 {
				t.Errorf("still running at turn %d", n)
				a.Quit()
			}
		}
		return false
	})
	if quitTurn != 7 {
		t.Errorf("quit at turn %d", quitTurn)
	}
}

// With no OnReopen, a ReopenEvent with no visible window opens a window
// as RunApp opened the first when none is open, and does nothing when
// macOS reports a visible window; OnReopen replaces that.
func TestLastWindowReopen(t *testing.T) {
	app := newFakeApp()
	a := lastWindowApp(t, app)
	builds := 0
	build := func(*Root) Widget { builds++; return nil }
	a.reopenWindow = func() (*Root, error) { return a.OpenWindow(window.Options{}, build) }
	a.set.onReopen = a.reopen
	one, _ := a.OpenWindow(window.Options{}, build)
	var got []bool
	lastWindowRun(t, a, app, func(n int) bool {
		switch n {
		case 1:
			one.host.(*closableHost).closed.Store(true)
		case 2:
			app.Post(window.ReopenEvent{Visible: true})
		case 3:
			if builds != 1 {
				t.Errorf("visible: %d builds", builds)
			}
			app.Post(window.ReopenEvent{})
		case 4:
			if builds != 2 || len(a.Roots()) != 1 {
				t.Errorf("reopened: %d builds, %d windows", builds, len(a.Roots()))
			}
			app.Post(window.ReopenEvent{}) // a window is open: no new one
		case 5:
			if builds != 2 {
				t.Errorf("open window: %d builds", builds)
			}
			a.onReopen = func(b *App, visible bool) { got = append(got, visible) }
			app.Post(window.ReopenEvent{Visible: true})
		case 6:
			a.Quit()
			return true
		}
		return false
	})
	if len(got) != 1 || !got[0] {
		t.Errorf("OnReopen got %v", got)
	}
}

// A later launch's message reaches an app that kept running with no
// window: a window is opened first, as for a Dock click, and OnOpen
// gets its Root.
func TestLastWindowInstanceOpens(t *testing.T) {
	o := appInstanceDir(t)
	const id = "win.radon.radui.TestLastWindowInstanceOpens"
	inst, err := instanceLock(t, id, o)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	app := newFakeApp()
	a := lastWindowApp(t, app)
	build := func(*Root) Widget { return nil }
	a.reopenWindow = func() (*Root, error) { return a.OpenWindow(window.Options{}, build) }
	a.keep = true
	first, _ := a.OpenWindow(window.Options{}, build)
	first.host.(*closableHost).closed.Store(true)
	got := make(chan *Root, 1)
	go serveInstance(inst, first, func(r *Root, m *instance.Message) bool { got <- r; return true })
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		instance.Send(ctx, id, o, instance.NewMessage([]string{"x"}))
	}()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		first.Step(nil) // runs the posted function
		select {
		case r := <-got:
			if r == first || r.hostClosed() || len(a.Roots()) != 1 {
				t.Errorf("OnOpen got %p (first %p), %d windows", r, first, len(a.Roots()))
			}
			return
		case <-time.After(5 * time.Millisecond):
		}
	}
	t.Fatal("OnOpen not called")
}

// A QuitEvent whose windows close in a later turn (no OnClose refused)
// still ends the loop once the last one has closed.
func TestLastWindowQuitLaterClose(t *testing.T) {
	app := newFakeApp()
	a := lastWindowApp(t, app)
	one, _ := a.OpenWindow(window.Options{}, func(*Root) Widget { return nil })
	closedTurn := 0
	lastWindowRun(t, a, app, func(n int) bool {
		switch n {
		case 1:
			app.Post(window.QuitEvent{}) // one is still open
		case 2, 3:
		case 4:
			closedTurn = n
			one.host.(*closableHost).closed.Store(true)
			return true
		case 5: // the turn whose end sees no window open
		default:
			t.Errorf("still running at turn %d", n)
			a.Quit()
		}
		return false
	})
	if closedTurn != 4 {
		t.Errorf("closed at turn %d", closedTurn)
	}
}

type keepRecorder struct{ on, called bool }

func (k *keepRecorder) SetKeepRunning(on bool) { k.on, k.called = on, true }

// RunApp's wiring: the policy turns window.App's SetKeepRunning on only
// where it keeps the app running, and a reopen opens a window with the
// app's options and build.
func TestLastWindowWiring(t *testing.T) {
	for _, c := range []struct {
		p    LastWindowPolicy
		goos string
		want bool
	}{
		{QuitAfterLastWindow, "darwin", false},
		{KeepRunningOnMacOS, "darwin", true},
		{KeepRunningOnMacOS, "linux", false},
		{KeepRunning, "windows", true},
	} {
		app := newFakeApp()
		a := lastWindowApp(t, app)
		var k keepRecorder
		builds := 0
		a.wireLastWindow(&k, &AppOptions{LastWindow: c.p}, c.goos, func(*Root) Widget { builds++; return nil })
		if k.on != c.want || k.called != c.want || a.keep != c.want {
			t.Errorf("%d on %s: SetKeepRunning(%v) called %v, keep %v", c.p, c.goos, k.on, k.called, a.keep)
		}
		if a.set.onReopen == nil {
			t.Fatal("no reopen handler")
		}
		a.set.onReopen(window.ReopenEvent{})
		if builds != 1 || len(a.Roots()) != 1 {
			t.Errorf("reopen: %d builds, %d windows", builds, len(a.Roots()))
		}
	}
}

// A refusing OnClose calls off a Quit whose QuitEvent comes after the
// refusal in the same turn (#313: the macOS backend queued the
// CloseEvents first; it now queues the QuitEvent first, the order
// TestLastWindowQuitEvent covers), so the app keeps running when that
// window closes later.
func TestLastWindowQuitRefusedBeforeQuitEvent(t *testing.T) {
	app := newFakeApp()
	a := lastWindowApp(t, app)
	one, _ := a.OpenWindow(window.Options{}, func(*Root) Widget { return nil })
	one.OnClose = func() bool { return false } // unsaved document, Cancel
	one.OnEvent = func(e window.Event) {
		if _, ok := e.(closeAskEvent); ok {
			one.Close()
		}
	}
	ended := 0
	lastWindowRun(t, a, app, func(n int) bool {
		switch n {
		case 1:
			app.Post(closeAskEvent{})    // in the next turn: refused
			app.Post(window.QuitEvent{}) // then, in the same turn, the QuitEvent
		case 2, 3:
		case 4:
			one.host.(*closableHost).closed.Store(true) // closed by hand much later
		case 5, 6, 7:
		case 8:
			ended = n
			a.Quit()
			return true
		}
		return false
	})
	if ended != 8 {
		t.Errorf("the app quit by itself when the window closed (turn %d reached, want 8)", ended)
	}
}

// closeAskEvent asks a Root to close from inside a turn's events, as a
// backend's CloseEvent does.
type closeAskEvent struct{}

func (closeAskEvent) Target() *window.Window { return nil }

// A refusal outside the event turn (OnTick, Step) does not call off a
// QuitEvent of the next turn (#313): the flag lasts one turn.
func TestLastWindowRefusalDoesNotSwallowNextQuit(t *testing.T) {
	app := newFakeApp()
	a := lastWindowApp(t, app)
	one, _ := a.OpenWindow(window.Options{}, func(*Root) Widget { return nil })
	one.OnClose = func() bool { return false }
	ended := 0
	lastWindowRun(t, a, app, func(n int) bool {
		switch n {
		case 1:
			one.Close() // refused, from OnTick
			one.host.(*closableHost).closed.Store(true)
			app.Post(window.QuitEvent{}) // the next turn's quit
		case 2, 3, 4, 5:
		case 6:
			ended = n
			a.Quit()
			return true
		}
		return false
	})
	if ended != 0 {
		t.Errorf("the QuitEvent after a refusal in an earlier turn was swallowed (turn %d reached)", ended)
	}
}
