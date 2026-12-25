package dock

import "git.radon.win/radon/radgo/radui/internal/droparea"

// A dock takes its own panels only (DragOver), though it is a DragTarget
// as large as the window.
func init() {
	droparea.InApp = func(w any) bool {
		switch w.(type) {
		case *Dock, *floatBox:
			return true
		}
		return false
	}
}
