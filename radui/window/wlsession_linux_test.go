//go:build linux

package window

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// sessionWlFake is a compositor with size bounds and sessions. The order of
// the requests that matter is in log.
type sessionWlFake struct {
	*wlFake
	bounds    [2]int32
	known     string          // the session id it knows
	names     map[string]bool // the windows it has stored there, true: maximized
	mute      bool            // never answers get_session
	mu        sync.Mutex      // guards what follows, and names
	log       []string
	session   uint32 // object ids
	restoring uint32
	stored    string
	first     bool // the toplevel waits for its first configure
	wantMax   bool
}

func newSessionWlFake(t *testing.T, f *sessionWlFake) *sessionWlFake {
	t.Setenv("RADUI_BACKEND", "wayland")
	gs := []wlFakeGlobal{}
	if f.names != nil {
		gs = append(gs, wlFakeGlobal{"xdg_session_manager_v1", 1})
	}
	f.wlFake = newWlFake(t, wlFakeOptions{Globals: gs, Hook: f.hook})
	return f
}

// note is called with mu held.
func (f *sessionWlFake) note(s string) { f.log = append(f.log, s) }

func (f *sessionWlFake) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.log
	f.log = nil
	return l
}

// configure sends the toplevel a size and its states.
func (f *sessionWlFake) configure(s *wlFake, w, h int32, states ...uint32) {
	s.mu.Lock()
	top, xs := s.top, s.xsurf
	s.mu.Unlock()
	if f.bounds[0] > 0 {
		s.send(top, 2, f.bounds[0], f.bounds[1])
	}
	if states == nil {
		states = []uint32{}
	}
	s.send(top, 0, w, h, states)
	s.send(xs, 0, uint32(1))
}

func (f *sessionWlFake) hook(s *wlFake, iface string, id uint32, op uint16, a []byte) bool {
	u := func(i int) uint32 { return wle.Uint32(a[4*i:]) }
	f.mu.Lock()
	defer f.mu.Unlock()
	switch iface {
	case "xdg_session_manager_v1":
		if op != 1 {
			f.note("manager destroy")
			return true
		}
		s.bind(u(0), "xdg_session_v1")
		f.session = u(0)
		asked := ""
		if u(2) != 0 {
			asked, _ = str(a[8:])
		}
		f.note("session " + asked)
		switch {
		case f.mute:
		case asked != "" && asked == f.known:
			s.send(f.session, 1)
		default:
			s.send(f.session, 0, "new-id")
		}
		return true
	case "xdg_session_v1":
		if op == 3 {
			name, _ := str(a[8:])
			s.bind(u(0), "xdg_toplevel_session_v1")
			f.note("restore " + name)
			f.restoring, f.stored = u(0), name
			return true
		}
		f.note([]string{"session destroy", "session remove", "add", "", "remove window"}[op])
		return true
	case "xdg_toplevel_session_v1":
		f.note("window session destroy")
		return true
	case "xdg_surface":
		if op == 1 {
			f.first, f.wantMax, f.restoring = true, false, 0
			f.note("toplevel")
		}
	case "xdg_toplevel":
		switch op {
		case 0:
			f.note("toplevel destroy")
		case 9:
			f.note("maximize")
			f.wantMax = true
			if !f.first {
				f.configure(s, 900, 700, wayland.StateMaximized)
			}
		case 10:
			f.note("unmaximize")
			f.configure(s, 0, 0)
		}
	case "wl_surface":
		if op != 6 || !f.first {
			return op == 6
		}
		f.first = false
		f.note("commit")
		if f.restoring != 0 {
			if maxed, ok := f.names[f.stored]; ok {
				s.send(f.restoring, 0)
				if maxed {
					f.configure(s, 900, 700, wayland.StateMaximized)
				} else {
					f.configure(s, 333, 222)
				}
				return true
			}
		}
		if f.wantMax {
			f.configure(s, 900, 700, wayland.StateMaximized)
		} else {
			f.configure(s, 0, 0)
		}
		return true
	}
	return false
}

func sessionWlSize(t *testing.T, w *Window, what string, ww, wh int, maximized bool) {
	t.Helper()
	if gw, gh := w.Size(); gw != ww || gh != wh || w.State().Maximized != maximized {
		t.Errorf("%s: %dx%d, maximized %v; want %dx%d, %v", what, gw, gh, w.State().Maximized, ww, wh, maximized)
	}
}

// Options.Maximized is asked for before the first commit, so the window
// never has its normal size; a configure that leaves the size to the window
// afterwards gives it that size, also after Hide and Show and for a window
// that was maximized later.
func TestWaylandOpenMaximized(t *testing.T) {
	f := newSessionWlFake(t, &sessionWlFake{})
	a := NewApp()
	defer a.Close()
	w, err := a.NewWindow(Options{Width: 400, Height: 300, Maximized: true})
	if err != nil {
		t.Fatal(err)
	}
	if l := f.take(); !slices.Equal(l, []string{"toplevel", "maximize", "commit"}) {
		t.Errorf("requests %v", l)
	}
	sessionWlSize(t, w, "opened", 900, 700-decoTitle, true)
	normal := func() bool { return !w.State().Maximized }
	maxed := func() bool { return w.State().Maximized }
	w.SetMaximized(false)
	wlPump(t, a, "restored", normal)
	sessionWlSize(t, w, "restored", 400, 300, false)

	w.SetSize(420, 310)
	w.SetMaximized(true)
	wlPump(t, a, "maximized", maxed)
	w.SetMaximized(false)
	wlPump(t, a, "restored again", normal)
	sessionWlSize(t, w, "maximized later", 420, 310, false)

	w.SetMaximized(true)
	wlPump(t, a, "maximized", maxed)
	w.Hide()
	w.Show()
	sessionWlSize(t, w, "shown", 900, 700-decoTitle, true)
	w.SetMaximized(false)
	wlPump(t, a, "restored after Show", normal)
	sessionWlSize(t, w, "restored after Show", 420, 310, false)

	w.SetMaximized(true)
	wlPump(t, a, "maximized", maxed)
	w.Hide()
	w.SetMaximized(false)
	w.SetSize(440, 330)
	w.Show()
	sessionWlSize(t, w, "changed while hidden", 440, 330, false)
}

// A window opens, and comes back with Show, no larger than the compositor's
// configure_bounds, title bar included, but not below its smallest size;
// SetSize may still ask for more.
func TestWaylandConfigureBounds(t *testing.T) {
	newSessionWlFake(t, &sessionWlFake{bounds: [2]int32{800, 600}})
	a := NewApp()
	defer a.Close()
	open := func(o Options) *Window {
		t.Helper()
		w, err := a.NewWindow(o)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	big := open(Options{Width: 2000, Height: 1500})
	sessionWlSize(t, big, "too large", 800, 600-decoTitle, false)
	sessionWlSize(t, open(Options{Width: 300, Height: 1500}), "too high", 300, 600-decoTitle, false)
	sessionWlSize(t, open(Options{Width: 300, Height: 200}), "small", 300, 200, false)
	sessionWlSize(t, open(Options{Width: 2000, Height: 1500, MinWidth: 1000, MinHeight: 700}), "smallest size", 1000, 700, false)
	big.SetSize(1200, 900)
	sessionWlSize(t, big, "SetSize", 1200, 900, false)
	big.be.(*wlWindow).sizeSet = false // as once the user has resized it
	big.Hide()
	big.Show()
	sessionWlSize(t, big, "shown", 800, 600-decoTitle, false)
}

// A window with a SessionName is restored before its first commit, and its
// toplevel is destroyed before its session object, so that KWin stores its
// state. Closing removes nothing from the session.
func TestWaylandSession(t *testing.T) {
	f := newSessionWlFake(t, &sessionWlFake{known: "old", names: map[string]bool{"main": false, "big": true}})
	a := NewApp()
	defer a.Close()
	id, err := a.OpenSession("old")
	if id != "old" || err != nil {
		t.Fatalf("OpenSession: %q, %v", id, err)
	}
	if _, err := a.OpenSession(""); err == nil {
		t.Error("a second session")
	}
	want := func(what string, l ...string) {
		t.Helper()
		a.be.(*wlBackend).conn.Roundtrip()
		if got := f.take(); !slices.Equal(got, l) {
			t.Errorf("%s: %v, want %v", what, got, l)
		}
	}
	want("OpenSession", "session old")
	open := func(o Options) *Window {
		t.Helper()
		w, err := a.NewWindow(o)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	// Stored as a floating window: Maximized is for the first time.
	w := open(Options{Width: 500, Height: 400, Maximized: true, SessionName: "main"})
	want("a known window", "toplevel", "restore main", "commit")
	sessionWlSize(t, w, "a known window", 333, 222-decoTitle, false)
	// A new name is maximized before the first frame.
	n := open(Options{Width: 500, Height: 400, Maximized: true, SessionName: "new"})
	want("a new window", "toplevel", "restore new", "commit", "maximize")
	sessionWlSize(t, n, "a new window", 900, 700-decoTitle, true)
	n.Close()
	want("a closed window", "toplevel destroy", "window session destroy")
	open(Options{}).Close()
	want("a window without a name", "toplevel", "commit", "toplevel destroy")

	for _, name := range []string{"main", "a\x00b", "\xff", strings.Repeat("x", 2000)} {
		if _, err := a.NewWindow(Options{SessionName: name}); err == nil {
			t.Errorf("no error for the name %.10q", name)
		}
	}
	want("refused names")

	// Hidden and shown, it keeps its name; what the app changed in between
	// goes before what was stored.
	w.Hide()
	want("Hide", "toplevel destroy", "window session destroy")
	if _, err := a.NewWindow(Options{SessionName: "main"}); err == nil {
		t.Error("no error for a hidden window's name")
	}
	w.SetSize(350, 250)
	w.Show()
	want("Show", "toplevel", "restore main", "commit")
	sessionWlSize(t, w, "shown", 350, 250, false)
	w.Hide()
	f.mu.Lock()
	f.names["main"] = true
	f.mu.Unlock()
	w.Show()
	want("Show again", "toplevel destroy", "window session destroy", "toplevel", "restore main", "commit", "unmaximize")
	wlPump(t, a, "not maximized", func() bool { return !w.State().Maximized })
	sessionWlSize(t, w, "shown again", 350, 250, false)

	a.Close()
	if l := f.take(); !slices.Equal(l, []string{"toplevel destroy", "window session destroy", "session destroy", "manager destroy"}) {
		t.Errorf("Close: %v", l)
	}
}

// An id that the desktop has forgotten, or could never have given, starts a
// new session.
func TestWaylandSessionNew(t *testing.T) {
	for _, id := range []string{"", "gone", "\xff\xfe", "a\x00b", strings.Repeat("x", 5000)} {
		f := newSessionWlFake(t, &sessionWlFake{known: "old", names: map[string]bool{}})
		a := NewApp()
		got, err := a.OpenSession(id)
		if got != "new-id" || err != nil {
			t.Errorf("%.10q: %q, %v", id, got, err)
		}
		asked := "session "
		if id == "gone" {
			asked += id
		}
		if l := f.take(); !slices.Equal(l, []string{asked}) {
			t.Errorf("%.10q: %v", id, l)
		}
		a.Close()
	}
}

// SessionOwnSize keeps the app's size for a floating window, also when the
// compositor repeats its own, and for one that was maximized once it floats.
func TestWaylandSessionOwnSize(t *testing.T) {
	f := newSessionWlFake(t, &sessionWlFake{known: "old", names: map[string]bool{"main": false, "big": true}})
	a := NewApp()
	defer a.Close()
	if _, err := a.OpenSession("old"); err != nil {
		t.Fatal(err)
	}
	w, err := a.NewWindow(Options{Width: 500, Height: 400, SessionName: "main", SessionOwnSize: true})
	if err != nil {
		t.Fatal(err)
	}
	sessionWlSize(t, w, "restored", 500, 400, false)
	f.configure(f.wlFake, 333, 222, wayland.StateActivated)
	wlPump(t, a, "activated", func() bool { return w.be.(*wlWindow).activated })
	sessionWlSize(t, w, "the stored size again", 500, 400, false)
	f.configure(f.wlFake, 340, 230, wayland.StateActivated)
	wlPump(t, a, "resized", func() bool { return w.width == 340 })
	b, err := a.NewWindow(Options{Width: 500, Height: 400, SessionName: "big", SessionOwnSize: true})
	if err != nil {
		t.Fatal(err)
	}
	sessionWlSize(t, b, "restored maximized", 900, 700-decoTitle, true)
	b.be.(*wlWindow).frame.other = true // its title bar came or went meanwhile
	// KWin has no floating size for such a window and configures the one it
	// had: the app's own goes before that, once.
	f.configure(f.wlFake, 900, 700, wayland.StateActivated)
	wlPump(t, a, "floats", func() bool { return !b.State().Maximized })
	sessionWlSize(t, b, "floats for the first time", 500, 400, false)
	f.configure(f.wlFake, 900, 700, wayland.StateMaximized)
	wlPump(t, a, "maximized again", func() bool { return b.State().Maximized })
	f.configure(f.wlFake, 600, 450+decoTitle, wayland.StateActivated)
	wlPump(t, a, "floats again", func() bool { return !b.State().Maximized })
	sessionWlSize(t, b, "the compositor's size after that", 600, 450, false)
}

// When another client takes the session over, its objects are destroyed and
// windows go on without it.
func TestWaylandSessionReplaced(t *testing.T) {
	f := newSessionWlFake(t, &sessionWlFake{known: "old", names: map[string]bool{"main": false}})
	a := NewApp()
	defer a.Close()
	if _, err := a.OpenSession("old"); err != nil {
		t.Fatal(err)
	}
	w, err := a.NewWindow(Options{SessionName: "main"})
	if err != nil {
		t.Fatal(err)
	}
	b := a.be.(*wlBackend)
	b.conn.Roundtrip()
	f.take()
	f.mu.Lock()
	session := f.session
	f.mu.Unlock()
	f.send(session, 2)
	wlPump(t, a, "session dropped", func() bool { return b.session.open == nil })
	w.Close()
	if _, err := a.NewWindow(Options{SessionName: "main"}); err != nil {
		t.Error(err)
	}
	b.conn.Roundtrip()
	if l := f.take(); !slices.Equal(l, []string{"window session destroy", "session destroy", "toplevel destroy", "toplevel", "commit"}) {
		t.Errorf("requests %v", l)
	}
}

// OpenSession says so when there are no sessions, and doesn't wait for ever.
func TestWaylandSessionNone(t *testing.T) {
	newSessionWlFake(t, &sessionWlFake{})
	a := NewApp()
	if _, err := a.OpenSession(""); !errors.Is(err, errors.ErrUnsupported) || err != ErrNoSessions {
		t.Errorf("without the protocol: %v", err)
	}
	if _, err := a.NewWindow(Options{SessionName: "main"}); err != nil {
		t.Error(err)
	}
	a.Close()

	newSessionWlFake(t, &sessionWlFake{names: map[string]bool{}, mute: true})
	a = NewApp()
	defer a.Close()
	if _, err := a.OpenSession(""); err == nil || errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("a compositor that doesn't answer: %v", err)
	}
	if a.Err() != nil {
		t.Errorf("the app has ended: %v", a.Err())
	}
}
