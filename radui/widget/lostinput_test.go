package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/internal/lostkey"
	"git.radon.win/radon/radgo/radui/window"
)

// lostKeyLog is a custom widget that lists the key releases it gets and
// whether the window had the keyboard then.
type lostKeyLog struct {
	Button
	ups []bool
}

func (l *lostKeyLog) Event(e Event) bool {
	if k, ok := e.(*KeyEvent); ok && !k.Pressed {
		l.ups = append(l.ups, l.Root().WindowFocused())
	}
	return true
}

// TestLostKeyDoesNotClick: a window that loses the keyboard reports the
// keys down as released. That ends the press of any widget and clicks
// none.
func TestLostKeyDoesNotClick(t *testing.T) {
	// The mark of a real backend can't be set from here: the window
	// package's tests check that it is.
	const lostCode = 999
	was := lostkey.Is
	lostkey.Is = func(ev any) bool {
		k, ok := ev.(window.KeyEvent)
		return ok && !k.Pressed && k.Code == lostCode
	}
	defer func() { lostkey.Is = was }()

	acted := 0
	act := func() { acted++ }
	btn := NewButton("Write to Drive", act)
	chip := NewChip("chip")
	chip.OnClick = act
	img := &docLinkImage{d: &DocView{OnLink: func(any) { act() }}, link: "x"}
	img.SetFocusable(true)
	custom := &lostKeyLog{}
	custom.SetFocusable(true)
	r, _ := newTestRoot(t, 300, 300, Column(btn, chip, img, custom))
	key := func(down bool, code uint32) {
		r.Handle(window.KeyEvent{Key: window.KeySpace, Code: code, Pressed: down})
	}
	for name, w := range map[string]Widget{"button": btn, "chip": chip, "picture link": img} {
		acted = 0
		w.WidgetBase().Focus()
		key(true, 57)
		key(false, lostCode)
		r.Handle(window.FocusEvent{Focused: false})
		if acted != 0 {
			t.Errorf("%s: losing the keyboard clicked it %d times", name, acted)
		}
		r.Handle(window.FocusEvent{Focused: true})
		if !r.WindowFocused() {
			t.Errorf("%s: WindowFocused is false with the focus back", name)
		}
		key(false, 57) // the press is over
		if acted != 0 {
			t.Errorf("%s: a release after the lost one clicked it", name)
		}
		key(true, 57)
		key(false, 57)
		if acted != 1 {
			t.Errorf("%s: %d clicks from a press and its release, want 1", name, acted)
		}
	}
	if btn.keyDown || chip.keyDown || img.keyDown {
		t.Error("a widget still looks pressed")
	}

	custom.Focus()
	key(true, 57)
	key(false, lostCode)
	key(true, 57)
	key(false, 57)
	if len(custom.ups) != 2 || custom.ups[0] || !custom.ups[1] {
		t.Errorf("a custom widget got releases with WindowFocused %v, want false, then true", custom.ups)
	}
}
