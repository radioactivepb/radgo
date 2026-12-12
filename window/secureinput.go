package window

// secureInput keeps one process-wide request balanced, such as macOS
// secure event input (EnableSecureEventInput and DisableSecureEventInput
// in Carbon). That request is a global count: each Enable must be matched
// by exactly one Disable, or keyboard input stays hidden from other apps
// (and accessibility tools) after the password field is gone. So the
// backend never calls enable and disable directly; it says what it wants
// and set calls them only when the wish changes.
//
// It holds no platform code so the balance is tested on every platform.
type secureInput struct {
	on      bool        // the request is held: one enable not yet matched by disable
	enable  func() bool // reports whether the request is now held
	disable func()
}

// set asks for the request to be held (want) or released. When enable
// fails the request is not held, so no disable is owed for it; the next
// set(true) tries again.
func (s *secureInput) set(want bool) {
	if want == s.on {
		return
	}
	if want {
		s.on = s.enable != nil && s.enable()
	} else {
		s.on = false
		if s.disable != nil {
			s.disable()
		}
	}
}

// wantSecureInput reports whether secure input should be on: the app is
// active and the window with the keyboard has a password field focused
// (text input enabled with TextInputSpec.Password).
func wantSecureInput(appActive, keyFocus bool, text *TextInputSpec) bool {
	return appActive && keyFocus && text != nil && text.Password
}
