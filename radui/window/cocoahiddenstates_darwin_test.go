//go:build darwin

package window

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestCocoaHiddenStatesE2E: no change of a hidden window's state brings it back
// on the screen, nor does hiding it on its way into or out of full screen. What
// was asked for meanwhile comes with Show (#572).
func TestCocoaHiddenStatesE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		a.SetKeepRunning(true)
		pump := func(d time.Duration, each func(Event)) {
			for end := time.Now().Add(d); time.Now().Before(end); {
				for e := range a.PollTimeout(10 * time.Millisecond) {
					if each != nil {
						each(e)
					}
				}
			}
		}
		const moment, animation = 100 * time.Millisecond, 2500 * time.Millisecond
		wait := func(d time.Duration) { pump(d, nil) }
		full := func(w *Window) { w.SetFullscreen(true); wait(animation) }
		for _, c := range []struct {
			name  string
			do    func(w *Window) // ends with w hidden
			owned bool            // with a window that w owns, which is hidden with it
			want  WindowState     // after Show
		}{
			{name: "maximize", do: func(w *Window) { w.Hide(); w.SetMaximized(true) }, want: WindowState{Maximized: true}},
			{name: "restore", do: func(w *Window) { w.SetMaximized(true); wait(animation); w.Hide(); w.SetMaximized(false) }},
			{name: "full screen", do: func(w *Window) { w.Hide(); w.SetFullscreen(true) }, want: WindowState{Fullscreen: true}},
			{name: "leave full screen", do: func(w *Window) { full(w); w.Hide(); w.SetFullscreen(false) }},
			{name: "looks", do: func(w *Window) {
				w.Hide()
				w.SetDecorated(false)
				w.SetSize(300, 260)
				w.SetTranslucent(true)
				w.SetMinSize(100, 100)
				w.SetDecorated(true)
			}},
			{name: "hide in full screen", do: func(w *Window) { full(w); w.Hide() }, want: WindowState{Fullscreen: true}},
			{name: "hide on the way in", do: func(w *Window) { w.SetFullscreen(true); wait(moment); w.Hide() }, want: WindowState{Fullscreen: true}},
			{name: "hide on the way out", do: func(w *Window) { full(w); w.SetFullscreen(false); wait(moment); w.Hide() }},
			{name: "owner on the way in", owned: true, do: func(w *Window) { w.SetFullscreen(true); wait(moment); w.Hide() }, want: WindowState{Fullscreen: true}},
			{name: "owner in full screen, minimized", owned: true, do: func(w *Window) { full(w); w.Minimize(); wait(moment); w.Hide() }, want: WindowState{Fullscreen: true}},
		} {
			w, err := a.NewWindow(Options{Title: "radui e2e " + c.name, Width: 400, Height: 300})
			if err != nil {
				t.Error(err)
				return
			}
			all := []*Window{w}
			if c.owned {
				o, err := a.NewWindow(Options{Title: "radui e2e owned", Width: 200, Height: 150, Owner: w})
				if err != nil {
					t.Error(err)
					return
				}
				all = append(all, o)
			}
			wait(500 * time.Millisecond)
			look := func(w *Window) string {
				win := w.be.(*cocoaWindow).win
				return fmt.Sprintf("visible %v, key %v, here %v, full %v, zoomed %v", win.SendBool("isVisible"), win.SendBool("isKeyWindow"),
					win.SendBool("isOnActiveSpace"), win.SendUint("styleMask")&styleFullScreen != 0, win.SendBool("isZoomed"))
			}
			c.do(w)
			start, last := time.Now(), make([]string, len(all))
			var log []string
			follow := func(d time.Duration, hidden bool) {
				for end := time.Now().Add(d); time.Now().Before(end); {
					for i, w := range all {
						if s := look(w); s != last[i] {
							last[i] = s
							log = append(log, fmt.Sprintf("%4d ms  window %d: %s", time.Since(start).Milliseconds(), i, s))
						}
					}
					pump(10*time.Millisecond, func(e Event) {
						switch e := e.(type) {
						case PointerEvent:
							if hidden && e.Kind != PointerLeave {
								t.Errorf("%s: the pointer is over the hidden window", c.name)
							}
						case FocusEvent, StateEvent:
							log = append(log, fmt.Sprintf("%4d ms  %T%+v", time.Since(start).Milliseconds(), e, e))
						}
					})
				}
			}
			follow(animation, true)
			for i, w := range all {
				if !w.hidden || w.be.(*cocoaWindow).win.SendBool("isVisible") {
					t.Errorf("%s: hidden %v, but window %d is on the screen", c.name, w.hidden, i)
				}
			}
			log = append(log, "Show")
			w.Show()
			follow(animation, false)
			for i, w := range all {
				if w.hidden || !w.be.(*cocoaWindow).win.SendBool("isVisible") {
					t.Errorf("%s: window %d does not show again", c.name, i)
				}
			}
			if w.state != c.want {
				t.Errorf("%s: state after Show is %+v, want %+v", c.name, w.state, c.want)
			}
			t.Logf("%s\n\t%s", c.name, strings.Join(log, "\n\t"))
			if w.state.Fullscreen {
				w.SetFullscreen(false)
				wait(animation)
			}
			w.Close()
			wait(300 * time.Millisecond)
		}
	})
}
