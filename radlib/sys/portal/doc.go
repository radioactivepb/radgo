// Package portal is a client for the XDG desktop portal
// (org.freedesktop.portal.Desktop on the session bus), the desktop's own
// services for sandboxed and ordinary programs alike: native file open
// and save dialogs, the appearance settings (dark mode, accent colour,
// contrast), opening URIs in the user's preferred application, showing
// a file in its folder (OpenDirectory), printing (PreparePrint and
// Print), screenshots and picking a colour from the screen (Screenshot
// and PickColor), and global shortcuts.
// Portal.Bus gives the connection for interfaces this package doesn't
// wrap.
//
// Connect once and share the Portal:
//
//	p, err := portal.OpenContext(ctx)
//	if err != nil {
//		return err // wraps ErrUnavailable and the D-Bus error
//	}
//	defer p.Close()
//
// A Portal serves calls from any number of goroutines. Calls that show
// UI block until the user answers, or until their context ends, which
// closes the dialog.
//
// The package exists only on Unix; on other systems it is empty. Guard
// its use with a build constraint (//go:build unix).
//
// # Status
//
// Experimental: nothing here has run against xdg-desktop-portal itself or
// a real desktop backend. This package's tests use a fake portal on a
// private bus and cover Settings, the FileChooser calls (OpenFile,
// OpenFolder, SaveFile), OpenURI, OpenDirectory, Inhibit, PreparePrint
// and Print (including the document's file descriptor reaching the
// portal), Screenshot and PickColor, and the unavailable case. Print's use with a real portal is
// untested: which document formats a desktop's print backend accepts
// (PDF is the one to expect), and the exact settings and page-setup
// keys it returns, follow the portal documentation and GTK's print
// settings, not a run against xdg-desktop-portal.
// GlobalShortcuts and NetworkMonitor are tested through sys/hotkey and
// sys/netmon. OpenLocalFile, Background, PowerSaver and WatchPowerSaver
// have no tests.
package portal
