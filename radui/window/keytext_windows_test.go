//go:build windows

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Windows puts the text of a key into the message queue, behind all that is
// there already: with a busy app the text of the first key came behind the
// second one, or behind a resize.
func TestWindowsKeyText(t *testing.T) {
	a := NewApp()
	if a.Err() != nil {
		t.Skip(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	poll := func(d time.Duration) (evs []Event) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			for e := range a.PollTimeout(10 * time.Millisecond) {
				evs = append(evs, e)
			}
		}
		return evs
	}
	poll(200 * time.Millisecond)
	h := w.be.(winWin).ww.hwnd
	post := func(msg uint32, wp, lp uintptr) {
		if err := win32.PostMessage(h, msg, wp, lp); err != nil {
			t.Fatal(err)
		}
	}
	const again, up = 1 << 30, 1<<30 | 1<<31
	key := func(vk, scan, flags uintptr) {
		msg := uint32(win32.WM_KEYDOWN)
		if flags == up {
			msg = win32.WM_KEYUP
		}
		post(msg, vk, 1|scan<<16|flags)
	}
	for i := range 10 {
		key('1', 0x02, 0)
		post(win32.WM_MOUSEMOVE, 0, uintptr(20+i)|30<<16)
		key('1', 0x02, again)
		key('2', 0x03, 0)
		a.Post(betweenEvent{})
		key('1', 0x02, up)
		key('2', 0x03, up)
		key(win32.VK_RETURN, 0x1c, 0)
		key(win32.VK_RETURN, 0x1c, up)
		key('3', 0x04, 0)
		key('3', 0x04, up)
	}
	// From another thread, a new size is a message that Windows sends.
	done := make(chan bool)
	go func() {
		defer close(done)
		for i := range 20 {
			win32.SetWindowPos(h, 0, 0, 0, int32(400+i), 300, win32.SWP_NOMOVE|win32.SWP_NOZORDER|win32.SWP_NOACTIVATE)
		}
	}()
	evs := poll(300 * time.Millisecond)
	// The size messages are answered only while the app polls.
	for open := true; open; {
		select {
		case <-done:
			open = false
		default:
			evs = append(evs, poll(10*time.Millisecond)...)
		}
	}
	want := ""
	for range 10 {
		want += "1123"
	}
	checkKeyText(t, evs, want, 20)

	// Text of no key, as another program may send it.
	post(win32.WM_CHAR, 'x', 0)
	evs = poll(100 * time.Millisecond)
	if len(evs) != 1 || evs[0] != (TextEvent{w, "x"}) {
		t.Errorf("a character of no key gave %v", evs)
	}
}
