package window

import "git.radon.win/radon/radgo/radui/internal/clipwait"

func init() {
	clipwait.AtHand = func(w any) (any, bool) {
		if w, ok := w.(*Window); ok {
			if e, ok := w.app.takeClipAnswer(w); ok {
				return e, true
			}
		}
		return nil, false
	}
}

// takeClipAnswer takes the answer to the newest RequestClipboard, if it
// was w's, back out of the queue, where that call has just put it when
// the data was at hand.
func (a *App) takeClipAnswer(w *Window) (ClipboardEvent, bool) {
	n := len(a.queue) - 1
	if n < 0 {
		return ClipboardEvent{}, false
	}
	e, ok := a.queue[n].(ClipboardEvent)
	if !ok || e.read == nil || e.ID != a.clipID || e.Window != w {
		return ClipboardEvent{}, false
	}
	a.queue[n] = nil
	a.queue = a.queue[:n]
	a.pushed--
	return e, a.clipAnswered(e)
}
