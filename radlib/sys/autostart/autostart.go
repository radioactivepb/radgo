// Package autostart starts a program when the user logs in.
//
// On Linux it writes an XDG autostart entry (~/.config/autostart/<id>.desktop)
// or, inside a Flatpak or Snap sandbox, asks the Background portal, which
// may ask the user. On macOS it installs a launchd agent
// (~/Library/LaunchAgents/<id>.plist) that runs at login.
//
//	err := autostart.Enable(ctx, autostart.App{
//		ID:   "org.example.App",
//		Name: "Example",
//		Args: []string{"--minimized"},
//	})
//	on, err := autostart.Enabled("org.example.App")
//	err = autostart.Disable(ctx, "org.example.App")
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package autostart

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// App describes the program to start at login.
type App struct {
	// ID is the app ID ("org.example.App"), naming the autostart entry.
	// It must not be empty, ".", "..", or contain a path separator or a
	// control character: Enable, Disable and Enabled reject such an ID,
	// which would name a file outside the autostart folder.
	ID string
	// Name is shown in the desktop's startup settings.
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
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		if p := os.Getenv("APPIMAGE"); p != "" {
			exe = p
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
