package window

import (
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// pressCG presses and releases a key as the system would: the event is
// made by CoreGraphics, which fills in what the layout says it types (a
// dead key types nothing), and posted to this process. An NSEvent of the
// test's own making carries the characters the test gives it instead.
func pressCG(t *testing.T, code uint16, flags uint64) {
	call := func(name string, args ...uintptr) uintptr {
		f := new(ffi.Frame)
		for _, a := range args {
			f.Int(a)
		}
		if err := f.Call(darwin.Func(name)); err != nil {
			t.Fatal(err)
		}
		return f.R0
	}
	for _, down := range []uintptr{1, 0} {
		ev := call("CGEventCreateKeyboardEvent", 0, uintptr(code), down)
		call("CGEventSetFlags", ev, uintptr(flags))
		call("CGEventPostToPid", uintptr(os.Getpid()), ev)
		call("CFRelease", ev)
	}
}

// typed is the text the events put into a field.
func typed(evs []Event) (text, preedit string) {
	for _, e := range evs {
		switch e := e.(type) {
		case TextEvent:
			text += e.Text
		case IMEEvent:
			text += e.Commit
			preedit = e.Preedit
		}
	}
	return text, preedit
}

// With SetOptionAsAlt, Option+E is the key E with ModAlt, not the start
// of a dead key; without it, Option+E and E still type é. A US layout is
// assumed for what Option+E does without the setting.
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
		const codeE, codeEsc, left, right = 14, 53, deviceLeftOption, deviceRightOption
		press := func(code uint16, flags uint64) []Event {
			pressCG(t, code, flags)
			return pump(a, 300*time.Millisecond)
		}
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
			{"auto", OptionAsAltAuto, left, usLayoutID(layout)},
		} {
			if !w.SetOptionAsAlt(c.set) {
				t.Fatal("SetOptionAsAlt = false")
			}
			evs := press(codeE, uint64(darwin.FlagOption)|c.side)
			k, ok := find[KeyEvent](evs)
			text, preedit := typed(evs)
			if !c.alt && !usLayoutID(layout) {
				press(codeEsc, 0)
				continue
			}
			if !c.alt {
				// The dead key, and then é.
				then := press(codeE, 0)
				after, _ := typed(then)
				t.Logf("%s: Option+E gives preedit %q text %q, then E gives %q", c.name, preedit, text, after)
				if preedit != "´" || text != "" || after != "é" {
					t.Errorf("%s: events %+v then %+v, want the dead key and é", c.name, evs, then)
				}
				continue
			}
			t.Logf("%s: Option+E gives %+v", c.name, evs)
			if !ok || k.Key != KeyE || k.Mods&ModAlt == 0 || k.Layout.Typed != 'e' || k.Layout.Consumed&ModAlt != 0 || text != "" || preedit != "" {
				t.Errorf("%s: events %+v, want E with Alt alone", c.name, evs)
			}
			// No dead key was left behind for the next press.
			if after, _ := typed(press(codeE, 0)); after != "e" {
				t.Errorf("%s: E after Alt+E types %q", c.name, after)
			}
		}
	})
}
