//go:build !darwin

package window

// ModPrimary is the platform's main shortcut modifier: Command (ModSuper)
// on macOS, Control (ModCtrl) on Linux and Windows. "Primary" in a
// shortcut string (ParseShortcut) means this modifier.
//
// Some Mac shortcuts stay on Control and are written with "Ctrl", not
// "Primary": tab switching (Ctrl+Tab, Ctrl+Page Up/Down), and Ctrl+Space,
// which macOS takes for the input source switch. "Primary+Tab" is
// Command+Tab on a Mac, which the system takes for app switching.
const ModPrimary = ModCtrl
