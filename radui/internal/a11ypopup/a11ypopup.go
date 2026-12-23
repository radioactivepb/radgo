// Package a11ypopup lets package widget tell the accessibility adapter
// which parts of a window's tree are shown in native popup windows,
// without an exported API on either side (radgo #36). Only the Windows
// adapter uses it: UI Automation serves each popup window as a fragment
// root of its own. Elsewhere Set stays nil.
//
// The package has no platform code and builds everywhere.
package a11ypopup

// Popup is one native popup window of a top-level window.
type Popup struct {
	// Node is the a11y node ID of the popup layer's top node.
	Node uint64
	// Native is the popup's window.Window.Native() (an HWND).
	Native uintptr
	// X and Y are where the popup window's client area starts (its
	// top left, shadow margin included), in the tree's coordinates:
	// the top-level window's logical pixels.
	X, Y float64
}

// Set is set by package a11y on Windows. It records the popups shown
// now for window win of adapter ad (an *a11y.Adapter); the adapter
// applies them with its next Update for win. Call it from the goroutine
// that calls Update, before that Update. A nil or empty list means no
// popups.
var Set func(ad any, win uint32, popups []Popup)
