//go:build linux

package widget

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11/x11test"
	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/window"
)

// dialogRootApp opens an App on a fake X server that keeps running with
// no window, as a tray program's does.
func dialogRootApp(t *testing.T) (*window.App, *x11test.Server) {
	s := x11test.New(t, x11test.Options{})
	t.Setenv("DISPLAY", s.Display)
	t.Setenv("XAUTHORITY", filepath.Join(t.TempDir(), "none"))
	t.Setenv("RADUI_BACKEND", "x11")
	t.Setenv("RADUI_X11_NOSHM", "")
	app := window.NewApp()
	if app.Err() != nil {
		t.Fatal(app.Err())
	}
	t.Cleanup(app.Close)
	app.SetKeepRunning(true)
	return app, s
}

// scriptedApp is a window.App whose loop runs the test's steps, one
// between two turns, on the loop's goroutine. A step runs again in the
// next turn until it returns true. After the last one done is called.
type scriptedApp struct {
	*window.App
	t       *testing.T
	steps   []func() bool
	done    func()
	timeout time.Duration // the loop's last wait: what Deadline asked for
	until   time.Time
}

func (s *scriptedApp) PollTimeout(d time.Duration) iter.Seq[window.Event] {
	s.timeout = d
	if time.Now().After(s.until) {
		s.t.Fatalf("stuck with %d steps left (the loop asked to wait %v)", len(s.steps), d)
	}
	if len(s.steps) == 0 {
		s.done()
	} else if s.steps[0]() {
		s.steps = s.steps[1:]
	}
	return s.App.PollTimeout(time.Millisecond)
}

// runScript runs s with the steps until they are done, and fails the
// test unless the loop then ends because they ended it.
func runScript(t *testing.T, app *window.App, s *rootSet, steps []func() bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sa := &scriptedApp{App: app, t: t, steps: steps, done: cancel, until: time.Now().Add(20 * time.Second)}
	if err := runSet(ctx, sa, &RunOptions{NoAccess: true}, s); !errors.Is(err, context.Canceled) {
		t.Fatalf("the loop ended early: %v, %d steps left", err, len(sa.steps))
	}
}

// once is a step that runs f once.
func once(f func()) func() bool { return func() bool { f(); return true } }

// clickAt posts a click in the middle of w, a widget of a dialog showing
// in a window, as the window system would report it.
func clickAt(app *window.App, win *window.Window, w Widget) {
	b := w.WidgetBase().WindowRect()
	x, y := b.X+b.W/2, b.Y+b.H/2
	app.Post(window.ButtonEvent{Window: win, Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	app.Post(window.ButtonEvent{Window: win, Button: window.ButtonLeft, X: x, Y: y})
}

func pressKey(app *window.App, win *window.Window, k window.Key) {
	app.Post(window.KeyEvent{Window: win, Key: k, Pressed: true})
	app.Post(window.KeyEvent{Window: win, Key: k})
}

// activations counts the requests to the window manager to bring a
// window to the front.
func activations(s *x11test.Server) int {
	atom := s.Atom("_NET_ACTIVE_WINDOW")
	n := 0
	for _, r := range s.Requests() {
		const sendEvent, clientMessage = 25, 33
		if d := r.Data; r.Major == sendEvent && len(d) >= 44 && d[12]&0x7f == clientMessage &&
			uint32(d[20])|uint32(d[21])<<8|uint32(d[22])<<16|uint32(d[23])<<24 == atom {
			n++
		}
	}
	return n
}

// Alert, Confirm and Prompt from a Root without a window each open an
// ordinary window titled with the title, bring it to the front, and give
// the right result for a button, Enter, Escape and the close button,
// with Run's loop serving only that Root.
func TestDialogRootAnswers(t *testing.T) {
	app, s := dialogRootApp(t)
	root := NewDialogRoot(app, testTheme(t, Light))
	if root.Window() != nil {
		t.Error("a Root without a window has one")
	}
	var got []string
	alert := func() *Dialog {
		return root.Alert("Account removed", "It is gone.", func() { got = append(got, "ok") })
	}
	confirm := func() *Dialog {
		return root.Confirm("Remove this account?", "", "Remove", "", func(ok bool) { got = append(got, fmt.Sprint(ok)) })
	}
	prompt := func() *Dialog {
		return root.Prompt("New account name", "A name:", "home", "", func(s string, ok bool) { got = append(got, fmt.Sprint(s, " ", ok)) })
	}
	def := func(d *Dialog) Widget { return d.Default }
	cancel := func(d *Dialog) Widget {
		for _, w := range d.row.Children() {
			if b, ok := w.(*Button); ok {
				return b
			}
		}
		return nil
	}
	button := func(pick func(*Dialog) Widget) func(*Dialog, *window.Window) {
		return func(d *Dialog, w *window.Window) { clickAt(app, w, pick(d)) }
	}
	key := func(k window.Key) func(*Dialog, *window.Window) {
		return func(_ *Dialog, w *window.Window) { pressKey(app, w, k) }
	}
	closeButton := func(_ *Dialog, w *window.Window) { app.Post(window.CloseEvent{Window: w}) }
	typed := func(d *Dialog, w *window.Window) {
		app.Post(window.TextEvent{Window: w, Text: "work"})
		pressKey(app, w, window.KeyEnter)
	}
	cases := []struct {
		name string
		show func() *Dialog
		in   func(*Dialog, *window.Window)
		want string
	}{
		{"alert button", alert, button(def), "ok"},
		{"alert Enter", alert, key(window.KeyEnter), "ok"},
		{"alert Escape", alert, key(window.KeyEscape), "ok"},
		{"alert close", alert, closeButton, "ok"},
		{"confirm button", confirm, button(def), "true"},
		{"confirm cancel", confirm, button(cancel), "false"},
		// As in a window: the focus starts on Cancel, which Enter clicks.
		{"confirm Enter", confirm, key(window.KeyEnter), "false"},
		{"confirm Escape", confirm, key(window.KeyEscape), "false"},
		{"confirm close", confirm, closeButton, "false"},
		{"prompt button", prompt, button(def), "home true"},
		{"prompt cancel", prompt, button(cancel), "home false"},
		{"prompt Enter", prompt, key(window.KeyEnter), "home true"},
		// The initial text is selected: typing replaces it.
		{"prompt typed", prompt, typed, "work true"},
		{"prompt Escape", prompt, key(window.KeyEscape), "home false"},
		{"prompt close", prompt, closeButton, "home false"},
	}
	var steps []func() bool
	for _, c := range cases {
		var d *Dialog
		var w *window.Window
		steps = append(steps,
			once(func() {
				got = nil
				d = c.show()
				w = d.Window()
				if w == nil {
					t.Fatalf("%s: no window", c.name)
				}
				if w.Owner() != nil || w.Modal() || w.Title() != d.title {
					t.Errorf("%s: owner %v, modal %v, title %q", c.name, w.Owner(), w.Modal(), w.Title())
				}
			}),
			once(func() { c.in(d, w) }),
			func() bool { return w.Closed() },
			once(func() {
				if !slices.Equal(got, []string{c.want}) || d.Window() != nil {
					t.Errorf("%s: got %q, want %q", c.name, got, c.want)
				}
			}))
	}
	// The requests are on their way to the server.
	steps = append(steps, func() bool { return activations(s) >= len(cases) })
	runScript(t, app, newRootSet([]*Root{root}), steps)
	if n := activations(s); n != len(cases) {
		t.Errorf("%d activations for %d dialogs", n, len(cases))
	}
}

// recordingApp is a window.App that records how long the loop asked to
// wait, and really waits that long.
type recordingApp struct {
	*window.App
	waits chan time.Duration
}

func (a *recordingApp) PollTimeout(d time.Duration) iter.Seq[window.Event] {
	select {
	case a.waits <- d:
	default:
	}
	return a.App.PollTimeout(d)
}

// With only a Root without a window, the loop sleeps until something is
// posted, shows the dialog, sleeps while it waits for the user, and goes
// on after it closed.
func TestDialogRootLoopSleeps(t *testing.T) {
	app, _ := dialogRootApp(t)
	root := NewDialogRoot(app, testTheme(t, Light))
	a := &recordingApp{App: app, waits: make(chan time.Duration, 1000)}
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan error, 1)
	deadline := time.After(20 * time.Second)
	// sleeps waits until the loop goes to sleep for good.
	sleeps := func(when string) {
		last := time.Duration(0)
		for {
			select {
			case last = <-a.waits:
			case <-time.After(200 * time.Millisecond):
				if last < 0 {
					return
				}
			case <-deadline:
				panic("the loop does not sleep " + when)
			}
		}
	}
	answered := make(chan struct{})
	shown := make(chan *window.Window, 1)
	go func() {
		defer cancel()
		sleeps("with no dialog")
		root.Post(func() {
			d := root.Alert("Done", "All copied.", func() { close(answered) })
			shown <- d.Window()
		})
		w := <-shown
		sleeps("with the dialog open")
		root.Post(func() { pressKey(app, w, window.KeyEnter) })
		<-answered
		sleeps("after the dialog closed")
		ran := make(chan struct{})
		root.Post(func() { close(ran) })
		<-ran
	}()
	go func() {
		select {
		case <-ran:
		case <-deadline:
			panic("the loop hangs")
		}
	}()
	err := runLoop(ctx, a, &RunOptions{NoAccess: true}, []*Root{root})
	ran <- err
	if !errors.Is(err, context.Canceled) {
		t.Errorf("loop: %v", err)
	}
}

// Two dialogs at once each have their own window and answer for
// themselves, and a dialog shown from one of them is owned by its
// window.
func TestDialogRootTwoDialogs(t *testing.T) {
	app, _ := dialogRootApp(t)
	root := NewDialogRoot(app, testTheme(t, Light))
	var got []string
	var one, two, over *Dialog
	var w1, w2, w3 *window.Window
	s := newRootSet([]*Root{root})
	runScript(t, app, s, []func() bool{
		once(func() {
			one = root.Confirm("One?", "", "", "", func(ok bool) { got = append(got, fmt.Sprint("one ", ok)) })
			two = root.Confirm("Two?", "", "", "", func(ok bool) { got = append(got, fmt.Sprint("two ", ok)) })
			w1, w2 = one.Window(), two.Window()
			if w1 == nil || w2 == nil || w1 == w2 || w2.Owner() != nil {
				t.Fatalf("windows %p %p", w1, w2)
			}
		}),
		once(func() {
			over = one.Root().Alert("Over one", "", func() { got = append(got, "over") })
			w3 = over.Window()
			if w3 == nil || w3.Owner() != w1 || !w3.Modal() {
				t.Fatal("a dialog shown from a dialog is not owned by it")
			}
			if s.rootOf(w3) != root || s.rootOf(w2) != root {
				t.Error("the loop does not find the Root of a dialog window")
			}
			pressKey(app, w3, window.KeyEnter)
		}),
		func() bool { return w3.Closed() },
		once(func() {
			// The two are not modal to each other, so a tool window of
			// the older one takes input.
			tool, err := one.Root().OpenToolWindow(NewLabel("tool"), nil)
			if err != nil {
				t.Fatal(err)
			}
			if tool.toolBlocked() {
				t.Error("the other dialog holds back a tool window")
			}
			tool.Window().Close()
		}),
		once(func() { pressKey(app, w1, window.KeyEscape) }),
		func() bool { return w1.Closed() },
		once(func() {
			if w2.Closed() || two.Window() != w2 {
				t.Error("answering one dialog closed the other")
			}
			app.Post(window.CloseEvent{Window: w2})
		}),
		func() bool { return w2.Closed() },
	})
	if want := []string{"over", "one false", "two false"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A Root without a window takes the events of its dialog windows only:
// an own loop can hand every event to every Root.
func TestDialogRootStepIgnoresOtherWindows(t *testing.T) {
	app, _ := dialogRootApp(t)
	other, err := app.NewWindow(window.Options{Title: "other", Width: 200, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	root := NewDialogRoot(app, testTheme(t, Light))
	keys, events := 0, 0
	root.OnKey = func(*KeyEvent) bool { keys++; return true }
	root.OnEvent = func(window.Event) { events++ }
	ev := window.KeyEvent{Window: other, Key: window.KeyA, Pressed: true}
	root.Step(ev)
	root.Handle(ev)
	root.Step(window.StateEvent{Window: other})
	root.Step(window.CloseEvent{Window: other})
	if keys != 0 || events != 0 || other.Closed() {
		t.Errorf("another window's events: %d keys, %d events, closed %v", keys, events, other.Closed())
	}
	// Its own dialog's events still reach the dialog, through Step.
	answered := false
	d := root.Alert("Done", "", func() { answered = true })
	w := d.Window()
	root.Step(window.KeyEvent{Window: w, Key: window.KeyEnter, Pressed: true})
	root.Step(window.KeyEvent{Window: w, Key: window.KeyEnter})
	if !answered || d.Window() != nil {
		t.Error("Step did not hand the dialog window's event to the dialog")
	}
	if err := root.Step(nil); err != nil {
		t.Fatal(err)
	}
	if x := root.Deadline(); x >= 0 {
		t.Errorf("Deadline %v with nothing to do", x)
	}
	// What needs a window does nothing, and does not panic.
	root.SetContent(NewLabel("unseen"))
	root.ShowToast(Toast{Text: "unseen"})
	root.PopupMenu([]*MenuItem{{Label: "unseen"}}, root.Pointer(), nil)
	if _, err := root.OpenToolWindow(NewLabel("x"), nil); !errors.Is(err, ErrNoToolWindow) {
		t.Errorf("OpenToolWindow: %v", err)
	}
	if err := root.Step(nil); err != nil {
		t.Fatal(err)
	}
}

// With no display a dialog's window cannot open: the answer comes later,
// as a cancel, and ShowDialogWindow only returns the error.
func TestDialogRootNoWindow(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	app := window.NewApp()
	defer app.Close()
	if app.Err() == nil {
		t.Skip("an App without a display")
	}
	root := NewDialogRoot(app, testTheme(t, Light))
	var got []string
	root.Alert("Done", "", func() { got = append(got, "alert") })
	root.Confirm("Sure?", "", "", "", func(ok bool) { got = append(got, fmt.Sprint("confirm ", ok)) })
	p := root.Prompt("Name", "", "home", "", func(s string, ok bool) { got = append(got, fmt.Sprint("prompt ", s, " ", ok)) })
	if len(got) != 0 {
		t.Fatalf("answered inside the call: %q", got)
	}
	if p.Window() != nil || p.Root() != nil {
		t.Error("the dialog shows somewhere")
	}
	d := NewDialog("Own", NewLabel("x"))
	d.OnCancel = func() { got = append(got, "own") }
	if err := root.ShowDialogWindow(d); err == nil {
		t.Error("ShowDialogWindow without a display: no error")
	}
	for range 2 {
		if err := root.Step(nil); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"alert", "confirm false", "prompt home false"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// App.DialogRoot is served by the App's loop without being one of its
// windows: the App's settings reach its open dialogs, and it holds up no
// quit.
func TestAppDialogRoot(t *testing.T) {
	app, _ := dialogRootApp(t)
	app.SetKeepRunning(false)
	light, dark := testTheme(t, Light), testTheme(t, Dark)
	de, err := locale.Parse("de-DE")
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(app, light, false)
	main, err := a.OpenWindow(window.Options{Title: "main", Width: 200, Height: 120}, func(*Root) Widget { return nil })
	if err != nil {
		t.Fatal(err)
	}
	var root *Root
	var d *Dialog
	var cancelled []bool
	sa := &scriptedApp{App: app, t: t, until: time.Now().Add(20 * time.Second)}
	sa.done = func() { t.Fatal("the QuitEvent did not end the app") }
	sa.steps = []func() bool{
		once(func() {
			// Made while the loop runs, as from a tray menu.
			root = a.DialogRoot()
			if a.DialogRoot() != root || root.App() != a || root.Theme() != light || !root.FollowSystem {
				t.Error("DialogRoot is not the App's, or not the same each time")
			}
			d = root.Confirm("Sure?", "", "", "", func(ok bool) { cancelled = append(cancelled, ok) })
		}),
		once(func() {
			if !slices.Equal(a.Roots(), []*Root{main}) || a.Active() != main {
				t.Errorf("Roots %v, Active %p: DialogRoot shows", a.Roots(), a.Active())
			}
			app.Post(window.FocusEvent{Window: d.Window(), Focused: true})
		}),
		once(func() {
			if a.Active() != main {
				t.Error("a focused dialog made DialogRoot active")
			}
			a.SetTheme(dark)
			a.SetLocale(de)
		}),
		once(func() {
			c := d.Root()
			if c.Theme() != dark || c.Locale().String() != "de-DE" {
				t.Errorf("the open dialog: theme %p (dark %p), locale %v", c.Theme(), dark, c.Locale())
			}
			if b := d.row.Children()[1].(*Button); b.Text() != "Abbrechen" {
				t.Errorf("cancel button %q", b.Text())
			}
			a.SetFollowSystem(false)
			if root.FollowSystem {
				t.Error("SetFollowSystem did not reach DialogRoot")
			}
		}),
		once(func() {
			if !slices.Contains(a.set.roots, root) {
				t.Error("DialogRoot was shed")
			}
			// As the macOS app menu's Quit: the ask, then a close of
			// every window.
			app.Post(window.QuitEvent{})
			app.Post(window.CloseEvent{Window: main.Window()})
			app.Post(window.CloseEvent{Window: d.Window()})
		}),
		func() bool { return false },
	}
	if err := a.run(context.Background(), sa, &RunOptions{NoAccess: true}, nil); err != nil {
		t.Fatal(err)
	}
	if len(sa.steps) != 1 || !a.set.quit || !slices.Equal(cancelled, []bool{false}) {
		t.Errorf("quit %v, %d steps left, callbacks %v", a.set.quit, len(sa.steps), cancelled)
	}
}

// A QuitEvent ends an App that keeps running with no window, although
// DialogRoot is there.
func TestAppDialogRootQuitAlone(t *testing.T) {
	app, _ := dialogRootApp(t)
	a := newApp(app, testTheme(t, Light), false)
	a.DialogRoot()
	sa := &scriptedApp{App: app, t: t, until: time.Now().Add(10 * time.Second)}
	sa.done = func() { t.Fatal("the QuitEvent did not end the app") }
	sa.steps = []func() bool{
		once(func() { app.Post(window.QuitEvent{}) }),
		func() bool { return false },
	}
	if err := a.run(context.Background(), sa, &RunOptions{NoAccess: true}, nil); err != nil {
		t.Fatal(err)
	}
}

// Screen readers hear of a dialog's window, and of no window for the
// Root that has none.
func TestDialogRootAccess(t *testing.T) {
	app, _ := dialogRootApp(t)
	ad := &fakeAdapter{active: true}
	fixedAdapter(t, ad)
	acc := startAccess(context.Background(), app.Post, nil)
	defer acc.Close()
	<-acc.done
	root := NewDialogRoot(app, testTheme(t, Light))
	acc.Add(root)
	step := func() {
		t.Helper()
		if err := root.Step(nil); err != nil {
			t.Fatal(err)
		}
	}
	step()
	ad.mu.Lock()
	n := len(ad.updates)
	ad.mu.Unlock()
	if n != 0 {
		t.Errorf("a window shown to screen readers for a Root without one: %v", ad.updates)
	}
	// Close is nothing to it: later dialogs still join.
	root.Close()
	d := root.Alert("Done", "", nil)
	step()
	c := d.Root()
	ad.mu.Lock()
	defer ad.mu.Unlock()
	if c.acc != acc || len(ad.updates) != 1 || ad.updates[c.accessWin] == 0 {
		t.Errorf("the dialog window: joined %v, updates %v", c.acc == acc, ad.updates)
	}
}

// The desktop's look is followed: what the App knew before the Root was
// made shows in the first dialog, and turning FollowSystem off at once
// keeps the theme given.
func TestDialogRootFollowsDesktop(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	bus, err := dbus.Dial()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	if _, err := bus.CallValues("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", false, "org.freedesktop.portal.Desktop", uint32(4)); err != nil {
		t.Fatal(err)
	}
	go func() { // a settings portal that prefers dark
		for {
			m, err := bus.Read()
			if err != nil {
				return
			}
			if m.Type != dbus.MethodCall {
				continue
			}
			if vs, _ := m.Values(); len(vs) == 2 && vs[1] == "color-scheme" {
				bus.ReplyValues(m, "v", dbus.Variant{Sig: "u", Value: uint32(1)})
			} else {
				bus.ReplyError(m, "org.freedesktop.portal.Error.NotFound")
			}
		}
	}()
	app, _ := dialogRootApp(t)
	for start := time.Now(); app.Appearance().Scheme != window.PreferDark; {
		if time.Since(start) > 10*time.Second {
			t.Fatal("the App never read the desktop's settings")
		}
		for range app.PollTimeout(10 * time.Millisecond) {
		}
	}
	follows := NewDialogRoot(app, testTheme(t, Light))
	if d := follows.Alert("a", "", nil); d.Root().Theme().Scheme != Dark {
		t.Error("the first dialog does not have the desktop's scheme")
	}
	keeps := NewDialogRoot(app, testTheme(t, Light))
	keeps.SetFollowSystem(false)
	if d := keeps.Alert("b", "", nil); d.Root().Theme().Scheme != Light {
		t.Error("SetFollowSystem(false) did not keep the theme given")
	}
}
