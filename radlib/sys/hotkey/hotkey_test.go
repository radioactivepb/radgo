package hotkey

import "testing"

func TestParse(t *testing.T) {
	for in, want := range map[string]string{
		"Ctrl+Alt+T":       "CTRL+ALT+t",
		"super + space":    "LOGO+space",
		"Shift+F5":         "SHIFT+F5",
		"Cmd+Shift+Period": "SHIFT+LOGO+period",
		"Ctrl+PageDown":    "CTRL+Page_Down",
		"Alt+1":            "ALT+1",
		"F12":              "F12",
		"Option+/":         "ALT+slash",
	} {
		c, err := parse(in)
		if err != nil || c.xdg() != want {
			t.Errorf("%q: %q %v, want %q", in, c.xdg(), err, want)
		}
	}
	for _, bad := range []string{"", "Ctrl", "Ctrl+", "T+Ctrl", "Ctrl+F25", "Ctrl+Bogus", "Ctrl++"} {
		if _, err := parse(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}
