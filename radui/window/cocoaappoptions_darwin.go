//go:build darwin

package window

import "git.radon.win/radon/radgo/radui/platform/darwin"

const (
	tabbingDisallowed = 2 // NSWindowTabbingModeDisallowed
	// fullScreenItemDefault is the default AppKit asks before it adds an
	// "Enter Full Screen" item of its own.
	fullScreenItemDefault = "NSFullScreenMenuItemEverywhere"
)

// applyAppOptions does what AppOptions asks of the program as a whole;
// newWindow does the rest for each window. It must run before
// finishLaunching and the first main menu.
func (b *cocoaBackend) applyAppOptions() {
	o := b.app.opts
	if o.NoSystemFullScreenItem {
		// The registration domain: kept in memory only, and below
		// whatever is set in the user's settings.
		no := darwin.Class("NSNumber").Send("numberWithBool:", false)
		defaults := darwin.Class("NSDictionary").Send("dictionaryWithObject:forKey:", no, darwin.String(fullScreenItemDefault))
		darwin.Class("NSUserDefaults").Send("standardUserDefaults").Send("registerDefaults:", defaults)
	}
	// With this off AppKit adds no tab items to the menus and makes no
	// tabs of windows.
	if cls := darwin.Class("NSWindow"); o.NoSystemTabs && cls.SendBool("allowsAutomaticWindowTabbing") {
		cls.Send("setAllowsAutomaticWindowTabbing:", false)
		b.restoreTabbing = true
	}
}

// restoreAppOptions undoes what can be undone of applyAppOptions.
// Registered defaults stay until the program ends.
func (b *cocoaBackend) restoreAppOptions() {
	if b.restoreTabbing {
		darwin.Class("NSWindow").Send("setAllowsAutomaticWindowTabbing:", true)
		b.restoreTabbing = false
	}
}
