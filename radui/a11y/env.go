package a11y

import (
	"os"
	"strconv"
)

// envName is the environment variable that forces the adapter active
// without an assistive technology (for Accessibility Inspector, or tests).
const envName = "RADUI_A11Y"

// forcedActive reports whether RADUI_A11Y is set to a true value. It
// uses strconv.ParseBool: 1, t, T, TRUE, true and True are on; 0, f, F,
// FALSE, false, False, an empty value and anything invalid are off. The
// Linux, macOS and Windows backends share this rule; other platforms
// have no adapter and do not read the variable.
func forcedActive() bool { return parseForce(os.Getenv(envName)) }

func parseForce(s string) bool {
	on, err := strconv.ParseBool(s)
	return err == nil && on
}
