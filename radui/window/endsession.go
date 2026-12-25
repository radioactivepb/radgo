package window

import "time"

// endSessionGrace is how long an app has to end by itself once Windows
// has heard that the session may end (QuitEvent). Windows lists a
// program that takes five seconds as holding up the sign-out, so it is
// less than that. A variable so that tests can shorten it.
var endSessionGrace = 4 * time.Second

// endSessionRound is how long an answer also goes for the app's other
// windows: Windows may ask them too, one right after another, and an app
// asked twice would ask the user twice. Nobody calls a sign-out off and
// starts the next one so soon. A variable for tests.
var endSessionRound = time.Second

// endSessionHost is what endSession needs of the Windows backend.
type endSessionHost interface {
	// deliver queues the QuitEvent and the CloseEvents and lets the app
	// handle them: it returns once the app polls again or has closed.
	// false: the app is not waiting for events, so it got none.
	deliver() bool
	closed() bool // App.Close was called
	showsWindow() bool
	// block gives Windows the reason it shows while the program holds up
	// the end of the session; unblock takes it back.
	block()
	unblock()
	// linger keeps Windows waiting while the app ends: for grace while
	// it polls, and for grace after App.Close, unless the process has
	// ended before that.
	linger(grace time.Duration)
}

// endSession answers WM_QUERYENDSESSION and WM_ENDSESSION. Every
// top-level window of the app gets both, so it remembers what the app
// has been asked. It has no build tag so that it is tested on every
// platform.
type endSession struct {
	busy     bool // inside a call of the host: a message now is a nested one
	asked    bool // the app has had the events
	agreed   bool // and the answer was yes
	lingered bool
	refused  time.Time // when the answer was last no
	handled  time.Time // when a message was last dealt with
}

// query answers WM_QUERYENDSESSION: true lets the session end. critical
// is ENDSESSION_CRITICAL, a forced end.
func (s *endSession) query(h endSessionHost, critical bool) bool {
	// A program can outlive the end it was asked about: an installer's
	// Restart Manager gives up on one that runs on. What it answered then
	// says nothing about this end.
	if !s.busy && !s.handled.IsZero() && time.Since(s.handled) >= endSessionRound {
		*s = endSession{refused: s.refused}
	}
	// Windows allows one second in a forced end, and ends the session
	// whatever the answer: answer at once and ask at WM_ENDSESSION,
	// which has longer.
	if critical || s.busy || s.agreed || h.closed() {
		return true
	}
	if !s.refused.IsZero() && time.Since(s.refused) < endSessionRound {
		return false // another window of the same round
	}
	s.busy = true
	defer func() { s.busy, s.handled = false, time.Now() }()
	h.block() // before the app saves, which may take long
	if !h.deliver() {
		h.unblock()
		return true
	}
	s.asked = true
	if !h.closed() && h.showsWindow() {
		s.refused = time.Now()
		return false // the app stays, to ask the user; so does the reason
	}
	s.agreed = true
	if h.closed() {
		s.linger(h) // else Windows ends the process as soon as it has the answer
	}
	return true
}

// end handles WM_ENDSESSION; ending is its wParam, false when the end of
// the session was called off.
func (s *endSession) end(h endSessionHost, ending bool) {
	if s.busy {
		return
	}
	if !ending {
		*s = endSession{refused: s.refused} // it may come between two windows
		h.unblock()
		return
	}
	s.busy = true
	defer func() { s.busy, s.handled = false, time.Now() }()
	if !s.asked && !h.closed() { // a forced end
		h.block()
		if !h.deliver() {
			return
		}
		s.asked = true
	}
	s.linger(h)
}

func (s *endSession) linger(h endSessionHost) {
	if !s.lingered {
		s.lingered = true
		h.linger(endSessionGrace)
	}
}
