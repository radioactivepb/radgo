package widget

import "git.radon.win/radon/radgo/radui/widget/internal/viewhook"

// The hook package widget/lspedit uses (#483) to learn what is in view.
func init() {
	viewhook.Swap = func(editor any, f func()) (old func()) {
		c := editor.(*CodeEditor)
		old, c.viewHook = c.viewHook, f
		c.viewSeen = [2]int{-1, -1} // report what is in view next time
		return old
	}
}

// noteView calls viewHook when other lines have come into view than at its
// last call: after a scroll, and after layout and painting, which follow
// anything else that can bring lines into view.
func (c *CodeEditor) noteView() {
	if c.viewHook == nil || c.Theme() == nil || c.rect.Empty() {
		return
	}
	if v := [2]int{c.lineAtY(0), c.lineAtY(c.rect.H)}; v != c.viewSeen {
		c.viewSeen = v
		c.viewHook()
	}
}
