package x11

import "testing"

// #206: server time is a 32-bit millisecond counter that wraps every 49.7 days.
// A selection taken shortly before the wrap must still be served, and
// still be cleared, after it.
func TestSelectionTimeWrap(t *testing.T) {
	f, s := newSelServer(t)
	f.set(func() { f.time = 0xffffff00 }) // 256 ms before the wrap
	if err := s.Set(false, "hello"); err != nil {
		t.Fatal(err)
	}
	if s.own[0].time < 0xffffff00 {
		t.Fatalf("own time %#x", s.own[0].time)
	}
	clip := f.A("CLIPBOARD")
	f.requests(t, s)
	const requestor, prop = 0x600001, 0x77
	// A paste 1 s later: the requestor's time stamp is past the wrap.
	ev := event(EvSelectionRequest, 0, 0x2e8, s.win, requestor, clip, f.A("UTF8_STRING"), prop)
	s.Handle(ev)
	var notify []byte
	for _, r := range f.requests(t, s) {
		if r[0] == opSendEvent {
			notify = r[12:]
		}
	}
	if notify == nil {
		t.Fatal("no SelectionNotify")
	}
	if got := DecodeSelectionNotify(notify).Property; got != prop {
		t.Errorf("paste after the time wrap refused: SelectionNotify property %#x, want %#x", got, prop)
	}
	// Another client takes the clipboard after the wrap: SelectionClear.
	s.Handle(event(EvSelectionClear, 0, 0x400, s.win, clip))
	if _, ok := s.Owned(false); ok {
		t.Errorf("SelectionClear after the time wrap ignored: still Owned, Get keeps returning the old text")
	}
}
