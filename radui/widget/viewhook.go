package widget

import (
	"sort"

	"git.radon.win/radon/radgo/radui/widget/internal/viewhook"
)

// The hooks package widget/lspedit uses (#483) to learn what is in view.
func init() {
	viewhook.Swap = func(editor any, f func()) (old func()) {
		c := editor.(*CodeEditor)
		old, c.viewHook = c.viewHook, f
		c.viewSeen = codeSeen{-1, -1, 0} // report what is in view next time
		return old
	}
	viewhook.Shown = func(editor any, first, last int) (runs [][2]int) {
		c := editor.(*CodeEditor)
		c.flush()
		var hidden []codeSpan
		if v := c.view(); v != nil {
			i := sort.Search(len(v.spans), func(i int) bool { return v.spans[i].last >= first })
			hidden = v.spans[i:]
		}
		for _, s := range hidden {
			if s.first > last {
				break
			}
			if s.first > first {
				runs = append(runs, [2]int{first, s.first - 1})
			}
			first = s.last + 1
		}
		if first <= last {
			runs = append(runs, [2]int{first, last})
		}
		return runs
	}
}

// codeSeen is what is in view: its first and last line, and the count of
// fold changes, as other lines can come between the two.
type codeSeen struct {
	first, last int
	folds       uint64
}

// noteView calls viewHook when other lines have come into view than at its
// last call: after a scroll, a change of the folds or lenses, and layout
// and painting, which follow anything else that can bring lines into view.
func (c *CodeEditor) noteView() {
	if c.viewHook == nil || c.Theme() == nil || c.rect.Empty() {
		return
	}
	v := codeSeen{c.lineAtY(0), c.lineAtY(c.rect.H), c.foldGen}
	if v != c.viewSeen {
		c.viewSeen = v
		c.viewHook()
	}
}
