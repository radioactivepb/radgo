package terminal

import (
	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/widget/internal/termhook"
)

// A finger swipes a terminal as it does a list: it scrolls the
// scrollback, or goes to a program that takes the wheel.

func init() {
	termhook.Touch = append(termhook.Touch, func(w any) (termhook.TouchTarget, bool) {
		switch t := w.(type) {
		case *Output:
			return touchTarget{c: t.c}, true
		case *View:
			return touchTarget{c: t.c, v: t}, true
		}
		return nil, false
	})
}

// touchTarget is a termhook.TouchTarget over a View or an Output (v nil).
type touchTarget struct {
	c *core
	v *View
}

// Scrolls is termhook.TouchTarget.Scrolls.
func (t touchTarget) Scrolls() bool {
	if t.v != nil && t.v.rw != nil && !t.v.exitd {
		m := t.c.scr.Modes()
		if m.Mouse != vt.MouseOff || m.AltScreen && m.AltScroll {
			return true
		}
	}
	return t.c.bar.Max() > 0
}

// OnBar is termhook.TouchTarget.OnBar.
func (t touchTarget) OnBar(x, y float64) bool { return t.c.bar.Over(x, y) }
