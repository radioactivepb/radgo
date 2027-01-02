package widget

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"

	"git.radon.win/radon/radgo/radlib/app/instance"
	"git.radon.win/radon/radgo/radui/window"
)

// errNilBuild is RunApp's error for a nil build function. It is not
// exported: a nil build is a programmer error, not a condition callers
// branch on.
var errNilBuild = errors.New("widget: RunApp: nil build")

// errNoAppID is RunApp's error for SingleInstance without an app ID.
var errNoAppID = errors.New("widget: RunApp: SingleInstance needs Window.AppID")

// AppOptions configures RunApp. A nil *AppOptions and the zero value
// mean a 640x480 window with no title, the system UI fonts in the Light
// scheme, following the desktop's light, dark and accent settings, and
// accessibility named after the program.
type AppOptions struct {
	// Window is the window to open: title, size, app ID. Zero fields
	// mean window.Options' defaults.
	Window window.Options
	// App is window.NewAppWithOptions' settings for the app as a whole,
	// such as turning off the window tab items macOS adds to menus. The
	// zero value leaves all as window.NewApp has it.
	//
	// Experimental: new in 0.7.
	App window.AppOptions
	// Scheme is the scheme of the theme RunApp makes when Theme is nil.
	// Zero means Light. While the Root follows the desktop
	// (NoFollowSystem false), the desktop's preference replaces it once the desktop
	// states one; see Root.FollowSystem.
	Scheme Scheme
	// NoFollowSystem turns Root.FollowSystem off, so the theme keeps
	// Scheme (or Theme's scheme), its own accent and the rest whatever
	// the desktop says. False means follow the desktop. The app can
	// change this later with Root.SetFollowSystem.
	NoFollowSystem bool
	// Theme is the theme to use. Nil means NewTheme(Scheme), whose
	// error RunApp returns.
	Theme *Theme
	// AccessOptions names the app to assistive technologies. Nil means
	// the defaults (the base name of os.Args[0]).
	AccessOptions *AccessOptions
	// OnTick is RunOptions.OnTick: called on the UI goroutine once per
	// loop turn. Nil means none.
	OnTick func()
	// SingleInstance keeps the app to one running copy per user, with
	// radlib's app/instance keyed by Window.AppID, which must be set.
	// A later launch sends its arguments (os.Args[1:]), working
	// directory and activation token to the running copy and then
	// RunApp returns an error matching instance.ErrRunning in it,
	// before it connects to the window system, so main can exit:
	//
	//	err := widget.RunApp(ctx, opt, build)
	//	if errors.Is(err, instance.ErrRunning) {
	//		return // the running copy has our arguments
	//	}
	//
	// When that copy is quitting (its loop has ended), or ends before it
	// has given them to OnOpen, this one waits for it to release the
	// lock and runs in its place, or hands them to the launch that got
	// there first. This takes at most 30 seconds. When the copy still
	// holds the lock then, or sending to it fails in another way, RunApp
	// returns an error that does not match instance.ErrRunning (and
	// wraps the sending error), so main reports it rather than exiting
	// as if the running copy had the arguments. So it does for a copy
	// whose UI goroutine hangs with the arguments in hand (from 0.5;
	// before, it counted as having them after 25 seconds).
	//
	// The lock ends when RunApp returns, so save what the next copy
	// reads before that: in Root.OnClose, and before calling App.Quit,
	// which asks no OnClose (nor does the end of ctx). Or use a loop
	// of your own (app/instance, "Programs with a loop of their own").
	//
	// In the running copy each message goes to OnOpen on the UI
	// goroutine, and then, unless OnOpen returns false, the window is
	// shown and raised with the message's activation token
	// (Window.Activate). Where app/instance is not supported, the app
	// runs without it; Windows is supported from 0.4 on.
	SingleInstance bool
	// OnOpen receives what a later launch sent (SingleInstance), on the
	// UI goroutine: m.Args and m.Dir to open files, m.Data for a remote
	// command. r is the Root of the app's active window (App.Active),
	// so OnOpen can also open a window of its own with
	// r.App().OpenWindow. It returns whether to show and
	// raise r's window; a nil OnOpen raises it for every message. After
	// it returns the sender gets an empty reply, unless OnOpen answered
	// with m.Reply.
	OnOpen func(r *Root, m *instance.Message) (raise bool)

	// LastWindow says whether RunApp returns when the app's last
	// window closes (QuitAfterLastWindow, the zero value) or keeps
	// running with no window: on macOS only, as Mac apps do
	// (KeepRunningOnMacOS), or everywhere (KeepRunning), as an app
	// with a tray icon does. To end an app that keeps running, cancel
	// the ctx given to RunApp, which then returns ctx.Err(); App.Quit
	// makes it return nil instead. Quit in the
	// macOS app menu ends it too, once every window has closed, and
	// from 0.6 so do Quit in the Dock menu and a log out, and from 0.7 a
	// sign-out or shut down on Windows (see window.QuitEvent).
	LastWindow LastWindowPolicy
	// OnReopen is called on the UI goroutine when the user asks the
	// running app to come forward: on macOS, a click on its Dock icon
	// or opening it again from the Finder (window.ReopenEvent).
	// visible reports whether macOS counts any of its windows as
	// visible. Nil means the default: when no window is visible, show
	// and raise the active one (App.Active), or, when no window is
	// open, open a new one as RunApp opened the first, with Window and
	// build. Other platforms do not report reopens.
	OnReopen func(a *App, visible bool)
}

// LastWindowPolicy is what RunApp does when the last window closes; see
// AppOptions.LastWindow.
type LastWindowPolicy uint8

// LastWindowPolicy values.
const (
	// QuitAfterLastWindow ends RunApp when the last window closes.
	QuitAfterLastWindow LastWindowPolicy = iota
	// KeepRunningOnMacOS keeps the app running with no window on
	// macOS, where the app menu and the Dock icon stay to quit it or
	// bring a window back, and quits after the last window elsewhere.
	KeepRunningOnMacOS
	// KeepRunning keeps the app running with no window on every
	// platform. Outside macOS nothing on screen is left to quit it,
	// so the app needs a way of its own: a tray icon (widget/tray)
	// whose menu cancels RunApp's ctx, for instance.
	KeepRunning
)

// keeps reports whether p keeps the app running on goos.
func (p LastWindowPolicy) keeps(goos string) bool {
	return p == KeepRunning || p == KeepRunningOnMacOS && goos == "darwin"
}

// wireLastWindow sets up a, which RunApp made over app, for
// opt.LastWindow on goos and for reopening a window (window.ReopenEvent,
// a second launch's message) as RunApp opened the first, with
// opt.Window and build.
func (a *App) wireLastWindow(app interface{ SetKeepRunning(bool) }, opt *AppOptions, goos string, build func(*Root) Widget) {
	a.keep = opt.LastWindow.keeps(goos)
	if a.keep {
		app.SetKeepRunning(true)
	}
	a.reopenWindow = func() (*Root, error) { return a.OpenWindow(opt.Window, build) }
	a.onReopen = opt.OnReopen
	a.set.onReopen = a.reopen
}

// newWindowApp makes RunApp's window.App; tests look at what it is given.
var newWindowApp = window.NewAppWithOptions

// RunApp is the short path from main to a running window: it connects
// to the window system (window.NewAppWithOptions, with opt.App), loads
// the theme, opens one window, makes its Root, sets the Root's content
// to what build returns, and runs the loop (RunWith) until the last
// window is closed or ctx is done. It closes the app before it returns.
//
// build is called once, on the UI goroutine, before the first frame,
// with the new Root; it may set Root fields such as OnClose and
// OnThemeChange, keep the Root for later (Root.Close, Root.ShowDialog,
// Root.SetFollowSystem), and return the content (nil leaves the window
// empty). A nil build makes RunApp return an error before it connects
// to the window system.
//
// Root.App returns the running App, which opens more windows
// (App.OpenWindow) that share the theme, locale and accessibility
// connection and run in the same loop, lists them (App.Roots) and ends
// the app (App.Quit).
//
// RunApp returns nil once the last window has closed (unless
// opt.LastWindow keeps the app running) or App.Quit was called,
// ctx.Err() when ctx is done first, and otherwise the first error of: connecting to the window system (window.App.Err), loading
// the theme (NewTheme's error, when opt.Theme is nil), opening the
// window (window.App.NewWindow) and running (RunWith). build is not
// called when an error comes before it.
//
// With opt.SingleInstance, RunApp first takes the app's instance lock,
// or hands its arguments to the copy that holds it and returns
// instance.ErrRunning; see AppOptions.SingleInstance. An empty
// Window.AppID is an error then, and so is a lock that fails for any
// reason but the platform's lack of support.
//
// An app that opens and saves files gives build's Root to a
// [DocumentController]: it has the File commands, the window title and the
// "Save changes?" question. docs/desktop-tasks.md in radgo lists, by task,
// what else a desktop app gets ready-made.
//
// Call RunApp from main, as window.NewApp requires on macOS. Apps that
// need an Access of their own or their own loop use those steps
// directly: window.NewApp, NewTheme, App.NewWindow, NewRoot and Run or
// RunWith.
func RunApp(ctx context.Context, opt *AppOptions, build func(r *Root) Widget) error {
	if build == nil {
		return errNilBuild
	}
	if opt == nil {
		opt = &AppOptions{}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var inst *instance.Instance
	if opt.SingleInstance {
		if opt.Window.AppID == "" {
			return errNoAppID
		}
		var err error
		inst, err = startInstance(ctx, opt.Window.AppID, os.Args[1:])
		if err != nil && !errors.Is(err, errors.ErrUnsupported) {
			return err
		}
		if inst != nil {
			defer inst.Close()
		}
	}
	theme := startTheme(opt)
	app := newWindowApp(&opt.App)
	defer app.Close()
	if err := app.Err(); err != nil {
		return err
	}
	th, err := theme()
	if err != nil {
		return err
	}
	a := newApp(app, th, opt.NoFollowSystem)
	a.wireLastWindow(app, opt, runtime.GOOS, build)
	root, err := a.OpenWindow(opt.Window, build)
	if err != nil {
		return err
	}
	if inst != nil {
		go serveInstance(inst, root, opt.OnOpen)
	}
	acc := StartAccess(ctx, app, opt.AccessOptions)
	defer acc.Close()
	return a.run(ctx, app, &RunOptions{Access: acc, OnTick: opt.OnTick}, inst)
}

// startTheme starts loading the fonts of an app that has no Theme of its
// own, and returns a function that waits for the theme. That takes about as
// long as reaching the window system does, and the first picture needs both.
func startTheme(opt *AppOptions) func() (*Theme, error) {
	if opt.Theme != nil {
		return func() (*Theme, error) { return opt.Theme, nil }
	}
	var th *Theme
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		th, err = NewTheme(opt.Scheme)
	}()
	return func() (*Theme, error) {
		<-done
		return th, err
	}
}

// run is RunApp's loop. When it has ended, inst (nil without
// SingleInstance) stops listening, before anything else is closed: a
// message not given to OnOpen then gets no answer, and its sender takes
// over once inst is closed.
func (a *App) run(ctx context.Context, app loopApp, opt *RunOptions, inst *instance.Instance) error {
	a.ending = func() bool { return a.set.quit || !app.Running() }
	if inst != nil {
		defer inst.StopListening()
	}
	return runSet(ctx, app, opt, a.set)
}

// appInstanceOptions are the app/instance options RunApp uses; tests
// put the lock and socket in a directory of their own.
var appInstanceOptions *instance.Options

// instanceTimeout is how long startInstance tries to hand over the
// arguments; tests shorten it.
var instanceTimeout = 30 * time.Second

// startInstance is instance.Start with appInstanceOptions and ctx: it
// takes the lock for id or sends args to the instance that holds it and
// returns instance.ErrRunning once that one has answered. When that one
// closes without an answer (it is quitting or has ended), it tries again
// from the lock, for at most instanceTimeout. Otherwise it returns an
// error wrapping the failure, not instance.ErrRunning.
func startInstance(ctx context.Context, id string, args []string) (*instance.Instance, error) {
	tctx, cancel := context.WithTimeout(ctx, instanceTimeout)
	defer cancel()
	msg := instance.NewMessage(args)
	var sendErr error
	for {
		inst, err := instance.Lock(id, appInstanceOptions)
		if !errors.Is(err, instance.ErrRunning) {
			return inst, err
		}
		if sendErr != nil && tctx.Err() != nil {
			break
		}
		sendErr = instance.Send(tctx, id, appInstanceOptions, msg)
		if sendErr == nil {
			return nil, instance.ErrRunning
		}
		if !errors.Is(sendErr, instance.ErrNotRunning) {
			// The copy may have ended meanwhile.
			if inst, err := instance.Lock(id, appInstanceOptions); !errors.Is(err, instance.ErrRunning) {
				return inst, err
			}
			break
		}
		select {
		case <-tctx.Done():
		case <-time.After(50 * time.Millisecond):
		}
	}
	if ctx.Err() != nil {
		sendErr = ctx.Err() // the caller gave up, whatever came before
	}
	return nil, fmt.Errorf("widget: RunApp: another copy is running, but sending to it failed: %w", sendErr)
}

// serveInstance hands each message from a later launch to onOpen on
// the UI goroutine, with the App's active Root (App.Active; r, the
// first window's, when r has no App), raises that Root's window when
// onOpen asks (or is nil), and replies. It returns when inst stops
// listening or closes. A message whose function never runs, because the
// loop ended first, gets no reply: none at all after StopListening
// (App.run), so the sender tries again. In what looks like the loop's
// last turn it waits for the next, which comes only when something else
// has opened a window. A
// function posted to r still runs after r's window has closed
// (Root.Post), while the loop runs.
func serveInstance(inst *instance.Instance, r *Root, onOpen func(*Root, *instance.Message) bool) {
	// Every message opened is replied to below, so a UI goroutine that
	// hangs must not have an empty reply sent in its place.
	inst.RequireReply()
	for m := range inst.Messages() {
		var open func()
		open = func() {
			to := r
			a := r.App()
			if a != nil && a.ending != nil && a.ending() {
				r.Post(open) // nothing would show what onOpen opens now
				return
			}
			defer m.Reply(nil)
			if a != nil {
				if a.Active() == nil && a.keep && a.reopenWindow != nil {
					// The app kept running with no window: open
					// one for the message, as a Dock click does.
					a.reopenWindow()
				}
				if a.Active() != nil {
					to = a.Active()
				}
			}
			raise := true
			if onOpen != nil {
				raise = onOpen(to, m)
			}
			if w := to.Window(); raise && w != nil {
				w.Activate(m.ActivationToken)
			}
		}
		r.Post(open)
	}
}
