package window

import (
	"errors"
	"testing"
)

func clipEvents(a *App) (evs []ClipboardEvent) {
	for e := range a.PollTimeout(0) {
		if c, ok := e.(ClipboardEvent); ok {
			evs = append(evs, c)
		}
	}
	return evs
}

// On a backend that has the data at hand, the answer still comes as an
// event, and not for a read that was cancelled or whose window closed.
func TestRequestClipboardAtOnce(t *testing.T) {
	a := &App{be: &textClipBackend{text: "hi", has: true}}
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	id := w.RequestClipboard(ClipboardRequest{Types: []string{MimePNG, MimeText}})
	none := w.RequestClipboard(ClipboardRequest{Primary: true})
	w.CancelClipboard(w.RequestClipboard(ClipboardRequest{}))
	evs := clipEvents(a)
	if len(evs) != 2 {
		t.Fatalf("events %+v", evs)
	}
	if e := evs[0]; e.ID != id || e.Window != w || e.Err != nil || e.Type != MimeText || string(e.Data) != "hi" {
		t.Errorf("answer %+v", e)
	}
	if e := evs[1]; e.ID != none || !e.Primary || !errors.Is(e.Err, ErrNoClipboardData) || e.Data != nil || e.Type != "" {
		t.Errorf("no answer %+v", e)
	}
	w.CancelClipboard(id) // answered: nothing to do

	w2, _ := a.NewWindow(Options{})
	w2.RequestClipboard(ClipboardRequest{})
	w2.CancelClipboard(w.RequestClipboard(ClipboardRequest{})) // not its own
	w2.Close()
	if evs := clipEvents(a); len(evs) != 1 || evs[0].Window != w {
		t.Errorf("after a window closed: %+v", evs)
	}
	if len(a.clipReads) != 0 {
		t.Errorf("%d reads left", len(a.clipReads))
	}
	a.Post(ClipboardEvent{Window: w, ID: 99}) // the app's own
	if evs := clipEvents(a); len(evs) != 1 {
		t.Errorf("a posted event did not arrive: %+v", evs)
	}
}
