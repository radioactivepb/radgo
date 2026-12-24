package widget

import (
	"math"
	"sort"
)

// Where the lines of a CodeEditor are.
//
// Without a closed fold every line is one row of the line height, and
// line ln's top is ln rows down. With one, the hidden lines take no
// room. Everything that turns a line into a height or back goes through
// lineTop, rowAt, nextLine and lineHidden below, which cost nothing
// more than before while nothing is folded.

// codeSpan is a run of hidden lines, first to last.
type codeSpan struct{ first, last int }

// codeView says which lines are hidden.
type codeView struct {
	spans []codeSpan // hidden, sorted, neither overlapping nor adjacent
	cum   []int      // cum[i] is the number of lines in spans[:i]
}

// hidden is the number of hidden lines.
func (v *codeView) hidden() int { return v.cum[len(v.spans)] }

// hiddenBefore is the number of hidden lines before line ln.
func (v *codeView) hiddenBefore(ln int) int {
	i := sort.Search(len(v.spans), func(i int) bool { return v.spans[i].first >= ln })
	if i == 0 {
		return 0
	}
	s := v.spans[i-1]
	return v.cum[i-1] + min(s.last, ln-1) - s.first + 1
}

// span returns the run of hidden lines that holds line ln.
func (v *codeView) span(ln int) (codeSpan, bool) {
	i := sort.Search(len(v.spans), func(i int) bool { return v.spans[i].last >= ln })
	if i < len(v.spans) && v.spans[i].first <= ln {
		return v.spans[i], true
	}
	return codeSpan{}, false
}

// index is the row of a shown line ln, counting shown lines from 0.
func (v *codeView) index(ln int) int { return ln - v.hiddenBefore(ln) }

// line is the shown line of row k.
func (v *codeView) line(k int) int {
	i := sort.Search(len(v.spans), func(i int) bool { return v.spans[i].first-v.cum[i] > k })
	return k + v.cum[i]
}

// view returns where the lines are, or nil while every line is shown.
func (c *CodeEditor) view() *codeView {
	if c.nClosed == 0 {
		return nil
	}
	if !c.viewOK {
		c.buildView()
	}
	if len(c.vw.spans) == 0 {
		return nil
	}
	return &c.vw
}

// lineHidden reports whether line ln is inside a closed fold.
func (c *CodeEditor) lineHidden(ln int) bool {
	v := c.view()
	if v == nil {
		return false
	}
	_, ok := v.span(ln)
	return ok
}

// shownLine is ln, or the fold's first line when ln is hidden.
func (c *CodeEditor) shownLine(ln int) int {
	if v := c.view(); v != nil {
		if s, ok := v.span(ln); ok {
			return s.first - 1
		}
	}
	return ln
}

// nextLine is the shown line after ln; it is the line count, or more,
// when there is none.
func (c *CodeEditor) nextLine(ln int) int {
	ln++
	if v := c.view(); v != nil {
		if s, ok := v.span(ln); ok {
			return s.last + 1
		}
	}
	return ln
}

// shownCount is the number of lines shown.
func (c *CodeEditor) shownCount() int {
	n := c.buf.LineCount()
	if v := c.view(); v != nil {
		n -= v.hidden()
	}
	return n
}

// lineIndex is the row of the shown line ln, counting shown lines.
func (c *CodeEditor) lineIndex(ln int) int {
	if v := c.view(); v != nil {
		return v.index(ln)
	}
	return ln
}

// indexLine is the shown line of row k, which must be one.
func (c *CodeEditor) indexLine(k int) int {
	if v := c.view(); v != nil {
		return v.line(k)
	}
	return k
}

// lineTop is the top of the shown line ln below the top of the text
// (line 0's top), in logical pixels. A hidden line has its fold's.
func (c *CodeEditor) lineTop(ln int) float64 {
	return float64(c.lineIndex(c.shownLine(ln))) * c.lineH()
}

// textHeight is the height of all the lines shown.
func (c *CodeEditor) textHeight() float64 { return float64(c.shownCount()) * c.lineH() }

// rowAt returns the shown line at y, measured as lineTop measures,
// clamped to the text; ok is false when y is above or below it.
func (c *CodeEditor) rowAt(y float64) (ln int, ok bool) {
	k := int(math.Floor(y / c.lineH()))
	n := c.shownCount()
	ok = k >= 0 && k < n
	return c.indexLine(max(0, min(k, n-1))), ok
}
