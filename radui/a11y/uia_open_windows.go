package a11y

import (
	"context"
	"fmt"
	"sync"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/internal/a11ycells"
	"git.radon.win/radon/radgo/radui/internal/a11ypopup"
	"git.radon.win/radon/radgo/radui/internal/winhook"
)

// Adapter serves trees to Microsoft UI Automation (UIA) on Windows, for
// Narrator, NVDA and other UIA clients. Make one with Open and call
// Close when done. Update, Remove and Close may be called from any one
// goroutine at a time (the UI goroutine in widget); Active from any.
// Trees passed to Update belong to the adapter afterwards.
type Adapter struct {
	u *uiaAdapter
}

var hookOnce sync.Once

func init() {
	adapterThreadInit = func() bool { return win32.CoInitializeEx(win32.COINIT_MULTITHREADED) == nil }
	adapterThreadExit = win32.CoUninitialize
}

// Open connects to UI Automation. It serves windows made by package
// window: each window's provider is returned from its window procedure
// (WM_GETOBJECT). opt.Native must give each window's HWND
// (window.Window.Native); without it Open fails with an error wrapping
// ErrUnsupported, as it does when UIAutomationCore.dll lacks a function
// the adapter needs. When ctx is already done it returns an error
// wrapping ctx.Err(). Open itself does not block.
//
// OnRequest and OnActive run on a goroutine of the adapter's, one at a
// time. UI Automation calls the adapter mostly on the window's UI
// thread, and reads the latest tree there; requests come back through OnRequest, to be handled
// on the UI goroutine (window.App.Post). The environment variable
// RADUI_A11Y set to a true value forces Active on.
func Open(ctx context.Context, opt *Options) (*Adapter, error) {
	if ctx.Err() != nil {
		return nil, cancelled(ctx)
	}
	if opt == nil || opt.Native == nil {
		return nil, fmt.Errorf("%w: Options.Native is required on Windows", ErrUnsupported)
	}
	if err := loadUIA(); err != nil {
		return nil, err
	}
	a := &Adapter{u: newUIAAdapter(opt)}
	// Installed once per process and never removed (UIA_DESIGN.md 8.4):
	// with no adapter open it only does WM_DESTROY's cleanup.
	hookOnce.Do(func() { winhook.Set(uiaHook(uiaHookFuncs)) })
	return a, nil
}

// Active reports whether a UI Automation client asked for one of the
// app's windows since Open, a client listens for events, or RADUI_A11Y
// forces it on: building trees is worth it.
func (a *Adapter) Active() bool { return a.u.Active() }

// Update replaces window win's tree. The adapter keeps t, so the caller
// must not change it afterwards. Events for the differences from the
// previous tree are raised while UIA clients listen.
func (a *Adapter) Update(win uint32, t *Tree) { a.u.Update(win, t) }

// Announce asks screen readers to say text, without moving the focus:
// a status change such as "3 files copied". p says whether it waits for
// what is being read (Polite) or interrupts it (Assertive). Text is
// trimmed of space and cut to 1024 bytes; empty text is ignored, as is
// everything while no UI Automation client listens.
//
// It raises a UI Automation notification (kind ActionCompleted; Polite
// as MostRecent, Assertive as ImportantMostRecent) on window win's
// root element, which Narrator and NVDA read. A window that is not
// known is ignored, and so is everything before Windows 10 1709, which
// has no notifications. Any goroutine may call it.
func (a *Adapter) Announce(win uint32, text string, p Politeness) { a.u.Announce(win, text, p) }

// Remove forgets window win; its elements tell clients they are gone.
// No OnRequest for it starts after Remove returns. A win that is not
// known is ignored. Do not call it from OnRequest or OnActive (see
// Options.OnRequest).
func (a *Adapter) Remove(win uint32) { a.u.Remove(win) }

// Done returns a channel that is closed when the adapter no longer
// serves. UI Automation has no connection that can be lost, so only
// Close closes it (the Linux adapter also does when its accessibility
// bus goes away). Each call returns the same channel. Any goroutine may
// call it.
//
// Experimental: new in 0.6.
func (a *Adapter) Done() <-chan struct{} { return a.u.Done() }

// Close stops the adapter. It does not wait for UI Automation; the
// adapter's elements are disconnected afterwards on its own thread. No
// OnRequest or OnActive starts after Close returns. Only the first call
// does anything. Do not call it from OnRequest or OnActive (see
// Options.OnRequest). Do not use the adapter afterwards.
func (a *Adapter) Close() { a.u.Close() }

func init() {
	// Package widget makes nodes for table cells (radgo #65).
	a11ycells.Want = func(ad any) (cells, more bool) {
		a, ok := ad.(*Adapter)
		return ok && a != nil, false
	}
	// Package widget names a window's native popups through
	// internal/a11ypopup before each Update (radgo #36).
	a11ypopup.Set = func(ad any, win uint32, ps []a11ypopup.Popup) {
		if a, ok := ad.(*Adapter); ok && a != nil && a.u != nil {
			a.u.setPopups(win, ps)
		}
	}
}
