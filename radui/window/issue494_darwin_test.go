//go:build darwin

package window

import (
	"testing"
	"time"
)

// TestCocoaEisuKanaE2E: with Japanese (Romaji) selected, Eisu commits the
// word being composed and switches to Latin letters, and Kana switches
// back (#494). It selects input sources system-wide and puts the user's
// one back when it ends. The keys are made by CoreGraphics (pressCG): an
// input method may not compose with NSEvents that a test makes itself.
func TestCocoaEisuKanaE2E(t *testing.T) {
	needE2E(t)
	skip := ""
	onMain(func() { skip = eisuKana(t) })
	if skip != "" {
		t.Skip(skip)
	}
}

func eisuKana(t *testing.T) (skip string) {
	const eisu, kana = 102, 104
	a := NewApp()
	if a.Err() != nil {
		t.Error(a.Err())
		return ""
	}
	defer a.Close()
	orig := tisCurrentID()
	if orig == "" {
		t.Error("the selected input source can't be read")
		return ""
	}
	w, err := a.NewWindow(Options{Title: "eisu and kana", Width: 300, Height: 200})
	if err != nil {
		t.Error(err)
		return ""
	}
	pump(a, 300*time.Millisecond)
	if !w.Focused() {
		return "the window did not become key: another app keeps the keyboard, or the session is locked"
	}
	cw := w.be.(*cocoaWindow)
	w.EnableTextInput(TextInputSpec{CaretX: 10, CaretY: 20, CaretW: 1, CaretH: 16})
	pump(a, 100*time.Millisecond)

	src := cocoaSources{cw}
	defer func() { // runs before a.Close
		w.DisableTextInput() // drops a composition a failure left behind
		src.selectSource(orig)
		pump(a, 300*time.Millisecond)
		if got := tisCurrentID(); got != orig {
			t.Errorf("input source left at %s, was %s", got, orig)
		}
	}()
	ja := ""
	for _, id := range []string{
		"com.apple.inputmethod.Kotoeri.RomajiTyping.Japanese",
		"com.apple.inputmethod.Kotoeri.Japanese",
	} {
		if tisSelect(id) {
			ja = id
			break
		}
	}
	if ja == "" {
		return "no Japanese Romaji input source is enabled: add \"Japanese - Romaji\" in System Settings, Keyboard, Text Input, Edit, +"
	}
	src.selectSource(ja)
	pump(a, time.Second) // the input method may only now start
	if got := tisCurrentID(); got != ja {
		t.Errorf("selected %s, got %s", ja, got)
		return ""
	}

	tap := func(code uint16) []Event {
		pressCG(t, code, 0)
		return pump(a, 300*time.Millisecond)
	}
	// compose types keys and returns the preedit they leave.
	compose := func(codes ...uint16) (preedit string) {
		text := ""
		for _, code := range codes {
			evs := tap(code)
			for _, e := range findAll[IMEEvent](evs) {
				preedit = e.Preedit
			}
			for _, e := range findAll[TextEvent](evs) {
				text += e.Text
			}
		}
		if text != "" {
			t.Logf("key codes %v typed %q past the input method", codes, text)
		}
		return preedit
	}
	// An input method that was not running yet takes a moment.
	ready := false
	for range 10 {
		if ready = compose(0) != ""; ready {
			tap(53) // Escape drops it
			break
		}
		pump(a, 500*time.Millisecond)
	}
	if !ready {
		t.Errorf("%s composes nothing", ja)
		return ""
	}
	// commits checks that Eisu committed preedit and left Japanese.
	commits := func(preedit string) {
		evs := tap(eisu)
		commit, left := "", preedit
		for _, e := range findAll[IMEEvent](evs) {
			commit, left = commit+e.Commit, e.Preedit
		}
		if commit != preedit || left != "" {
			t.Errorf("Eisu while composing %q: commit %q, preedit %q (events %v)", preedit, commit, left, evs)
		}
		if len(findAll[KeyEvent](evs))+len(findAll[TextEvent](evs)) != 0 {
			t.Errorf("Eisu while composing also sent %v", evs)
		}
		if got := tisCurrentID(); got == ja {
			t.Errorf("after Eisu the input source is still %s", got)
		} else {
			t.Logf("after Eisu: %s", got)
		}
	}
	// plainKey checks the events of Eisu or Kana with nothing composed.
	plainKey := func(code uint16, evs []Event) {
		keys := findAll[KeyEvent](evs)
		if len(keys) != 2 || !keys[0].Pressed || keys[1].Pressed {
			t.Errorf("key code %d: %d KeyEvents, want a press and a release (events %v)", code, len(keys), evs)
		}
		for _, k := range keys {
			if k.Key != KeyUnknown || k.Code != uint32(code) {
				t.Errorf("key code %d: KeyEvent %+v", code, k)
			}
		}
		if len(findAll[TextEvent](evs))+len(findAll[IMEEvent](evs)) != 0 {
			t.Errorf("key code %d with nothing composed sent %v", code, evs)
		}
	}

	word := compose(45, 34, 4, 31, 45, 5, 31)
	if word == "" || word == "nihongo" {
		t.Errorf("typing nihongo composed %q", word)
		return ""
	}
	commits(word)
	typed := ""
	for _, code := range []uint16{0, 11, 8} {
		evs := tap(code)
		if e, ok := find[IMEEvent](evs); ok {
			t.Errorf("after Eisu, typing still composes: %+v", e)
		}
		for _, e := range findAll[TextEvent](evs) {
			typed += e.Text
		}
	}
	if typed != "abc" {
		t.Errorf("after Eisu typed %q, want abc", typed)
	}

	plainKey(kana, tap(kana))
	if got := tisCurrentID(); got != ja {
		t.Errorf("after Kana the input source is %s, want %s", got, ja)
	}
	if again := compose(0); again != "あ" {
		t.Errorf("after Kana, a composed %q, want あ", again)
	} else {
		commits(again)
		plainKey(eisu, tap(eisu))
	}
	return ""
}
