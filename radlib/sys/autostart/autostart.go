// Package autostart starts a program when the user logs in.
//
// On Linux it writes an XDG autostart entry (~/.config/autostart/<id>.desktop)
// or, inside a Flatpak or Snap sandbox, asks the Background portal, which
// may ask the user. On macOS it installs a launchd agent
// (~/Library/LaunchAgents/<id>.plist) that runs at login. On Windows it
// writes a value named after the ID under the current user's Run key
// (HKCU\Software\Microsoft\Windows\CurrentVersion\Run).
//
//	err := autostart.Enable(ctx, autostart.App{
//		ID:   "org.example.App",
//		Name: "Example",
//		Args: []string{"--minimized"},
//	})
//	on, err := autostart.Enabled("org.example.App")
//	err = autostart.Disable(ctx, "org.example.App")
//
// autostart opens a program once at login, with no supervision. For a
// background process that the system restarts, stops and reports on, use
// sys/service.
//
// # Windows
//
// The Run value holds the command line: the program, quoted when it holds
// a space, then the arguments quoted as syscall.EscapeArg quotes them. A
// command line over 260 characters is an error, as Windows does not run
// longer ones at login. Task Manager and Settings list the entry under
// Startup apps with the program's own name and icon (App.Name, Icon and
// Reason are not used). When the user turns the entry off there, Windows
// records it under Explorer\StartupApproved\Run: Enabled then reports
// false, Enable turns it back on (the user asked again, through the app),
// and Disable removes both values. Packaged (MSIX) apps and Startup folder
// shortcuts are not supported.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). The Windows backend is new in 0.3; its tests
// use the real registry on GitHub's Windows machines, and turning a login
// item on and off was checked by a script on a real Windows 11 PC.
// Starting it at sign-in was not.
package autostart

import (
	"errors"
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/appimage"
	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// App describes the program to start at login.
type App struct {
	// ID is the app ID ("org.example.App"), naming the autostart entry.
	// It must not be empty, ".", "..", or contain a path separator or a
	// control character: Enable, Disable and Enabled reject such an ID,
	// which would name a file outside the autostart folder.
	ID string
	// Name is shown in the desktop's startup settings (Linux and macOS;
	// Windows shows the program's own name).
	Name string
	// Exec is the command; empty means this executable (or, inside an
	// AppImage, the image).
	Exec []string
	// Args are appended to Exec, such as "--minimized".
	Args []string
	// Icon is an icon theme name or absolute path (Linux).
	Icon string
	// Reason is shown when the desktop asks the user (Linux portal).
	Reason string
}

// ErrUnsupported is returned on systems without autostart support.
var ErrUnsupported = errs.Unsupported("autostart: not supported on this system")

func (a App) command() ([]string, error) {
	cmd := a.Exec
	if len(cmd) == 0 {
		exe, err := appimage.Executable()
		if err != nil {
			return nil, err
		}
		cmd = []string{exe}
	}
	return append(append([]string{}, cmd...), a.Args...), nil
}

// checkID rejects an ID that would name a file outside the autostart
// folder.
func checkID(id string) error {
	if id == "" {
		return errors.New("autostart: App.ID is empty")
	}
	if id == "." || id == ".." || strings.ContainsAny(id, `/\`) ||
		strings.ContainsFunc(id, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return fmt.Errorf("autostart: invalid App.ID %q", id)
	}
	return nil
}
