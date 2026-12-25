package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// The press that calls a layer's Dismiss is used up, also for an Overlay
// layer (search results under a field): what is under the pointer gets
// neither the press nor the focus until the next click (#432).
func TestDismissUsesUpPress(t *testing.T) {
	for _, tc := range []struct {
		name    string
		overlay bool
		pops    bool
	}{
		{"layer", false, true},
		{"overlay", true, true},
		{"overlay that stays", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clicks := 0
			field := NewTextField("")
			button := NewButton("Go", func() { clicks++ })
			r, _ := newTestRoot(t, 400, 300, Column(field, button))
			field.Focus()
			dismissed := 0
			l := &Layer{Widget: NewLabel("results"), Pos: gfx.Point{X: 200, Y: 200}, Overlay: tc.overlay}
			l.Dismiss = func() {
				dismissed++
				if tc.pops {
					r.Pop(l)
				}
			}
			r.Push(l)
			r.Layout()
			b := button.WindowRect()
			click(r, b.X+b.W/2, b.Y+b.H/2)
			if dismissed != 1 || clicks != 0 || r.Focus() != Widget(field) {
				t.Fatalf("first click: dismissed %d, button clicks %d, focus %T; want 1, 0, the field", dismissed, clicks, r.Focus())
			}
			click(r, b.X+b.W/2, b.Y+b.H/2)
			wantDismissed, wantClicks := 1, 1
			if !tc.pops {
				wantDismissed, wantClicks = 2, 0
			}
			if dismissed != wantDismissed || clicks != wantClicks {
				t.Errorf("second click: dismissed %d, button clicks %d; want %d, %d", dismissed, clicks, wantDismissed, wantClicks)
			}
		})
	}
}
