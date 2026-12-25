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
//	p, err := portal.Open(ctx)
//	if err != nil {
//		return err // wraps ErrUnavailable and the D-Bus error
//	}
//	defer p.Close()
//
// A Portal serves calls from any number of goroutines. Calls that show
// UI block until the user answers, or until their context ends, which
// closes the dialog (GNOME leaves its screenshot question and colour
// picker on screen). When the portal service goes away meanwhile they
// fail with ErrUnavailable.
//
// The package exists only on Unix; on other systems it is empty. Guard
// its use with a build constraint (//go:build unix).
//
// # Status
//
// Experimental: it has run against xdg-desktop-portal 1.18.4 with KDE's
// backend 5.27.11 (on KWin), GNOME's 46.2 (on GNOME Shell 46.0) and
// GTK's 1.15.1, all headless with injected input: Version, Settings and
// its watches, the file dialogs, OpenURI, OpenLocalFile,
// OpenDirectory, Screenshot, PickColor, PreparePrint and Print (into a
// private CUPS 2.4.7 queue), Inhibit, Background, NetworkStatus,
// CanReach and PowerSaver (with a stand-in power-profiles-daemon).
//
// Not shown on a real desktop, which is why it is not yet Stable: no
// global shortcut has been delivered (KDE 5.27 bound none, GNOME 46 has
// no GlobalShortcuts) and WatchNetwork has seen no change. Plasma 6,
// GNOME 47 and later, a real Flatpak (only a stand-in for one) and a
// real printer have not been tried.
package portal
