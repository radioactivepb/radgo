package assoc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Handler is a program that can open a file type or URL scheme, as an
// "Open with" menu lists it. Handlers and HandlersForFile return them;
// OpenWith starts one.
type Handler struct {
	// ID names the program: the desktop file ID on Linux
	// ("org.gnome.TextEditor.desktop", as Default returns it), the
	// bundle identifier on macOS ("com.apple.TextEdit"), and on Windows
	// what the shell names the handler by, usually the program's path
	// (C:\Windows\notepad.exe) or an app's ID.
	ID string
	// Name is the program's name to show, in the user's language where
	// the system has it.
	Name string
	// Icon is an icon theme name or absolute icon path (Linux), the
	// app bundle's path (macOS, for NSWorkspace iconForFile:), or an
	// icon location "path,index" (Windows). It may be empty.
	Icon string
	// Default reports the system's default handler for the type. At most
	// one handler in a list has it, and it comes first.
	Default bool

	// key is what the handler was found for on Windows: the extension
	// (".txt") SHAssocEnumHandlers was asked about.
	key string
}

// maxHandlers bounds the handler lists. Desktops show a few dozen at
// most; a type claimed by more programs keeps the first ones.
const maxHandlers = 256

// maxReveal bounds the paths Reveal passes on in one call.
const maxReveal = 4096

// revealPaths makes the paths absolute and checks that each exists:
// file managers silently do nothing for a missing one.
func revealPaths(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, errors.New("assoc: reveal: no paths")
	}
	if len(paths) > maxReveal {
		return nil, fmt.Errorf("assoc: reveal: %d paths, more than %d", len(paths), maxReveal)
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if p == "" {
			return nil, errors.New("assoc: reveal: empty path")
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, fmt.Errorf("assoc: reveal: %w", err)
		}
		if _, err := os.Lstat(abs); err != nil {
			return nil, fmt.Errorf("assoc: reveal: %w", err)
		}
		out = append(out, abs)
	}
	return out, nil
}

// errNoHandler is wrapped by OpenWith when the handler is not installed.
var errNoHandler = fs.ErrNotExist
