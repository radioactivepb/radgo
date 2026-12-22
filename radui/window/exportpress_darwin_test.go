//go:build darwin

package window

// For the external test package's tests with package widget
// (resizeclick_darwin_test.go).
var (
	PressNeedE2E = needE2E
	PressOnMain  = onMain
	PressMouse   = postMouse
)

const (
	PressDown    = evLeftDown
	PressDragged = evLeftDragged
	PressUp      = evLeftUp
)
