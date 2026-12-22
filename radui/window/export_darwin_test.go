//go:build darwin

package window

// For the external test package, whose tests build windows with package
// widget (dialogkeys_darwin_test.go).
var (
	NeedE2E   = needE2E
	OnMain    = onMain
	PostKey   = postKey
	PostMouse = postMouse
)

const (
	EvLeftDown = evLeftDown
	EvLeftUp   = evLeftUp
)
