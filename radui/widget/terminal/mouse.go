package terminal

import (
	"math"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radlib/text/vt/keys"
	"git.radon.win/radon/radgo/radui/internal/clipwait"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// reportsMouse reports whether mouse input with mods held goes to the
// program: it asked for the mouse and Shift is not held.
func (v *View) reportsMouse(mods window.Mods) bool {
	return v.rw != nil && !v.exitd && v.c.scr.Modes().Mouse != vt.MouseOff && !mods.Has(window.ModShift)
}

// mouseCell returns the screen cell (0-based column and row) under the
// widget point p, clamped to the screen.
func (v *View) mouseCell(p widget.PointerEvent) (int, int) {
	c := v.c
	col := int(math.Floor((p.Pos.X - pad) / c.cw))
	row := int(math.Floor((p.Pos.Y - pad) / c.ch))
	return max(0, min(col, c.cols-1)), max(0, min(row, c.rows-1))
}

// mouseMods are the modifier bits of a report.
func mouseMods(m window.Mods) int {
	b := 0
	if m.Has(window.ModShift) {
		b |= keys.MouseShift
	}
	if m.Has(window.ModAlt) {
		b |= keys.MouseAlt
	}
	if m.Has(window.ModCtrl) {
		b |= keys.MouseCtrl
	}
	return b
}

// report sends one mouse report for the cell under e.
func (v *View) report(e *widget.PointerEvent, code int, press bool) {
	m := v.c.scr.Modes()
	if m.Mouse == vt.MouseOff {
		return // the program stopped taking the mouse meanwhile
	}
	if m.Mouse == vt.MousePress {
		if !press || code&keys.MouseMotion != 0 {
			return // X10 mode: presses only, without modifiers
		}
		code &^= keys.MouseShift | keys.MouseAlt | keys.MouseCtrl
	}
	col, row := v.mouseCell(*e)
	f := keys.MouseFormat(m.MouseEncoding)
	x, y := col, row
	if f == keys.FormatSGRPixels {
		s := v.c.mScale
		x = int(math.Max(0, e.Pos.X-pad) * s)
		y = int(math.Max(0, e.Pos.Y-pad) * s)
	}
	if b := keys.EncodeMouseAs(f, code, x, y, press); b != nil {
		v.Send(b)
	}
	v.lastCell = [2]int{col, row}
}

func mouseButton(b window.Button) int {
	switch b {
	case window.ButtonLeft:
		return keys.MouseLeft
	case window.ButtonMiddle:
		return keys.MouseMiddle
	case window.ButtonRight:
		return keys.MouseRight
	}
	return -1
}

// pointer handles the mouse: reports to a program that asked for them,
// the wheel on the alternate screen as arrow keys, a middle-click paste,
// and otherwise scrolling, selection and links.
func (v *View) pointer(e *widget.PointerEvent) bool {
	m := v.c.scr.Modes()
	if v.mouseBtn >= 0 || (v.reportsMouse(e.Mods) && !v.c.drag) {
		switch e.Kind {
		case widget.PointerDown:
			b := mouseButton(e.Button)
			if b < 0 {
				return false
			}
			v.Focus()
			v.input()
			v.mouseBtn = b
			v.report(e, b|mouseMods(e.Mods), true)
			return true
		case widget.PointerUp, widget.PointerCancel:
			if v.mouseBtn < 0 {
				return false
			}
			v.report(e, v.mouseBtn|mouseMods(e.Mods), false)
			v.mouseBtn = -1
			return true
		case widget.PointerMove:
			col, row := v.mouseCell(*e)
			if [2]int{col, row} == v.lastCell {
				return true
			}
			switch {
			case v.mouseBtn >= 0 && (m.Mouse == vt.MouseDrag || m.Mouse == vt.MouseMotion):
				v.report(e, v.mouseBtn|keys.MouseMotion|mouseMods(e.Mods), true)
			case v.mouseBtn < 0 && m.Mouse == vt.MouseMotion:
				v.report(e, keys.MouseNone|keys.MouseMotion|mouseMods(e.Mods), true)
			}
			return true
		case widget.PointerScroll:
			n := v.wheelLines(e)
			code := keys.MouseWheelDown
			if n < 0 {
				code, n = keys.MouseWheelUp, -n
			}
			v.input()
			for range n {
				v.report(e, code|mouseMods(e.Mods), true)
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
			clipwait.PasteText(v, true, v.Paste)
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
