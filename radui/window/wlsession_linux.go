//go:build linux

package window

import (
	"time"

	"git.radon.win/radon/radgo/radui/platform/wayland/staging"
)

// Opening maximized, the size limit that the desktop suggests, and
// xdg-session-management-v1 on Wayland (#280).
//
// A toplevel joins the session, by Options.SessionName, right after it is
// made and before its first commit, on Show as well as on NewWindow. When it
// goes, its xdg_toplevel is destroyed first and its xdg_toplevel_session_v1
// after it: KWin stores the window's state at that moment, and only while the
// session object is there. Nothing is ever removed from the session.

// sessionWait bounds how long OpenSession waits for the compositor.
const sessionWait = 2 * time.Second

// maximizeWait bounds how long a new window of a session waits to be
// maximized before its first frame.
const maximizeWait = 250 * time.Millisecond

// wlSession is the backend's session.
type wlSession struct {
	mgr  *staging.SessionManager
	open *staging.Session // nil without one, and once another client has it
}

// wlPlace is what a window keeps about its size and session.
type wlPlace struct {
	ts *staging.ToplevelSession // nil when not in a session
	// boundW and boundH are the largest size the compositor suggests for
	// the window geometry, 0 when it has said nothing.
	boundW, boundH int
	// floatW and floatH are the content size to go back to when the window
	// stops being maximized, fullscreen or tiled and the compositor leaves
	// the size to us.
	floatW, floatH int
	ownSize        bool // Options.SessionOwnSize
	// openedFixed means the session brought the window back maximized,
	// fullscreen or tiled, and it has not floated since.
	openedFixed bool
}

func (b *wlBackend) openSession(id string) (string, error) {
	if b.session.open != nil {
		return "", errSessionOpen
	}
	if b.session.mgr == nil {
		m := &staging.SessionManager{}
		g, ok := b.reg.Find("xdg_session_manager_v1")
		if !ok {
			return "", ErrNoSessions
		}
		if err := b.reg.Bind(g, 1, &m.Proxy, m); err != nil {
			return "", err
		}
		b.session.mgr = m
	}
	// The reason is always a launch: a desktop then puts the window where
	// it was on the workspace the user is on.
	s, err := b.session.mgr.GetSession(staging.SessionReasonLaunch, id)
	if err != nil {
		return "", err
	}
	answered := false
	s.OnCreated = func(string) { answered = true }
	s.OnRestored = func() { answered = true }
	s.OnReplaced = func() {
		answered = true
		b.dropSession(s)
	}
	b.session.open = s
	for until := time.Now().Add(sessionWait); !answered; {
		left := time.Until(until)
		if left <= 0 {
			b.dropSession(s)
			return "", errSessionTimeout
		}
		if _, err := b.conn.DispatchTimeout(left); err != nil {
			b.app.fail(err)
			return "", err
		}
	}
	return s.SessionID, nil
}

// dropSession stops using s, which keeps what the compositor has stored.
func (b *wlBackend) dropSession(s *staging.Session) {
	if s == nil || b.session.open != s {
		return
	}
	for _, ww := range b.windows {
		ww.leaveSession()
	}
	s.Destroy()
	b.session.open = nil
}

func (b *wlBackend) closeSession() {
	b.dropSession(b.session.open)
	if b.session.mgr != nil {
		b.session.mgr.Destroy()
	}
}

// joinSession adds a new toplevel to the session, before its first commit.
func (ww *wlWindow) joinSession() error {
	s := ww.b.session.open
	if s == nil || ww.w.sessionName == "" {
		return nil
	}
	var err error
	ww.place.ts, err = s.RestoreToplevel(ww.top, ww.w.sessionName)
	return err
}

// leaveSession is for a toplevel that is destroyed already, so that its last
// state is stored, or for a session that has ended.
func (ww *wlWindow) leaveSession() {
	if ww.place.ts != nil {
		ww.place.ts.Destroy()
		ww.place.ts = nil
	}
}

// openMaximized asks for the maximized state of a new window. Without a
// session it comes before the first commit, so the first configure is that
// of the maximized window. The state that a session has for the window goes
// before Options.Maximized, and whether it has one is known only with the
// first configure (configured). The window has no buffer then yet, so its
// first frame is of the right size all the same.
func (ww *wlWindow) openMaximized(o Options, configured bool) error {
	if !o.Maximized || configured != (ww.place.ts != nil) || configured && ww.place.ts.Restored {
		return nil
	}
	if err := ww.top.SetMaximized(); err != nil || !configured {
		return err
	}
	// The answer can take the compositor a moment, also past a Roundtrip.
	for until := time.Now().Add(maximizeWait); !ww.maximized; {
		left := time.Until(until)
		if left <= 0 {
			break // refused
		}
		if _, err := ww.b.conn.DispatchTimeout(left); err != nil {
			return err
		}
	}
	return nil
}

// afterShow puts right what a session restored on Show and the app had
// changed while the window was hidden; w and h are its size then, and
// resized means that SetSize asked for it.
func (ww *wlWindow) afterShow(resized bool, w, h int) {
	if ww.place.ts == nil || !ww.place.ts.Restored {
		return
	}
	if ww.maximized && !ww.keepMax {
		ww.top.UnsetMaximized()
	}
	if ww.fullscreen && !ww.keepFull {
		ww.top.UnsetFullscreen()
	}
	if resized {
		ww.setSize(w, h) // does nothing for a maximized window
	}
}

// ownSessionSize reports whether the first configure of a window from a
// session leaves its size to the app (Options.SessionOwnSize). The size in it
// is then taken for one that SetSize has replaced, as the compositor repeats
// it while the window floats.
func (ww *wlWindow) ownSessionSize() bool {
	p := &ww.place
	if !p.ownSize || p.ts == nil || !p.ts.Restored || ww.fixedSize() {
		return false
	}
	ww.sizeSet, ww.cfgW, ww.cfgH = true, ww.pendW, ww.pendH
	return true
}

// firstFloat reports whether a window with Options.SessionOwnSize that its
// session opened maximized, fullscreen or tiled now floats for the first
// time. KWin does not store the floating size with such a window, so it
// configures the size it had until now; the app's own size goes before that.
func (ww *wlWindow) firstFloat(first bool) bool {
	p := &ww.place
	if first {
		p.openedFixed = p.ownSize && p.ts != nil && p.ts.Restored && ww.fixedSize()
	}
	if !p.openedFixed || ww.fixedSize() {
		return false
	}
	p.openedFixed = false
	ww.frame.other = false // frameLeftOther would answer for the next time
	if p.floatW == 0 {
		return false
	}
	ww.sizeSet, ww.cfgW, ww.cfgH = true, ww.pendW, ww.pendH
	return true
}

// ownSize is the content size after a configure that leaves it to the
// window: the present one, the one from before it was maximized, fullscreen
// or tiled, and for a toplevel that is new (first) no larger than the
// compositor suggests, but not below its smallest size.
func (ww *wlWindow) ownSize(first bool) (int, int) {
	w, p := ww.w, &ww.place
	nw, nh := w.width, w.height
	back := !ww.fixedSize() && fixedState(w.state) && p.floatW > 0
	if back {
		nw, nh = p.floatW, p.floatH
	}
	if first || back {
		if p.boundW > 0 {
			nw = max(min(nw, p.boundW), ww.minW, 1)
		}
		if p.boundH > 0 {
			nh = max(min(nh, p.boundH-ww.titleH()), ww.minH, 1)
		}
	}
	return nw, nh
}

// keepFloatSize notes the size of a floating window that a configure is
// about to maximize, make fullscreen or tile.
func (ww *wlWindow) keepFloatSize() {
	if ww.fixedSize() && !fixedState(ww.w.state) {
		ww.place.floatW, ww.place.floatH = ww.w.width, ww.w.height
	}
}

func (ww *wlWindow) fixedSize() bool { return ww.maximized || ww.fullscreen || ww.tiled }

func fixedState(s WindowState) bool { return s.Maximized || s.Fullscreen || s.Tiled }
