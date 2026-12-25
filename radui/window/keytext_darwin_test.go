//go:build darwin

package window

import (
	"testing"
	"time"
)

// Without and with a text field, whose keys the input method sees first.
func TestCocoaKeyTextE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "radui e2e key text", Width: 320, Height: 240})
		if err != nil {
			t.Error(err)
			return
		}
		pump(a, 300*time.Millisecond)
		num := int(w.be.(*cocoaWindow).win.SendUint("windowNumber"))
		if !w.Focused() {
			t.Error("the window did not get the keyboard")
			return
		}
		for _, field := range []bool{false, true} {
			if field {
				w.EnableTextInput(TextInputSpec{CaretH: 16})
				pump(a, 100*time.Millisecond)
			}
			for i := range 10 {
				postKey(num, true, 0x12, 0, "1")
				a.Post(betweenEvent{})
				postKey(num, true, 0x13, 0, "2")
				postMouse(num, evMouseMoved, float64(100+i), 100)
				postKey(num, false, 0x12, 0, "1")
				postKey(num, false, 0x13, 0, "2")
				w.SetSize(330+i, 240)
				postKey(num, true, 0x7e, 0, "\uf700") // the up arrow
				postKey(num, false, 0x7e, 0, "\uf700")
			}
			checkKeyText(t, pump(a, 500*time.Millisecond), "12121212121212121212", 10)
		}
	})
}
