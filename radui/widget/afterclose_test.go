package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

func TestAfterClose(t *testing.T) {
	// A host the Root can see close: run by the next Step(nil), once.
	h := &closableHost{testHost: newTestHost(100, 100)}
	r := NewRoot(h, testTheme(t, Light))
	var ran, dropped int
	r.AfterClose(func() { ran++ })
	stop := r.AfterClose(func() { dropped++ })
	stop()
	step := func() {
		if err := r.Step(nil); err != nil {
			t.Fatal(err)
		}
	}
	step()
	if ran != 0 {
		t.Fatal("ran while the window was open")
	}
	h.closed.Store(true)
	step()
	step()
	if ran != 1 || dropped != 0 {
		t.Errorf("ran %d, dropped one %d", ran, dropped)
	}

	// A root its loop lets go of without another step.
	h = &closableHost{testHost: newTestHost(100, 100)}
	r = NewRoot(h, testTheme(t, Light))
	ran = 0
	r.AfterClose(func() { ran++ })
	h.closed.Store(true)
	r.retire()
	if ran != 1 {
		t.Errorf("retired: ran %d", ran)
	}
}

// A Host that only has a Close method cannot be seen to close: the
// functions run inside Root.Close.
func TestAfterCloseHostWithClose(t *testing.T) {
	r := NewRoot(&closeOnlyHost{newTestHost(100, 100)}, testTheme(t, Light))
	ran := 0
	r.AfterClose(func() { ran++ })
	r.OnClose = func() bool { return false }
	r.Close()
	if ran != 0 {
		t.Fatal("ran though OnClose refused")
	}
	r.OnClose = nil
	r.Close()
	if ran != 1 {
		t.Errorf("ran %d times", ran)
	}
}

type closeOnlyHost struct{ *testHost }

func (*closeOnlyHost) Close() {}

// A window that closes in the turn App.Quit is called in, as when the
// main window's OnClose calls Quit, runs nothing though another window is
// still open: the app is ending.
func TestAfterCloseQuit(t *testing.T) {
	for _, quit := range []bool{false, true} {
		app := newFakeApp()
		a := appWinTestApp(t, testTheme(t, Light), false)
		a.newHost = func(o window.Options) (Host, error) {
			return &closableHost{testHost: newTestHost(max(o.Width, 1), max(o.Height, 1)), app: app}, nil
		}
		var roots [2]*Root
		for i := range roots {
			r, err := a.OpenWindow(window.Options{}, func(*Root) Widget { return NewLabel("x") })
			if err != nil {
				t.Fatal(err)
			}
			roots[i] = r
		}
		ran, turns := 0, 0
		roots[0].AfterClose(func() { ran++ })
		opt := &RunOptions{NoAccess: true, OnTick: func() {
			turns++
			switch turns {
			case 1:
				roots[0].host.(*closableHost).closed.Store(true)
				if quit {
					a.Quit()
				}
			case 3:
				a.Quit()
			}
			app.Post(stepEvent{})
		}}
		if err := runSet(t.Context(), app, opt, a.set); err != nil {
			t.Fatal(err)
		}
		if want := map[bool]int{false: 1, true: 0}[quit]; ran != want {
			t.Errorf("quit %t: ran %d times, want %d", quit, ran, want)
		}
	}
}

// A function dropped by one that runs before it does not run.
func TestAfterCloseStopWhileRunning(t *testing.T) {
	r := NewRoot(&closeOnlyHost{newTestHost(100, 100)}, testTheme(t, Light))
	var stop func()
	r.AfterClose(func() { stop() })
	stop = r.AfterClose(func() { t.Error("ran after stop") })
	r.Close()
}

// A tool window closing as the app quits runs nothing either.
func TestAfterCloseQuitToolWindow(t *testing.T) {
	app := newFakeApp()
	a := appWinTestApp(t, testTheme(t, Light), false)
	a.newHost = func(o window.Options) (Host, error) {
		return &closableHost{testHost: newTestHost(max(o.Width, 1), max(o.Height, 1)), app: app}, nil
	}
	r, err := a.OpenWindow(window.Options{}, func(*Root) Widget { return NewLabel("x") })
	if err != nil {
		t.Fatal(err)
	}
	f, _ := toolFactory(nil)
	r.newToolHost = f
	c, err := r.OpenToolWindow(NewLabel("tool"), nil)
	if err != nil {
		t.Fatal(err)
	}
	ran, turns := 0, 0
	c.AfterClose(func() { ran++ })
	opt := &RunOptions{NoAccess: true, OnTick: func() {
		if turns++; turns == 1 { // the main window's OnClose: Quit, then close
			a.Quit()
			r.closeHost()
			r.host.(*closableHost).closed.Store(true)
		}
		app.Post(stepEvent{})
	}}
	if err := runSet(t.Context(), app, opt, a.set); err != nil {
		t.Fatal(err)
	}
	if ran != 0 {
		t.Errorf("the tool window's AfterClose ran %d times after App.Quit", ran)
	}
}
