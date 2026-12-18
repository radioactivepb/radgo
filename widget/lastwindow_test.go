package widget

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/app/instance"
	"git.radon.win/radon/radui-go/v2/window"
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

// A QuitEvent ends the loop at the end of its turn only when every
// window has closed by then; a window still open (its OnClose refused)
// keeps the app running.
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
		case 2, 3:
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
	inst, err := instance.Lock(id, o)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	app := newFakeApp()
	a := lastWindowApp(t, app)
	build := func(*Root) Widget { return nil }
	a.reopenWindow = func() (*Root, error) { return a.OpenWindow(window.Options{}, build) }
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
