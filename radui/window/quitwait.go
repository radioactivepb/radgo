package window

import "time"

// quitGrace is how long an app that shows no window has to end after
// macOS asked it to quit, before the Cocoa backend ends the process
// itself (QuitEvent). A variable so that tests can shorten it.
var quitGrace = 10 * time.Second

// quitWait watches a QuitEvent that did not come from the app menu. An
// app that still shows a window has answered: it stays open, or asks the
// user. One that shows none, written before these quits reached it, may
// have ignored the event (and hidden its windows to its tray icon on
// their CloseEvents), and would hold up every log out. It has no build
// tag so that it is tested on every platform.
type quitWait struct {
	asked bool      // a QuitEvent is queued or was handed to the app
	since time.Time // when the app polled again after it; zero before
}

// ask notes a QuitEvent. While an earlier one waits it changes nothing,
// so a second ask does not restart the time.
func (q *quitWait) ask() { q.asked = true }

// polled notes that the app polls at now, and reports whether the grace
// time starts with it. It starts here and not with the event, so that
// an app that takes long to save while it handles the event is not ended
// when it comes back.
func (q *quitWait) polled(now time.Time) bool {
	if !q.asked || !q.since.IsZero() {
		return false
	}
	q.since = now
	return true
}

// opened ends the wait: an app that opens a window, such as one that
// asks the user, has answered.
func (q *quitWait) opened() { *q = quitWait{} }

// over reports, once, that the grace time has passed and the app is to
// be ended. An app that shows a window then is left alone.
func (q *quitWait) over(now time.Time, showsWindow bool) bool {
	if q.since.IsZero() || now.Sub(q.since) < quitGrace {
		return false
	}
	*q = quitWait{}
	return !showsWindow
}
