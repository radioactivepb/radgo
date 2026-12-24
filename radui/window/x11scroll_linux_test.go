//go:build linux

package window

import (
	"encoding/binary"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
	"git.radon.win/radon/radgo/internal/x11/x11test"
)

// x11ScrollEvent is an XI2 motion event of source on win at server time
// at, with one valuator.
func x11ScrollEvent(t *testing.T, win uint32, source uint16, at uint32, valuator int, value int32) x11.DeviceEvent {
	t.Helper()
	le := binary.LittleEndian
	ev := make([]byte, 92)
	ev[0] = x11.GenericEvent
	le.PutUint16(ev[8:], x11.XIMotion)
	le.PutUint16(ev[10:], 2) // the master pointer
	le.PutUint32(ev[12:], at)
	le.PutUint32(ev[24:], win)
	le.PutUint32(ev[40:], 10<<16) // at (10, 20)
	le.PutUint32(ev[44:], 20<<16)
	le.PutUint16(ev[50:], 1) // one unit of valuator mask
	le.PutUint16(ev[52:], source)
	ev[80] = 1 << valuator
	le.PutUint32(ev[84:], uint32(value))
	de, err := x11.DecodeDeviceEvent(ev)
	if err != nil {
		t.Fatal(err)
	}
	return de
}

// TestX11FakeScrollEnd: a scroll valuator without a change ends the
// scroll that its device made, once, and ScrollEvent.Time is the
// server's (#282). The events are made here: the fake server has no
// XInput.
func TestX11FakeScrollEnd(t *testing.T) {
	_, a, b := x11Fake(t, x11test.Options{})
	w, ww := x11FakeWindow(t, a)
	_, other := x11FakeWindow(t, a)
	b.scroll.SetDevice(2, x11.DeviceClasses{
		Valuators: []x11.Valuator{{Number: 2}},
		Scroll:    []x11.ScrollClass{{Number: 2, Type: x11.XIScrollVertical, Increment: 10}},
	})
	for range a.PollTimeout(20 * time.Millisecond) {
	}
	send := func(to *x11Window, source uint16, at uint32, value int32) {
		de := x11ScrollEvent(t, to.id, source, at, 2, value)
		b.xiPointer(to, &de)
	}
	scrolls := func() []ScrollEvent {
		var got []ScrollEvent
		for e := range a.PollTimeout(20 * time.Millisecond) {
			if se, ok := e.(ScrollEvent); ok {
				got = append(got, se)
			}
		}
		return got
	}

	send(ww, 9, 1000, 5) // half a notch from the queried value
	send(ww, 8, 1010, 5) // another device, which scrolled nothing
	send(ww, 9, 1016, 8)
	send(ww, 9, 1050, 8)
	send(ww, 9, 1060, 8) // no second end
	got := scrolls()
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
	if e := got[1]; e.DY != 0.3 || !e.Precise || e.End || e.Time-got[0].Time != 16*time.Millisecond {
		t.Errorf("scroll: %+v", e)
	}
	if e := got[2]; !e.End || e.Momentum || !e.Precise || e.DX != 0 || e.DY != 0 || e.Window != w ||
		e.X != 10 || e.Y != 20 || e.Time-got[0].Time != 50*time.Millisecond {
		t.Errorf("end: %+v", e)
	}

	// The stop over another of the app's windows ends the scroll in the
	// window that had it.
	send(ww, 9, 2000, 18)
	send(other, 9, 2010, 18)
	if got := scrolls(); len(got) != 2 || !got[1].End || got[1].Window != w {
		t.Errorf("over another window: %+v", got)
	}
}
