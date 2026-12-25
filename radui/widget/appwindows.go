package widget

import (
	"errors"

	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radui/window"
)

// errNilOpenBuild is OpenWindow's error for a nil build function.
var errNilOpenBuild = errors.New("widget: App.OpenWindow: nil build")

// App is the running app that RunApp drives: the windows it serves and
// what they share. Root.App returns it to code that runs in RunApp's
// windows, so a "New window" command, a pop-out or a preferences
// window can open another window that runs in the same loop:
//
//	newWindow := func(r *widget.Root) {
//		r.App().OpenWindow(window.Options{Title: "Untitled"}, func(r *widget.Root) widget.Widget {
//			return newEditor(r)
//		})
//	}
//
// Every window opened through the App gets the App's theme and locale
// (SetTheme and SetLocale change them in every window), follows the
// desktop's light, dark and accent settings unless
// AppOptions.NoFollowSystem or SetFollowSystem(false), and joins RunApp's accessibility
// connection. The windows close independently: each Root's OnClose is
// asked for its own window. RunApp returns nil when the last window has
// closed, or when Quit is called.
//
// An App is not safe for concurrent use: call its methods on the UI
// goroutine (in build, a callback, or a function given to Root.Post).
//
// Experimental: new in 0.3.
type App struct {
	set      *rootSet
	theme    *Theme
	locale   *locale.Tag // nil: each Root's own (the environment's)
	noFollow bool
	// newHost opens a window; it is window.App.NewWindow, and tests
	// replace it with hosts of their own.
	newHost func(o window.Options) (Host, error)
	// reopenWindow opens a window as RunApp opened the first; onReopen
	// is AppOptions.OnReopen.
	reopenWindow func() (*Root, error)
	onReopen     func(a *App, visible bool)
	// keep: the app keeps running with no window (AppOptions.LastWindow
	// on this platform), so a second launch's message opens one.
	keep bool
	// ending reports, inside the loop, that this is its last turn:
	// App.Quit was called or no window is left. Nil outside App.run.
	ending func() bool
	// wa is the window.App, and dialogs DialogRoot's Root, nil until
	// asked for.
	wa      *window.App
	dialogs *Root
}

// reopen answers a window.ReopenEvent: OnReopen, or by default, when
// no window is visible, raise the active window or open a new one. A
// window that cannot be opened is not reported: the Dock click does
// nothing, and a lost connection ends the loop through window.App.Err.
func (a *App) reopen(e window.ReopenEvent) {
	if a.onReopen != nil {
		a.onReopen(a, e.Visible)
		return
	}
	if e.Visible {
		return
	}
	if r := a.Active(); r != nil {
		if w := r.Window(); w != nil {
			w.Activate("")
		}
		return
	}
	if a.reopenWindow != nil {
		a.reopenWindow()
	}
}

// newApp is the App for RunApp's loop: windows from wa, theme th,
// FollowSystem off when noFollow.
func newApp(wa *window.App, th *Theme, noFollow bool) *App {
	a := &App{set: newRootSet(nil), theme: th, noFollow: noFollow, wa: wa}
	a.set.shed = true
	a.newHost = func(o window.Options) (Host, error) {
		w, err := wa.NewWindow(o)
		if err != nil {
			return nil, err // not a nil *window.Window in a Host
		}
		return w, nil
	}
	return a
}

// App returns the App that RunApp runs the Root in, or nil for a Root
// made with NewRoot, which no App serves.
//
// Experimental: new in 0.3.
func (r *Root) App() *App { return r.app }

// OpenWindow opens another window with options o (as
// window.App.NewWindow takes them), makes its Root with the App's
// theme and locale, sets the Root's content to what build returns, and
// adds the Root to the running loop, which draws it from the next loop
// turn. It returns the new Root, which is also App.Active until another
// window takes the keyboard.
//
// build is called once, before OpenWindow returns, with the new Root:
// as with RunApp's build it may set OnClose and the other Root fields
// and return the content (nil leaves the window empty). OpenWindow
// returns an error, and calls nothing, when build is nil or the window
// cannot be opened (window.App.NewWindow's error), which includes once
// RunApp has returned.
//
// Call it on the UI goroutine.
//
// Experimental: new in 0.3.
func (a *App) OpenWindow(o window.Options, build func(r *Root) Widget) (*Root, error) {
	if build == nil {
		return nil, errNilOpenBuild
	}
	h, err := a.newHost(o)
	if err != nil {
		return nil, err
	}
	r := a.newRoot(h)
	a.giveLocale(r)
	r.SetContent(build(r))
	return r, nil
}

// giveLocale gives a new Root the App's locale, if SetLocale set one.
func (a *App) giveLocale(r *Root) {
	if a.locale != nil {
		t := *a.locale
		r.locale, r.localeSet = &t, true
	}
}

// DialogRoot returns the App's Root without a window (see
// NewDialogRoot), for messages and questions that belong to no window,
// such as those of a tray menu while the windows are hidden or closed.
// Its Alert, Confirm, Prompt and ShowDialog each open a dialog window
// with no owner.
//
// It is made on the first call and then kept. It has the App's theme,
// locale, FollowSystem setting and accessibility, which SetTheme,
// SetLocale and SetFollowSystem change too, and RunApp's loop drives
// it. It is not in Roots and is never Active, and by itself it does not
// keep the app running or hold up a quit. An open dialog window of it
// is a window like any other: RunApp does not return for a closed last
// window while one is open.
//
// Call it on the UI goroutine.
//
// Experimental: new in 0.6.
func (a *App) DialogRoot() *Root {
	if a.dialogs == nil {
		r := NewDialogRoot(a.wa, a.theme)
		r.app = a
		r.SetFollowSystem(!a.noFollow)
		a.giveLocale(r)
		a.dialogs = r
		a.set.add(r)
	}
	return a.dialogs
}

// allRoots returns Roots and DialogRoot's, which the App's settings
// reach as well.
func (a *App) allRoots() []*Root {
	if a.dialogs == nil {
		return a.Roots()
	}
	return append(a.Roots(), a.dialogs)
}

// newRoot makes the App's Root for h, with the App's theme and
// FollowSystem setting, and adds it to the loop. It does not set the
// content.
func (a *App) newRoot(h Host) *Root {
	r := NewRoot(h, a.theme)
	r.app = a
	// Off, or on and applied now: a window opened while the app runs
	// gets no AppearanceEvent of its own, so it reads the desktop's
	// current settings (Root.SetFollowSystem).
	r.SetFollowSystem(!a.noFollow)
	a.set.add(r)
	a.set.active = r
	return r
}

// Roots returns the Roots of the App's open windows, in the order they
// were opened. The slice is the caller's.
//
// Experimental: new in 0.3.
func (a *App) Roots() []*Root {
	var out []*Root
	for _, r := range a.set.roots {
		if !r.hostClosed() && !r.windowless() {
			out = append(out, r)
		}
	}
	return out
}

// Active returns the Root of the window that last had the keyboard
// among the open ones, or else the one opened last; nil when no window
// is open. To bring a window to the front, call Activate on its
// window: r.Window().Activate("").
//
// Experimental: new in 0.3.
func (a *App) Active() *Root {
	if r := a.set.active; r != nil && !r.hostClosed() {
		return r
	}
	roots := a.Roots()
	if len(roots) == 0 {
		return nil
	}
	return roots[len(roots)-1]
}

// Theme returns the theme windows opened from now on start with: the
// one RunApp made or was given, or the last SetTheme's. A window that
// follows the desktop (Root.FollowSystem) shows that theme with the
// desktop's scheme and accent, so a Root's Theme may differ from it.
//
// Experimental: new in 0.3.
func (a *App) Theme() *Theme { return a.theme }

// SetTheme makes t the App's theme and calls SetTheme(t) on the Root
// of every open window. A nil t does nothing.
//
// Experimental: new in 0.3.
func (a *App) SetTheme(t *Theme) {
	if t == nil {
		return
	}
	a.theme = t
	for _, r := range a.allRoots() {
		r.SetTheme(t)
	}
}

// SetFollowSystem turns Root.FollowSystem on or off in every open
// window and in those opened from now on (AppOptions.NoFollowSystem
// sets it at the start). An app that lets the user pick a scheme turns
// it off before SetTheme, or the desktop's scheme replaces the pick.
//
// Experimental: new in 0.3.
func (a *App) SetFollowSystem(on bool) {
	a.noFollow = !on
	for _, r := range a.allRoots() {
		r.SetFollowSystem(on)
	}
}

// SetLocale makes t the locale of every open window (Root.SetLocale)
// and of those opened from now on. Until it is called each window
// uses the environment's locale.
//
// Experimental: new in 0.3.
func (a *App) SetLocale(t locale.Tag) {
	a.locale = &t
	for _, r := range a.allRoots() {
		r.SetLocale(t)
	}
}

// Quit ends RunApp once the current loop turn is over, with a nil
// error; RunApp then closes every window without asking their OnClose.
// To ask each window first, as the close button does, call Close on
// every Root in Roots instead: RunApp returns when the last one has
// closed. Functions posted to the Roots and not yet run when RunApp
// returns never run, and tasks still running are cancelled.
//
// Experimental: new in 0.3.
func (a *App) Quit() { a.set.quit = true }

// rootSet is what a loop serves: its roots, which root each window
// belongs to, and the Access they join. RunWith's set is fixed; an
// App's grows with OpenWindow and sheds the roots whose window closed.
type rootSet struct {
	roots  []*Root
	byWin  map[*window.Window]*Root
	acc    *Access
	shed   bool  // drop closed roots after each turn (an App's set)
	quit   bool  // App.Quit was called
	active *Root // the root whose window last took the keyboard
	// quitAsked: a window.QuitEvent came and the loop ends after the
	// first turn that ends with no window open (endIfQuitAsked), unless
	// a window's OnClose refuses first (Root.closeRefused).
	quitAsked bool
	// refused: a window's OnClose refused while this turn's events were
	// handled, so a QuitEvent later in the same turn is called off too
	// (whatever order a backend queues them in). Cleared at the start of
	// each turn.
	refused  bool
	onReopen func(window.ReopenEvent) // the App's reopen; nil in RunWith's set
}

// endIfQuitAsked ends the loop after a window.QuitEvent once every
// window has closed (each gets its CloseEvent just after it). The ask
// stays while windows are still open, so CloseEvents that come in a
// later turn still end the app; a window whose OnClose refused calls
// the quit off (Root.closeRefused), so the app keeps running.
func (s *rootSet) endIfQuitAsked() {
	if !s.quitAsked {
		return
	}
	for _, r := range s.roots {
		if !r.hostClosed() && !r.windowless() { // it has no window to close
			return
		}
	}
	s.quitAsked = false
	s.quit = true
}

// rootOf returns the Root of w's top-level window or, for a dialog
// window (ShowDialogWindow, nested ones too, and those of a Root without
// a window), of the Root that drives it; nil for a window no Root
// drives, such as an owned window the app opened itself.
func (s *rootSet) rootOf(w *window.Window) *Root {
	t := w.Toplevel()
	if r := s.byWin[t]; r != nil {
		return r
	}
	for o := t.Owner(); o != nil; o = o.Owner() {
		if r := s.byWin[o]; r != nil {
			if r.drivesDialogWindow(t) {
				return r
			}
			return nil // a window the app opened itself
		}
	}
	// The dialogs of a Root without a window have no owner that leads to
	// it (NewDialogRoot).
	for _, r := range s.roots {
		if r.windowless() && r.drivesDialogWindow(t) {
			return r
		}
	}
	return nil
}

func newRootSet(roots []*Root) *rootSet {
	s := &rootSet{byWin: map[*window.Window]*Root{}}
	for _, r := range roots {
		s.add(r)
	}
	return s
}

// add adds r, and joins it to the set's Access once the loop has one.
func (s *rootSet) add(r *Root) {
	s.roots = append(s.roots, r)
	r.set = s
	if w, ok := r.host.(*window.Window); ok {
		s.byWin[w] = r
	}
	if s.acc != nil {
		s.acc.Add(r)
	}
}

// shedClosed drops the roots whose window has closed, after the frame
// in which their posted functions ran, so the widgets of closed windows
// can be collected. A function posted to a dropped root later still
// runs (see Root.retire).
func (s *rootSet) shedClosed() {
	var open, closed []*Root
	for _, r := range s.roots {
		if r.hostClosed() {
			closed = append(closed, r)
		} else {
			open = append(open, r)
		}
	}
	if len(closed) == 0 {
		return
	}
	s.roots = open
	for _, r := range closed {
		if w, ok := r.host.(*window.Window); ok && s.byWin[w] == r {
			delete(s.byWin, w)
		}
		if s.active == r {
			s.active = nil
		}
		if r.acc != nil {
			r.acc.remove(r)
		}
		r.retire()
	}
}

// retire marks r as left by its loop: from now on Post wakes the loop
// with a retiredWake, which runs r's posted functions, since r gets no
// Step(nil) any more. Functions posted before it was marked run now.
func (r *Root) retire() {
	r.postMu.Lock()
	r.retired = true
	n := len(r.posted)
	r.postMu.Unlock()
	if n > 0 || len(r.closeHooks) > 0 {
		r.frameClosed()
	}
	r.backdrop, r.backdropOK, r.backdropKept = nil, false, false // the closed window's pixels
}

// retiredWake asks the loop to run the posted functions of a root it no
// longer serves (rootSet.shedClosed).
type retiredWake struct{ r *Root }

// Target returns nil: the event belongs to no window.
func (retiredWake) Target() *window.Window { return nil }
