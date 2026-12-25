//go:build darwin

package window

import "git.radon.win/radon/radgo/radui/platform/darwin"

// isCycleKey reports whether a key press is Command-` or Command-Shift-`,
// which go from window to window of an app. The key is the one under
// Escape on a US keyboard, whatever it types elsewhere, or one that types
// a backquote.
func isCycleKey(code uint16, chars string, flags uint64) bool {
	if flags&(darwin.FlagCommand|darwin.FlagControl|darwin.FlagOption) != darwin.FlagCommand {
		return false
	}
	return macKeys[code] == KeyGrave || chars == "`" || chars == "~"
}

// canCycle reports whether the app has a second window to go to.
func (b *cocoaBackend) canCycle() bool {
	n := 0
	for _, cw := range b.windows {
		if cw.parent == nil && !cw.asSheet && !cw.w.hidden && cw.win.SendBool("isVisible") && !cw.win.SendBool("isMiniaturized") {
			n++
		}
	}
	return n > 1
}
