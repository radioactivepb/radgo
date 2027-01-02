package terminal

import (
	"math"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radlib/text/vt/keys"
	"git.radon.win/radon/radgo/radui/internal/clipwait"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/terminal/keymap"
	"git.radon.win/radon/radgo/radui/window"
)

// reportsMouse reports whether mouse input with mods held goes to the
// program: it asked for the mouse and Shift is not held.
func (v *View) reportsMouse(mods window.Mods) bool {
	return v.rw != nil && !v.exitd && v.c.scr.Modes().Mouse != vt.MouseOff && !mods.Has(window.ModShift)
}

// mouseCell returns the screen cell (0-based column and row) under the
// widget point p, clamped to the screen: the cell whose text is drawn there,
// which is what the program knows. On a line of double width it is the column
// of the screen all the same, as xterm has it.
func (v *View) mouseCell(p widget.PointerEvent) (int, int) {
	c := v.c
	col := int(math.Floor((p.Pos.X - pad) / c.cw))
	row := int(math.Floor((p.Pos.Y - pad) / c.ch))
	col, row = max(0, min(col, c.cols-1)), max(0, min(row, c.rows-1))
	ln := c.scr.LastLine() - int64(c.rows) + 1 + int64(row)
	if l := c.rowLayout(ln, c.scr.AbsLine(ln)); l.order != nil {
		col = l.cell(col/l.wide)*l.wide + col%l.wide
	}
	return col, row
}

// report sends the mouse report r, for the cell under e and the modifiers
// held.
func (v *View) report(e *widget.PointerEvent, r keys.Mouse) {
	m := v.c.scr.Modes()
	if m.Mouse == vt.MouseOff {
		return // the program stopped taking the mouse meanwhile
	}
	if m.Mouse != vt.MousePress {
		r.Mods = keymap.Mods(e.Mods)
	} else if r.Release || r.Motion {
		return // X10 mode: presses only, without modifiers
	}
	r.X, r.Y = v.mouseCell(*e)
	v.lastCell = [2]int{r.X, r.Y}
	s := v.c.mScale
	r.PixelX = int(math.Max(0, e.Pos.X-pad) * s)
	r.PixelY = int(math.Max(0, e.Pos.Y-pad) * s)
	if b := keys.EncodeMouse(r, m.MouseEncoding); b != nil {
		v.Send(b)
	}
}

func mouseButton(b window.Button) (_ keys.MouseButton, ok bool) {
	switch b {
	case window.ButtonLeft:
		return keys.MouseLeft, true
	case window.ButtonMiddle:
		return keys.MouseMiddle, true
	case window.ButtonRight:
		return keys.MouseRight, true
	}
	return 0, false
}

// pointer handles the mouse: reports to a program that asked for them,
// the wheel on the alternate screen as arrow keys, a middle-click paste,
// and otherwise scrolling, selection and links.
func (v *View) pointer(e *widget.PointerEvent) bool {
	m := v.c.scr.Modes()
	if v.mouseHeld || (v.reportsMouse(e.Mods) && !v.c.drag) {
		switch e.Kind {
		case widget.PointerDown:
			b, ok := mouseButton(e.Button)
			if !ok {
				return false
			}
			v.Focus()
			v.input()
			v.mouseHeld, v.mouseBtn = true, b
			v.report(e, keys.Mouse{Button: b})
			return true
		case widget.PointerUp, widget.PointerCancel:
			if !v.mouseHeld {
				return false
			}
			v.report(e, keys.Mouse{Button: v.mouseBtn, Release: true})
			v.mouseHeld = false
			return true
		case widget.PointerMove:
			col, row := v.mouseCell(*e)
			if [2]int{col, row} == v.lastCell {
				return true
			}
			switch {
			case v.mouseHeld && (m.Mouse == vt.MouseDrag || m.Mouse == vt.MouseMotion):
				v.report(e, keys.Mouse{Button: v.mouseBtn, Motion: true})
			case !v.mouseHeld && m.Mouse == vt.MouseMotion:
				v.report(e, keys.Mouse{Button: keys.MouseNone, Motion: true})
			}
			return true
		case widget.PointerScroll:
			n := v.wheelLines(e)
			b := keys.MouseWheelDown
			if n < 0 {
				b, n = keys.MouseWheelUp, -n
			}
			v.input()
			for range n {
				v.report(e, keys.Mouse{Button: b})
			}
			return true
		}
	}
	if e.Kind == widget.PointerScroll && m.AltScreen && m.AltScroll && v.rw != nil && !e.Mods.Has(window.ModShift) {
		n := v.wheelLines(e)
		seq := "\x1b[B"
		if m.AppCursor {
			seq = "\x1bOB"
		}
		if n < 0 {
			n = -n
			seq = seq[:len(seq)-1] + "A"
		}
		for range n {
			v.Send([]byte(seq))
		}
		return true
	}
	if e.Kind == widget.PointerDown && e.Button == window.ButtonMiddle {
		if v.Root() != nil {
			v.Focus()
			clipwait.PasteText(v, true, func(s string) { v.Paste(s) })
		}
		return true
	}
	if v.c.pointer(e) {
		return true
	}
	if e.Kind == widget.PointerScroll {
		return v.c.wheel(e)
	}
	return false
}

// wheelLines is how many lines a wheel event moves, negative for up:
// three a notch, as most terminals do. A touchpad's small steps add up
// until they make a line.
func (v *View) wheelLines(e *widget.PointerEvent) int {
	if !e.Precise {
		v.wheelAcc = 0
		d := e.Scroll.Y * 3
		switch {
		case d > 0:
			return max(1, int(math.Round(d)))
		case d < 0:
			return min(-1, int(math.Round(d)))
		}
		return 0
	}
	v.wheelAcc += e.Scroll.Y / 2
	n := int(v.wheelAcc + math.Copysign(1e-9, v.wheelAcc)) // toward zero
	v.wheelAcc -= float64(n)
	return n
}
