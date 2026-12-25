package window

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeSession is endSessionHost with an app that does react when it is
// given the events.
type fakeSession struct {
	calls       []string
	busy        bool // the app is not waiting
	gone, shows bool
	react       func(*fakeSession)
}

func (f *fakeSession) deliver() bool {
	if f.busy || f.gone {
		return false
	}
	f.calls = append(f.calls, "deliver")
	if f.react != nil {
		f.react(f)
	}
	return true
}
func (f *fakeSession) closed() bool      { return f.gone }
func (f *fakeSession) showsWindow() bool { return f.shows && !f.gone }
func (f *fakeSession) block()            { f.calls = append(f.calls, "block") }
func (f *fakeSession) unblock()          { f.calls = append(f.calls, "unblock") }
func (f *fakeSession) linger(time.Duration) {
	f.calls = append(f.calls, "linger")
}

func (f *fakeSession) took(t *testing.T, want string) {
	t.Helper()
	if got := strings.Join(f.calls, " "); got != want {
		t.Errorf("calls: %q, want %q", got, want)
	}
	f.calls = nil
}

func TestEndSession(t *testing.T) {
	closeWindows := func(f *fakeSession) { f.shows = false }
	closeApp := func(f *fakeSession) { f.gone = true }
	for _, tc := range []struct {
		name     string
		react    func(*fakeSession)
		busy     bool
		critical bool
		answer   bool
		query    string // calls of WM_QUERYENDSESSION
		end      string // and of WM_ENDSESSION TRUE after it
	}{
		{name: "app closes its windows", react: closeWindows, answer: true, query: "block deliver", end: "linger"},
		{name: "app quits", react: closeApp, answer: true, query: "block deliver linger"},
		{name: "app keeps a window to ask", answer: false, query: "block deliver", end: "linger"},
		{name: "app is not polling", busy: true, answer: true, query: "block unblock", end: "block"},
		// A forced end: yes at once, the events at WM_ENDSESSION.
		{name: "forced", react: closeWindows, critical: true, answer: true, query: "", end: "block deliver linger"},
		{name: "forced, app quits", react: closeApp, critical: true, answer: true, query: "", end: "block deliver linger"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeSession{shows: true, react: tc.react, busy: tc.busy}
			var s endSession
			if got := s.query(f, tc.critical); got != tc.answer {
				t.Errorf("answer %v, want %v", got, tc.answer)
			}
			f.took(t, tc.query)
			s.end(f, true)
			f.took(t, tc.end)
		})
	}
}

// Every top-level window gets both messages; the app is asked once.
func TestEndSessionManyWindows(t *testing.T) {
	f := &fakeSession{}
	var s endSession
	for range 3 {
		if !s.query(f, false) {
			t.Fatal("answered no with no window shown")
		}
	}
	f.took(t, "block deliver")
	for range 3 {
		s.end(f, true)
	}
	f.took(t, "linger")
}

// A sign-out that is called off leaves the app as before it: the next
// one asks again.
func TestEndSessionCalledOff(t *testing.T) {
	noRound(t) // each query here stands for a sign-out of its own
	for _, shows := range []bool{false, true} {
		f := &fakeSession{shows: shows}
		var s endSession
		s.query(f, false)
		s.end(f, false)
		f.took(t, "block deliver unblock")
		if s.query(f, false) == shows {
			t.Errorf("shows %v: second answer %v", shows, shows)
		}
		f.took(t, "block deliver")
	}
	// An answer of no is not kept either, should Windows ask again
	// without saying that the first end was called off.
	f := &fakeSession{shows: true}
	var s endSession
	s.query(f, false)
	f.shows = false
	if !s.query(f, false) {
		t.Error("still no after the window closed")
	}
	f.took(t, "block deliver block deliver")
}

// noRound makes every query one of a new round.
func noRound(t *testing.T) {
	old := endSessionRound
	endSessionRound = 0
	t.Cleanup(func() { endSessionRound = old })
}

// The app's other windows are told no as well, without the app being
// asked again, also when the end is called off between two of them.
func TestEndSessionRefusedOnce(t *testing.T) {
	f := &fakeSession{shows: true}
	var s endSession
	for i := range 3 {
		if s.query(f, false) {
			t.Errorf("query %d answered yes", i)
		}
		if i == 1 {
			s.end(f, false)
		}
	}
	f.took(t, "block deliver unblock")
}

// A message that comes while the app handles the events (a nested one)
// is answered without asking again.
func TestEndSessionNested(t *testing.T) {
	var s endSession
	f := &fakeSession{shows: true}
	f.react = func(f *fakeSession) {
		if !s.query(f, false) {
			t.Error("nested query answered no")
		}
		s.end(f, true)
		s.end(f, false)
	}
	if s.query(f, false) {
		t.Error("answered yes with a window shown")
	}
	f.took(t, "block deliver")
}

// threadSession is an endSessionHost on a uiThread, as winEndHost is.
type threadSession struct {
	fakeSession
	ui     *uiThread
	queued []string // events for the app, as App.queue
}

func (f *threadSession) deliver() bool {
	if !f.ui.waiting {
		return false
	}
	f.queued = append(f.queued, "quit", "close")
	return f.ui.yield()
}

// TestEndSessionUIThread: the answer is given after the app has handled
// the events and polls again, or has closed, with the message handled on
// the UI thread inside the app's wait.
func TestEndSessionUIThread(t *testing.T) {
	for _, tc := range []struct {
		name   string
		react  string // of the app to "close": "", "window" or "app"
		answer bool
	}{
		{"ignored", "", false},
		{"closes its window", "window", true},
		{"quits", "app", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ui := newUIThread()
			f := &threadSession{ui: ui}
			f.shows = true
			var s endSession
			answers := make(chan bool, 1)
			var got []string
			sent := false
			ui.pump = func() error {
				if !sent { // the message, dispatched by the first wait
					sent = true
					answers <- s.query(f, false)
				}
				return nil
			}
			ui.waitEvents(-1)
			ui.call(func() { got, f.queued = f.queued, nil })
			if len(answers) != 0 {
				t.Fatal("answered before the app had the events")
			}
			if !slices.Equal(got, []string{"quit", "close"}) {
				t.Fatalf("events %v", got)
			}
			switch tc.react {
			case "window":
				ui.call(func() { f.shows = false })
			case "app":
				ui.stop(func() { f.gone = true })
			}
			ui.waitEvents(0) // the next poll; nothing after stop
			// After stop the UI thread answers while the app runs on.
			select {
			case got := <-answers:
				if got != tc.answer {
					t.Errorf("answer %v, want %v", got, tc.answer)
				}
			case <-time.After(5 * time.Second):
				t.Error("no answer")
			}
			ui.stop(func() {})
		})
	}
}

// A program can outlive the end it agreed to: an installer's Restart
// Manager gives up on one that runs on without a window, and no message
// says so. The next end of the session asks it again.
func TestEndSessionOutlived(t *testing.T) {
	for _, tc := range []struct {
		name     string
		end      bool // WM_ENDSESSION TRUE came the first time
		critical bool // the second end is a forced one
		query    string
		after    string // calls of the second WM_ENDSESSION
	}{
		{"ended", true, false, "block deliver", "linger"},
		{"ended, then forced", true, true, "", "block deliver linger"},
		{"never heard", false, false, "block deliver", "linger"},
		{"never heard, then forced", false, true, "", "block deliver linger"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			noRound(t)
			f := &fakeSession{}
			var s endSession
			s.query(f, false)
			if tc.end {
				s.end(f, true)
			}
			f.calls = nil
			// Now it has a window with unsaved work.
			f.shows = true
			if got := s.query(f, tc.critical); got != tc.critical {
				t.Errorf("second answer %v, want %v", got, tc.critical)
			}
			f.took(t, tc.query)
			s.end(f, true)
			f.took(t, tc.after)
		})
	}
}
