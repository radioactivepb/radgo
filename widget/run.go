package widget

import (
	"os"
	"path/filepath"
	"time"

	"git.radon.win/radon/radui-go/a11y"

	"git.radon.win/radon/radui-go/window"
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
// the first error a Root's Frame returned.
//
// Run is a convenience; an app that needs its own loop can do the same
// with Root.Handle, Root.Frame and Root.Deadline.
func Run(app *window.App, roots ...*Root) error {
	byWin := map[*window.Window]*Root{}
	for i, r := range roots {
		if w, ok := r.host.(*window.Window); ok {
			byWin[w] = r
		}
		r.accessWin = uint32(i + 1)
	}
	// Accessibility: connect in the background, since the bus may take
	// a while to start the service, and describe the windows only while
	// assistive technologies listen.
	var adapter *a11y.Adapter
	sent := make([]uint64, len(roots))
	removed := make([]bool, len(roots))
	go func() {
		ad, err := a11y.Open(a11y.Options{
			AppName:   filepath.Base(os.Args[0]),
			OnRequest: func(r a11y.Request) { app.Post(accessRequest{r}) },
			OnActive:  func(bool) { app.Post(accessRefresh{}) },
			Native: func(win uint32) uintptr {
				if i := int(win) - 1; i >= 0 && i < len(roots) {
					if w, ok := roots[i].host.(*window.Window); ok {
						return w.Native()
					}
				}
				return 0
			},
		})
		if err == nil {
			app.Post(accessReady{ad})
		}
	}()
	defer func() {
		if adapter != nil {
			adapter.Close()
		}
	}()
	for app.Running() {
		timeout := time.Duration(-1)
		for _, r := range roots {
			if d := r.Deadline(); d >= 0 && (timeout < 0 || d < timeout) {
				timeout = d
			}
		}
		for ev := range app.PollTimeout(timeout) {
			switch e := ev.(type) {
			case accessReady:
				adapter = e.a
				continue
			case accessRefresh:
				clear(sent)
				continue
			case accessRequest:
				for _, r := range roots {
					if r.accessWin == e.r.Window {
						r.HandleAccess(e.r)
					}
				}
				continue
			}
			w := ev.Target()
			if w == nil {
				// Settings and the app's own posted events concern
				// every window.
				for _, r := range roots {
					r.Handle(ev)
				}
				continue
			}
			r := byWin[w.Toplevel()] // popups belong to their window's root
			if _, ok := ev.(window.CloseEvent); ok && w.Parent() == nil {
				if r == nil || r.OnClose == nil || r.OnClose() {
					w.Close()
				}
				continue
			}
			if r != nil {
				r.Handle(ev)
			}
		}
		for _, r := range roots {
			if w, ok := r.host.(*window.Window); ok && w.Closed() {
				continue
			}
			if err := r.Frame(); err != nil {
				return err
			}
		}
		if adapter != nil && adapter.Active() {
			for i, r := range roots {
				w, _ := r.host.(*window.Window)
				switch {
				case w != nil && w.Closed():
					if !removed[i] {
						adapter.Remove(r.accessWin)
						removed[i] = true
					}
				case r.accessStamp() != sent[i]:
					title := ""
					if w != nil {
						title = w.Title()
					}
					adapter.Update(r.accessWin, r.AccessTree(title))
					sent[i] = r.accessStamp()
				}
			}
		}
	}
	return app.Err()
}

// Events Run posts to itself from the accessibility adapter.
type (
	accessReady   struct{ a *a11y.Adapter }
	accessRefresh struct{}
	accessRequest struct{ r a11y.Request }
)

// Target returns nil: the event belongs to no window.
func (accessReady) Target() *window.Window { return nil }

// Target returns nil: the event belongs to no window.
func (accessRefresh) Target() *window.Window { return nil }

// Target returns nil: the event belongs to no window.
func (accessRequest) Target() *window.Window { return nil }

// A window is a full host.
var (
	_ Host            = (*window.Window)(nil)
	_ Clipboarder     = (*window.Window)(nil)
	_ PrimarySelector = (*window.Window)(nil)
	_ TextInputHost   = (*window.Window)(nil)
	_ Dragger         = (*window.Window)(nil)
	_ FileDialoger    = (*window.Window)(nil)
)
