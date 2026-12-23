package widget

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radui/window"
)

// appWinTestApp is an App whose windows are offscreen test hosts, one
// per OpenWindow, recorded in hosts.
func appWinTestApp(t testing.TB, th *Theme, noFollow bool) *App {
	t.Helper()
	a := &App{set: newRootSet(nil), theme: th, noFollow: noFollow}
	a.set.shed = true
	a.newHost = func(o window.Options) (Host, error) {
		return newTestHost(max(o.Width, 1), max(o.Height, 1)), nil
	}
	return a
}

// OpenWindow gives each window the App's theme and locale and the Root
// its App, refuses a nil build, and returns the window system's error
// without calling build; SetTheme and SetLocale reach every window and
// the windows opened later; Active is the newest window.
func TestAppWindowsOpen(t *testing.T) {
	light, dark := testTheme(t, Light), testTheme(t, Dark)
	a := appWinTestApp(t, light, false)
	if _, err := a.OpenWindow(window.Options{}, nil); !errors.Is(err, errNilOpenBuild) {
		t.Errorf("nil build: %v", err)
	}
	boom := errors.New("no window")
	open := a.newHost
	a.newHost = func(window.Options) (Host, error) { return nil, boom }
	if _, err := a.OpenWindow(window.Options{}, func(*Root) Widget { t.Error("build called"); return nil }); err != boom {
		t.Errorf("failed window: %v", err)
	}
	a.newHost = open
	if len(a.Roots()) != 0 || a.Active() != nil {
		t.Fatalf("after failures: %d roots, active %p", len(a.Roots()), a.Active())
	}

	lbl := NewLabel("one")
	one, err := a.OpenWindow(window.Options{Width: 200, Height: 100}, func(r *Root) Widget {
		if r.App() != a || r.Theme() != light {
			t.Errorf("in build: app %p theme %p", r.App(), r.Theme())
		}
		return lbl
	})
	if err != nil {
		t.Fatal(err)
	}
	if one.Content() != lbl || !one.FollowSystem || a.Active() != one {
		t.Errorf("first window: content %v follow %v active %p", one.Content(), one.FollowSystem, a.Active())
	}
	de, err := locale.Parse("de-DE")
	if err != nil {
		t.Fatal(err)
	}
	a.SetLocale(de)
	a.SetTheme(dark)
	a.SetTheme(nil)
	var inBuild locale.Tag
	two, err := a.OpenWindow(window.Options{}, func(r *Root) Widget { inBuild = r.Locale(); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if inBuild.String() != de.String() {
		t.Errorf("locale in build %v, want %v", inBuild, de)
	}
	for i, r := range []*Root{one, two} {
		if r.Theme() != dark || r.Locale().String() != de.String() {
			t.Errorf("window %d: theme %p (dark %p) locale %v", i, r.Theme(), dark, r.Locale())
		}
	}
	a.SetFollowSystem(false)
	three, err := a.OpenWindow(window.Options{}, func(*Root) Widget { return nil })
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range []*Root{one, two, three} {
		if r.FollowSystem {
			t.Errorf("window %d follows the desktop after SetFollowSystem(false)", i)
		}
	}
	a.SetFollowSystem(true)
	if !one.FollowSystem || !three.FollowSystem {
		t.Error("SetFollowSystem(true) did not reach the windows")
	}
	if a.Theme() != dark {
		t.Error("App.Theme is not the last SetTheme's")
	}
	if got := a.Roots(); len(got) != 3 || got[0] != one || got[1] != two || got[2] != three || a.Active() != three {
		t.Errorf("roots %v, active %p", got, a.Active())
	}
	if NewRoot(newTestHost(10, 10), light).App() != nil {
		t.Error("NewRoot's root has an App")
	}
}

// A window opened while the loop runs, from a function posted to
// another window's Root, gets frames from then on and joins the loop's
// Access; Quit ends the loop with a nil error at the end of the turn.
func TestAppWindowsLoop(t *testing.T) {
	a := appWinTestApp(t, testTheme(t, Light), false)
	one, err := a.OpenWindow(window.Options{}, func(*Root) Widget { return NewLabel("one") })
	if err != nil {
		t.Fatal(err)
	}
	app := newFakeApp()
	ad := &fakeAdapter{active: true}
	fixedAdapter(t, ad)
	var two *Root
	joined := false
	turns := 0
	opt := &RunOptions{OnTick: func() {
		turns++
		switch {
		case turns == 1:
			one.Post(func() {
				two, err = a.OpenWindow(window.Options{}, func(*Root) Widget { return NewLabel("two") })
			})
			app.Post(stepEvent{})
		case two != nil && two.host.(*testHost).presents > 0:
			joined = two.acc != nil
			a.Quit()
		default:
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
		t.Fatal("the loop did not end after Quit")
	}
	if two == nil || !joined {
		t.Fatalf("second window %p not in the Access", two)
	}
}

// closableHost is a test host that a loop serves (loopHost): Post wakes
// app, and closing it is a flag.
type closableHost struct {
	*testHost
	app    *fakeApp
	closed atomic.Bool
}

func (h *closableHost) hostClosed() bool        { return h.closed.Load() }
func (h *closableHost) postLoop(e window.Event) { h.app.Post(e) }

// A function posted to a Root after its window closed and the loop let
// go of it still runs, from the loop, while another window keeps the
// loop going (the retired-root path of Post).
func TestAppWindowsPostAfterClose(t *testing.T) {
	app := newFakeApp()
	a := appWinTestApp(t, testTheme(t, Light), false)
	a.newHost = func(o window.Options) (Host, error) {
		return &closableHost{testHost: newTestHost(max(o.Width, 1), max(o.Height, 1)), app: app}, nil
	}
	build := func(*Root) Widget { return NewLabel("x") }
	one, err := a.OpenWindow(window.Options{}, build)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.OpenWindow(window.Options{}, build); err != nil {
		t.Fatal(err)
	}
	ran := make(chan struct{})
	turns := 0
	opt := &RunOptions{NoAccess: true, OnTick: func() {
		turns++
		switch turns {
		case 1:
			one.host.(*closableHost).closed.Store(true)
			app.Post(stepEvent{})
		case 2:
			if len(a.Roots()) != 1 {
				t.Errorf("closed window not shed: %d roots", len(a.Roots()))
			}
			// From another goroutine, as a worker would. Nothing else
			// wakes the loop: only the retiredWake that Post sends.
			go one.Post(func() { close(ran) })
		default:
			select {
			case <-ran:
				a.Quit()
			default:
			}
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
		t.Fatal("the closed window's posted function did not run")
	}
}
