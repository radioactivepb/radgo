//go:build windows

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/internal/lostkey"
)

const wmCancelMode = 0x001F

// TestWinLostInputE2E: when Windows takes the mouse or the keyboard from
// a window in the middle of a press, the app gets the releases, as ones
// that are no click.
func TestWinLostInputE2E(t *testing.T) {
	e := newWinE2E(t)
	h := win32.HWND(e.w.Native())
	at := uintptr(150<<16 | 200)
	var got []Event
	poll := func() {
		got = got[:0]
		for end := time.Now().Add(100 * time.Millisecond); time.Now().Before(end); {
			for ev := range e.a.PollTimeout(20 * time.Millisecond) {
				switch ev.(type) {
				case ButtonEvent, KeyEvent:
					got = append(got, ev)
				}
			}
		}
	}

	e.ui(func() {
		win32.SendMessage(h, win32.WM_LBUTTONDOWN, 1, at)
		win32.SendMessage(h, win32.WM_RBUTTONDOWN, 3, at)
		win32.SendMessage(h, wmCancelMode, 0, 0)
	})
	poll()
	if len(got) != 4 {
		t.Fatalf("mouse: %+v, want two presses and two releases", got)
	}
	for i, btn := range []Button{ButtonLeft, ButtonRight, ButtonRight, ButtonLeft} {
		b, ok := got[i].(ButtonEvent)
		if lost := b.X == lostPos && b.Y == lostPos; !ok || b.Button != btn || b.Pressed != (i < 2) || lost == b.Pressed {
			t.Errorf("mouse event %d is %+v", i, got[i])
		}
	}

	// A press that ends as it should is where it was.
	e.ui(func() {
		win32.SendMessage(h, win32.WM_LBUTTONDOWN, 1, at)
		win32.SendMessage(h, win32.WM_LBUTTONUP, 0, at)
	})
	poll()
	if len(got) != 2 {
		t.Fatalf("a click: %+v", got)
	}
	if b, _ := got[1].(ButtonEvent); b.Pressed || b.X != 200/e.w.Scale() {
		t.Errorf("the release of a click is %+v", got[1])
	}

	const space = 0x39 << 16
	e.ui(func() {
		win32.SendMessage(h, win32.WM_KEYDOWN, win32.VK_SPACE, space|1)
		win32.SendMessage(h, win32.WM_KEYUP, win32.VK_SPACE, 3<<30|space|1)
		win32.SendMessage(h, win32.WM_KEYDOWN, win32.VK_SPACE, space|1)
		win32.SendMessage(h, win32.WM_KILLFOCUS, 0, 0)
	})
	poll()
	if len(got) != 4 {
		t.Fatalf("keys: %+v, want two presses and two releases", got)
	}
	for i, want := range []bool{false, false, false, true} {
		if lostkey.Is(got[i]) != want {
			t.Errorf("key event %d, %+v: made up %v, want %v", i, got[i], !want, want)
		}
	}
}
