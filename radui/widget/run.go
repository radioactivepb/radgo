package widget

import (
	"context"
	"iter"
	"time"

	"git.radon.win/radon/radgo/radui/window"
)

// Run drives roots until the app has no windows left: it polls events,
// hands each to the Root of its window (events for no window, such as
// the app's own posted events, to every root), closes a window on a
// close request when its Root's OnClose allows it, and calls Frame on
// every root. It also connects the roots to the platform's
// accessibility service, in the background, and serves their trees
// while an assistive technology listens.
//
// Run must be called on the goroutine that made the app (see Threading
// in the package doc) and returns when the app stops: nil once the last
// window is closed, the app's error (window.App.Err) when it failed, or
// the first error a Root's Frame returned. Before it returns, it
// cancels every running task of the roots (Root.Go); their OnDone is
// not called unless the roots' loop runs again. It does not close the
// app: call App.Close after it, which also removes the temporary files of
// drops.
//
// Run is RunWith(context.Background(), app, nil, roots...). An app that
// needs its own loop can do the same with Root.Step, Root.Deadline and
// an Access.
func Run(app *window.App, roots ...*Root) error {
	return RunWith(context.Background(), app, nil, roots...)
}

// RunOptions configures RunWith. A nil *RunOptions and the zero value
// are what Run does.
type RunOptions struct {
	// Access is the accessibility connection to use. Nil means RunWith
	// starts one in the background (StartAccess with nil options) and
	// closes it when it returns; set NoAccess to run without one.
	// RunWith adds its roots to a given Access (adding twice is
	// harmless) and does not close it. To name the app, StartAccess
	// with AccessOptions.AppName and pass the result here.
	Access *Access
	// NoAccess turns accessibility off when Access is nil.
	NoAccess bool
	// OnTick, if set, is called on the UI goroutine once per loop turn,
	// after events are handled and before frames are drawn. Use it for
	// work polled from outside (a channel, a file watcher); for timed
	// work use Root.After.
	OnTick func()
}

// RunWith is Run with a context and options. It returns when the app has
// no windows left (nil, or the app's error), when a Root's Frame fails
// (that error), or when ctx is done (ctx.Err(); the windows stay open
// for the caller to close). ctx is checked once per loop turn, after
// the events are handled, so when ctx is done in the turn that closes
// the last window, RunWith returns ctx.Err(). It watches ctx with
// context.AfterFunc, which posts a wake-up to the app, and stops that
// watch before it returns; a wake-up already posted may still be in the
// app's queue then, and Root.Step ignores it. An Access RunWith started
// itself is closed, and its opening stopped, before it returns. Calling
// RunWith again on the same roots (after a cancelled run) is allowed:
// roots are added to the Access idempotently, and tasks started after
// the first run ended run normally.
//
// Call it on the goroutine that made the app. The loop is Root.Step for
// every event, routed to the Root of the event's window (popups to
// their toplevel's Root, events for no window to every Root; a close
// request for a window no Root owns closes it), then OnTick, then
// Step(nil) for every Root, sleeping until the earliest Root.Deadline.
// On Windows, while a screen reader listens, a new window's Root also has
// a Step(nil) before the next sleep, so its first frame can come before
// the first OnTick (#317).
func RunWith(ctx context.Context, app *window.App, opt *RunOptions, roots ...*Root) error {
	return runLoop(ctx, app, opt, roots)
}

// loopApp is what the loop uses of *window.App; tests replace it.
type loopApp interface {
	Running() bool
	PollTimeout(timeout time.Duration) iter.Seq[window.Event]
	Post(window.Event)
	Err() error
}

// runLoop is RunWith on loopApp.
func runLoop(ctx context.Context, app loopApp, opt *RunOptions, roots []*Root) error {
	return runSet(ctx, app, opt, newRootSet(roots))
}

// runSet serves the roots of s until the app stops, ctx is done, a
// frame fails or App.Quit is called. Roots that OpenWindow adds to s
// while it runs join the loop from the next event or frame.
func runSet(ctx context.Context, app loopApp, opt *RunOptions, s *rootSet) error {
	if opt == nil {
		opt = &RunOptions{}
	}
	if err := ctx.Err(); err != nil {
		for _, r := range s.roots {
			r.cancelRunning()
		}
		return err
	}
	acc := opt.Access
	if acc == nil && !opt.NoAccess {
		// Connect in the background, since the bus may take a while to
		// start the service; ctx bounds that opening too.
		acc = startAccess(ctx, app.Post, nil)
		defer acc.Close()
	}
	s.acc = acc
	defer func() { s.acc = nil }()
	if acc != nil {
		for _, r := range s.roots {
			acc.Add(r)
		}
	}
	stop := context.AfterFunc(ctx, func() { app.Post(wakeEvent{}) })
	defer stop()
	// However the loop ends, no task outlives it: their callbacks could
	// never run, and their goroutines would leak. The roots of windows
	// that closed were shed with their tasks cancelled (Step).
	defer func() {
		for _, r := range s.roots {
			r.cancelRunning()
		}
	}()
	for app.Running() && !s.quit {
		if accessOpensAtOnce && acc != nil && acc.listening() {
			// A window not drawn yet gets its first frame and tree before
			// the Poll in which Windows asks for them (#317).
			// By index: a Step may open a window, which needs its own.
			for i := 0; i < len(s.roots); i++ {
				if r := s.roots[i]; !r.stepped {
					if err := r.Step(nil); err != nil {
						return err
					}
				}
			}
		}
		timeout := time.Duration(-1)
		for _, r := range s.roots {
			if d := r.Deadline(); d >= 0 && (timeout < 0 || d < timeout) {
				timeout = d
			}
		}
		// A refusal from OnTick or Step (after the last turn's events)
		// must not call off this turn's QuitEvent.
		s.refused = false
		for ev := range app.PollTimeout(timeout) {
			if e, ok := ev.(retiredWake); ok {
				e.r.frameClosed() // a closed window's root that s let go of
				continue
			}
			switch e := ev.(type) {
			case window.QuitEvent:
				s.quitAsked = !s.refused // a refusal in this turn already called it off
			case window.ReopenEvent:
				if s.onReopen != nil {
					s.onReopen(e)
				}
			}
			w := ev.Target()
			if w == nil {
				// Settings and the app's own posted events concern
				// every window.
				for _, r := range s.roots {
					r.Step(ev)
				}
				continue
			}
			if r := s.rootOf(w); r != nil { // popups and dialog windows belong to their window's root
				if e, ok := ev.(window.FocusEvent); ok && e.Focused && e.Window == w && !r.windowless() {
					s.active = r
				}
				r.Step(ev)
			} else if _, ok := ev.(window.CloseEvent); ok && w.Parent() == nil {
				w.Close() // a window no root owns
			}
		}
		s.endIfQuitAsked()
		if err := ctx.Err(); err != nil {
			return err
		}
		if opt.OnTick != nil {
			opt.OnTick()
		}
		// Roots without a window draw last: a dialog of theirs may belong
		// to another Root's window (SetDialogOwner), which has to be on
		// screen first. Not every compositor puts an owned window above an
		// owner that appears after it (sway).
		for _, windowless := range []bool{false, true} {
			for _, r := range s.roots {
				if r.windowless() != windowless {
					continue
				}
				if err := r.Step(nil); err != nil {
					return err
				}
			}
		}
		if s.shed {
			s.shedClosed()
		}
	}
	return app.Err()
}

// Step advances r. With an event, it only handles ev, if ev belongs to
// r's window or one of its popups, or to no window (desktop settings
// and posted events): a close request for r's window closes it when
// r.OnClose allows (which also takes r out of its Access), an
// accessibility request for r is carried out, radui's own wake-ups are
// dropped, and everything else goes to Handle. When r's host is a
// *window.Window, events for other windows are ignored; any other host
// cannot tell windows apart, so Step hands every event with a window to
// Handle (a close request then asks no OnClose and closes nothing). A
// Root without a window (NewDialogRoot) takes the events of its dialog
// windows and ignores those of every other window. It draws nothing and
// returns nil.
//
// With a nil event, Step runs the frame: Frame (due timers and
// animations, layout, paint), and then, when r was added to an Access
// and an assistive technology listens, sends r's tree if it changed. It
// returns Frame's error. Call it once after each poll, so a burst of
// events costs one frame. Once r's window has closed there is no Frame:
// Step(nil) only runs the functions given to Post, and drops r's timers
// and animations, so r.Deadline() is -1 from then on and a loop that
// serves several windows sleeps.
//
// Step is for loops that serve one root per window; call it on the UI
// goroutine. Sleep until r.Deadline() between polls, or timers and
// animations stall. With several roots, call Step(nil) of those without a
// window (NewDialogRoot) last: a dialog of theirs may belong to another
// root's window (SetDialogOwner), which has to be on screen first. This is
// the loop Run runs, for one root:
//
//	acc := widget.StartAccess(ctx, app, nil)
//	defer acc.Close()
//	acc.Add(root)
//	if err := root.Step(nil); err != nil { // the first frame, before a screen reader asks
//		return err
//	}
//	for app.Running() {
//		for ev := range app.PollTimeout(root.Deadline()) {
//			root.Step(ev) // handle only
//		}
//		if err := root.Step(nil); err != nil { // the frame
//			return err
//		}
//	}
//	return app.Err()
func (r *Root) Step(ev window.Event) error {
	if ev == nil {
		r.stepped = true
		if r.hostClosed() {
			if !r.tasksOff {
				r.cancelTasks() // closed some other way than closeHost
			}
			r.frameClosed()
		} else if err := r.Frame(); err != nil {
			return err
		}
		if r.acc != nil {
			r.acc.sync(r)
		}
		if r.hostClosed() {
			r.closeDialogRoots()
		}
		if err := r.stepDialogRoots(); err != nil {
			return err
		}
		return r.stepToolRoots()
	}
	if r.tool != nil && r.syncToolHeld() {
		var ok bool
		if ev, ok = blockedInput(ev); !ok {
			return nil
		}
	}
	switch e := ev.(type) {
	case retiredWake:
		// Run handles these itself; a loop of the app's own hands them
		// to Step: a closed dialog window's Root has no Step(nil) left.
		e.r.frameClosed()
		return nil
	case wakeEvent, accessReady:
		return nil // only wakes the loop; Step(nil) does the work
	case accessRefresh:
		if e.a == r.acc {
			r.accSent = 0 // someone new listens: send the whole tree
		}
		r.stepDialogEvent(ev)
		return nil
	case accessRequest:
		if e.a == r.acc && r.acc != nil && e.r.Window == r.accessWin {
			r.HandleAccess(e.r)
		} else {
			r.stepDialogEvent(ev)
		}
		return nil
	}
	if t := ev.Target(); t != nil {
		if c := r.dialogRootFor(t); c != nil {
			return c.Step(ev) // a dialog or tool window's (dialogwindow.go, toolwindow.go)
		}
		w, ok := r.host.(*window.Window)
		if ok && t.Toplevel() != w {
			return nil // another window's
		}
		if _, isClose := ev.(window.CloseEvent); isClose && ok && t == w {
			if !r.holdsInput(ev) {
				r.closeAsked()
			}
			return nil
		}
	}
	r.Handle(ev)
	return nil
}

// closeAsked carries out the user's wish to close r's window.
func (r *Root) closeAsked() {
	if r.OnClose == nil || r.OnClose() {
		r.closeHost()
	} else {
		r.closeRefused()
	}
}

// A window is a full host.
var (
	_ Host            = (*window.Window)(nil)
	_ Clipboarder     = (*window.Window)(nil)
	_ PrimarySelector = (*window.Window)(nil)
	_ TextInputHost   = (*window.Window)(nil)
	_ Dragger         = (*window.Window)(nil)
	_ FileDialoger    = (*window.Window)(nil)
)
