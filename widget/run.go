package widget

import (
	"time"

	"git.radon.win/radon/radui-go/window"
)

// Run drives roots until the app has no windows left: it polls events,
// hands each to the Root of its window, closes windows whose Root allows
// it, and calls Frame on every root. It returns the app's error, if any.
//
// Run is a convenience; an app that needs its own loop can do the same
// with Root.Handle, Root.Frame and Root.Deadline.
func Run(app *window.App, roots ...*Root) error {
	byWin := map[*window.Window]*Root{}
	for _, r := range roots {
		if w, ok := r.host.(*window.Window); ok {
			byWin[w] = r
		}
	}
	for app.Running() {
		timeout := time.Duration(-1)
		for _, r := range roots {
			if d := r.Deadline(); d >= 0 && (timeout < 0 || d < timeout) {
				timeout = d
			}
		}
		for ev := range app.PollTimeout(timeout) {
			w := ev.Target()
			if w == nil {
				// Settings and the app's own posted events concern
				// every window.
				for _, r := range roots {
					r.Handle(ev)
				}
				continue
			}
			r := byWin[w]
			if _, ok := ev.(window.CloseEvent); ok {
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
	}
	return app.Err()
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
