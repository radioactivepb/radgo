package terminal

import (
	"math"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// What the marks of a shell with integration (OSC 133) are used for: going
// from prompt to prompt, selecting the output of a command, and marks in the
// scroll bar.

// ScrollToPrompt scrolls to the nearest prompt above the first row in view
// (dir < 0) or below it, so that the prompt is on the first row. Below the
// last prompt, or where the end is nearer, it goes to the end and follows new
// output again. It reports false when there is nowhere to go: no prompt that
// way, a shell without integration (OSC 133), or a full-screen program.
//
// Experimental: new in 0.7.
func (v *View) ScrollToPrompt(dir int) bool { return v.c.scrollToPrompt(dir) }

// SelectOutput selects the output of the command whose prompt or output holds
// line, one of Screen's stable line numbers (see LineAt), and scrolls to its
// start if nothing of it is in view. It reports false, and changes nothing,
// when there is none. Primary with a triple-click does the same.
//
// Experimental: new in 0.7.
func (v *View) SelectOutput(line int64) bool {
	a, b, ok := v.c.outputAt(line)
	return ok && v.c.selectRange(a, b)
}

// SelectLastOutput is SelectOutput for the last command that has finished.
//
// Experimental: new in 0.7.
func (v *View) SelectLastOutput() bool {
	if v.c.scr.Modes().AltScreen {
		return false
	}
	a, b, ok := v.c.scr.LastOutput()
	return ok && v.c.selectRange(a, vt.Pos{Line: b.Line, Col: b.Col + 1})
}

// LineAt returns the line of the screen or its history that shows at y, in the
// View's coordinates, or the nearest one: for a menu about the command under
// the pointer.
//
// Experimental: new in 0.7.
func (v *View) LineAt(y float64) int64 {
	if v.c.ch <= 0 {
		return v.c.scr.LastLine()
	}
	at, _, _ := v.c.cellAt(gfx.Point{X: pad, Y: y})
	return at.Line
}

// promptKey returns which way a key press goes between prompts, 0 for one
// that does not, or that is for the program as there are no prompts.
func (c *core) promptKey(e *widget.KeyEvent) int {
	up, down, mods := window.KeyPageUp, window.KeyPageDown, window.ModCtrl|window.ModShift
	if isMac {
		up, down, mods = window.KeyUp, window.KeyDown, window.ModSuper
	}
	dir := 0
	switch {
	case e.Shortcut(mods, up):
		dir = -1
	case e.Shortcut(mods, down):
		dir = 1
	default:
		return 0
	}
	if _, ok := c.scr.Prompt(c.scr.LastLine()+1, -1); !ok || c.scr.Modes().AltScreen {
		return 0
	}
	return dir
}

func (c *core) scrollToPrompt(dir int) bool {
	if c.scr.Modes().AltScreen || c.ch <= 0 {
		return false
	}
	from := c.firstShown()
	if dir < 0 && c.frac > 0 {
		from++ // the prompt may be on the row shown in part
	}
	ln, ok := c.scr.Prompt(from, dir)
	if dir >= 0 && (!ok || ln > c.scr.LastLine()-int64(c.rows)) {
		if c.follow {
			return false
		}
		c.setFollow(true)
		return true
	}
	if !ok {
		return false
	}
	c.setFollow(false)
	c.top, c.frac = vt.Pos{Line: ln}, 0
	c.syncBar()
	c.refresh()
	return true
}

// outputAt returns the boundaries of the output of the command that line ln
// belongs to.
func (c *core) outputAt(ln int64) (a, b vt.Pos, ok bool) {
	if c.scr.Modes().AltScreen {
		return a, b, false
	}
	a, b, ok = c.scr.OutputAt(ln)
	b.Col++
	return a, b, ok
}

// selectRange selects from boundary a to b.
func (c *core) selectRange(a, b vt.Pos) bool {
	c.sel = selection{on: true, unit: selLines, a: a, b: b, wa: a, wb: b}
	if first := c.firstShown(); b.Line < first || a.Line >= first+int64(c.rows) {
		c.reveal(a.Line)
	}
	c.refresh()
	c.selectionDone()
	return true
}

// promptMarks are the marks in the scroll bar, as of a state of the screen.
type promptMarks struct {
	key  promptMarksKey
	rows []uint8 // for each device pixel of the bar: 0, or what is there
}

const (
	markPrompt = 1 + iota
	markFailed
)

// promptMarksKey is all that the marks depend on.
type promptMarksKey struct {
	first, last int64
	edits, cols int
	prompt      vt.PromptMark // the last one; those before do not change
	height      int
}

// marksKey returns the key for a bar whose track has height pixels.
func (c *core) marksKey(height int) (k promptMarksKey) {
	if !c.opt.PromptMarks || c.scr.Modes().AltScreen {
		return k
	}
	last := c.scr.LastLine()
	ln, ok := c.scr.Prompt(last+1, -1)
	if !ok {
		return k
	}
	k = promptMarksKey{first: c.scr.FirstLine(), last: last, edits: c.scr.HistoryEdits(), cols: c.cols, height: height}
	if m := c.scr.PromptMarks(ln, ln); len(m) > 0 {
		k.prompt = m[0]
	}
	return k
}

// paintMarks draws the marks over the scroll bar.
func (c *core) paintMarks(p *widget.Painter) {
	strip, thumb, _, ok := c.bar.Look()
	k := c.marksKey(trackPx(strip, c.mScale))
	if !ok || k.height <= 0 {
		return
	}
	m := &c.promptMarks
	if k != m.key {
		m.key = k
		m.rows = append(m.rows[:0], make([]uint8, k.height)...)
		lines := float64(k.last - k.first + 1)
		for _, pm := range c.scr.PromptMarks(k.first, k.last) {
			at := min(int(float64(pm.Line-k.first)/lines*float64(k.height)), k.height-1)
			what := uint8(markPrompt)
			if pm.HasExit && pm.Exit != 0 {
				what = markFailed
			}
			m.rows[at] = max(m.rows[at], what)
		}
	}
	// Marks are two pixels high, or as much more as the scale has.
	thick := max(2, int(math.Round(2*c.mScale)))
	th := p.Theme
	for _, what := range []uint8{markPrompt, markFailed} { // these stay visible
		col := th.Text.WithAlpha(150)
		if what == markFailed {
			col = th.Danger
		}
		for y, free := 0, 0; y < len(m.rows); y++ {
			if m.rows[y] == what && y >= free {
				r := gfx.Rect{X: thumb.X, Y: strip.Y + trackGap + float64(min(y, k.height-thick))/c.mScale, W: thumb.W, H: float64(thick) / c.mScale}
				p.Fill(r, col)
				free = y + thick
			}
		}
	}
}

// trackGap is the room above and below the scroll bar's track.
const trackGap = 2

// trackPx is the height of the bar's track in device pixels.
func trackPx(strip gfx.Rect, scale float64) int {
	return int(max(0, (strip.H-2*trackGap)*scale))
}
