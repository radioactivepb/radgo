package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// With SetOptionAsAlt, Option+E is the key E with ModAlt, not the start
// of a dead key. The events are posted, so no real keyboard is needed; a
// US layout is assumed for what Option+E does without the setting.
func TestCocoaOptionAsAltE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "option as alt", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		w.Framebuffer().Clear(gfx.RGBA(255, 255, 255, 255))
		w.Present()
		pump(a, 300*time.Millisecond)
		if !w.Focused() {
			t.Skip("the window did not get the keyboard")
		}
		layout := tisLayoutID()
		t.Logf("keyboard layout %q, US %v", layout, usLayoutID(layout))
		if layout == "" {
			t.Error("the keyboard layout's ID cannot be read")
		}
		w.EnableTextInput(TextInputSpec{CaretW: 1, CaretH: 16, Terminal: true})
		num := int(w.be.(*cocoaWindow).win.SendUint("windowNumber"))

		const codeE, left, right = 14, deviceLeftOption, deviceRightOption
		for _, c := range []struct {
			name string
			set  OptionAsAlt
			side uint64
			alt  bool
		}{
			{"none", OptionAsAltNone, left, false},
			{"both", OptionAsAltBoth, left, true},
			{"left, left held", OptionAsAltLeft, left, true},
			{"left, right held", OptionAsAltLeft, right, false},
			{"right, right held", OptionAsAltRight, right, true},
			{"right, no side bits", OptionAsAltRight, 0, false},
			{"auto", OptionAsAltAuto, left, usLayoutID(layout)},
		} {
			if !w.SetOptionAsAlt(c.set) {
				t.Fatal("SetOptionAsAlt = false")
			}
			flags := uint64(darwin.FlagOption) | c.side
			postKey(num, true, codeE, flags, "´")
			postKey(num, false, codeE, flags, "´")
			evs := pump(a, 200*time.Millisecond)
			k, _ := find[KeyEvent](evs)
			_, typed := find[TextEvent](evs)
			im, composing := find[IMEEvent](evs)
			switch {
			case c.alt:
				if k.Key != KeyE || k.Mods&ModAlt == 0 || k.Layout.Typed != 'e' || k.Layout.Consumed&ModAlt != 0 || typed || composing {
					t.Errorf("%s: events %+v, want E with Alt alone", c.name, evs)
				}
			case usLayoutID(layout):
				if !composing || im.Preedit != "´" {
					t.Errorf("%s: events %+v, want the dead key", c.name, evs)
				}
				// End the composition before the next press.
				postKey(num, true, 53, 0, "\x1b")
				postKey(num, false, 53, 0, "\x1b")
				pump(a, 200*time.Millisecond)
			}
		}
	})
}
