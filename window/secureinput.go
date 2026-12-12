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
	on      bool
	enable  func()
	disable func()
}

// set asks for the request to be held (want) or released.
func (s *secureInput) set(want bool) {
	if want == s.on {
		return
	}
	s.on = want
	if want {
		if s.enable != nil {
			s.enable()
		}
	} else if s.disable != nil {
		s.disable()
	}
}

// wantSecureInput reports whether secure input should be on: the app is
// active and the window with the keyboard has a password field focused
// (text input enabled with TextInputSpec.Password).
func wantSecureInput(appActive, keyFocus bool, text *TextInputSpec) bool {
	return appActive && keyFocus && text != nil && text.Password
}
