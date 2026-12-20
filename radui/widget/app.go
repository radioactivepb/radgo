package widget

import (
	"context"
	"errors"

	"git.radon.win/radon/radui-go/v2/window"
)

// errNilBuild is RunApp's error for a nil build function. It is not
// exported: a nil build is a programmer error, not a condition callers
// branch on.
var errNilBuild = errors.New("widget: RunApp: nil build")

// AppOptions configures RunApp. A nil *AppOptions and the zero value
// mean a 640x480 window with no title, the system UI fonts in the Light
// scheme, following the desktop's light, dark and accent settings, and
// accessibility named after the program.
type AppOptions struct {
	// Window is the window to open: title, size, app ID. Zero fields
	// mean window.Options' defaults.
	Window window.Options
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
}

// RunApp is the short path from main to a running window: it connects
// to the window system (window.NewApp), loads the theme, opens one
// window, makes its Root, sets the Root's content to what build
// returns, and runs the loop (RunWith) until the window is closed or
// ctx is done. It closes the app before it returns.
//
// build is called once, on the UI goroutine, before the first frame,
// with the new Root; it may set Root fields such as OnClose and
// OnThemeChange, keep the Root for later (Root.Close, Root.ShowDialog,
// Root.SetFollowSystem), and return the content (nil leaves the window
// empty). A nil build makes RunApp return an error before it connects
// to the window system.
//
// RunApp returns nil once the window has closed, ctx.Err() when ctx is
// done first, and otherwise the first error of: connecting to the
// window system (window.App.Err), loading the theme (NewTheme's error,
// when opt.Theme is nil), opening the window (window.App.NewWindow) and
// running (RunWith). build is not called when an error comes before it.
//
// Call RunApp from main, as window.NewApp requires on macOS. Apps that
// need more than one window, an Access of their own or their own loop
// use those steps directly: window.NewApp, NewTheme, App.NewWindow,
// NewRoot and Run or RunWith.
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
	app := window.NewApp()
	defer app.Close()
	if err := app.Err(); err != nil {
		return err
	}
	th := opt.Theme
	if th == nil {
		var err error
		if th, err = NewTheme(opt.Scheme); err != nil {
			return err
		}
	}
	w, err := app.NewWindow(opt.Window)
	if err != nil {
		return err
	}
	root := newAppRoot(w, th, opt, build)
	acc := StartAccess(ctx, app, opt.AccessOptions)
	defer acc.Close()
	return RunWith(ctx, app, &RunOptions{Access: acc, OnTick: opt.OnTick}, root)
}

// newAppRoot is RunApp's Root for host h: theme th, FollowSystem as opt
// says, and the content build returns.
func newAppRoot(h Host, th *Theme, opt *AppOptions, build func(*Root) Widget) *Root {
	r := NewRoot(h, th)
	if opt.NoFollowSystem {
		r.SetFollowSystem(false)
	}
	r.SetContent(build(r))
	return r
}
