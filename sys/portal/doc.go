// Package portal is a client for the XDG desktop portal
// (org.freedesktop.portal.Desktop on the session bus), the desktop's own
// services for sandboxed and ordinary programs alike: native file open
// and save dialogs, the appearance settings (dark mode, accent colour,
// contrast), opening URIs in the user's preferred application, showing
// a file in its folder (OpenDirectory), and global shortcuts.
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
// OpenFolder, SaveFile), OpenURI, OpenDirectory, Inhibit and the
// unavailable case.
// GlobalShortcuts and NetworkMonitor are tested through sys/hotkey and
// sys/netmon. OpenLocalFile, Background, PowerSaver and WatchPowerSaver
// have no tests.
package portal
