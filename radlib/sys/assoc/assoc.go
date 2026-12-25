// Package assoc makes a program the handler of URL schemes ("deep links"
// such as example://open/42) and file types, finds out which program
// handles them, and opens URLs and files with their handlers.
//
// It also gives file managers, downloaders and other programs that show
// files the two commands around them: an "Open with" menu (Handlers and
// HandlersForFile list the programs for a type, default first; OpenWith
// starts the chosen one) and "Show in folder" (Reveal opens the file
// manager with the files selected: FileManager1.ShowItems over D-Bus on
// Linux, NSWorkspace on macOS, SHOpenFolderAndSelectItems on Windows).
//
// On Linux and the BSDs it follows the freedesktop.org specifications: a
// desktop entry in ~/.local/share/applications lists the types, a
// shared-mime-info package defines new file types by extension, and
// mimeapps.list records the user's defaults. That file has no lock: it is
// read, edited and renamed into place, so a change another program makes
// to it in between is lost (the file stays whole). On macOS the types are
// declared in the app bundle's Info.plist (see app/pack), and
// RegisterContext makes the bundle the default through Launch Services.
//
//	app := assoc.App{ID: "org.example.App", Name: "Example"}
//	err := assoc.RegisterContext(ctx, app, assoc.Types{
//		Schemes: []string{"example"},
//		Files: []assoc.FileType{{
//			MIME: "application/x-example", Patterns: []string{"*.ex"},
//			Description: "Example document", UTI: "org.example.document",
//		}},
//	})
//
// When the user follows an example:// link or opens an .ex file, the
// program starts with the URL or path as an argument on Linux (Targets
// sorts them out, and app/instance hands them to a running instance).
// On macOS they arrive as Apple events instead: see Receiver.
//
// On Windows RegisterContext writes per-user classes under
// HKEY_CURRENT_USER\Software\Classes: a key with "URL Protocol" for each
// scheme and a ProgID for each file type, listed under its extensions'
// OpenWithProgids, then tells the shell (SHChangeNotify). The URL or path
// arrives on the command line, as on Linux, and Default returns a ProgID
// ("org.example.App.ex", or the scheme for a URL protocol); Microsoft
// advises ProgIDs of at most 39 characters, so keep App.ID short. A
// scheme that names a shell class ("file", "http", "mailto", any name
// ending in "file", ...) is refused on Windows. Windows keeps the choice
// of default handler for the user: when IsDefault is false after
// RegisterContext, ShowDefaultAppsSettings opens the page where the user
// makes it.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// The Windows registration (RegisterContext, UnregisterContext, Default,
// IsDefault and ShowDefaultAppsSettings on Windows, added in 0.3) is
// partly checked: the list of registry changes is tested on every system,
// and registering and unregistering run in a test on GitHub's Windows
// machines. Registering a file type was also tried by hand on Windows 11
// (0.3). Default, IsDefault and ShowDefaultAppsSettings have not been run
// there.
//
// Handlers, HandlersForFile, OpenWith and Reveal (added in 0.3) are not
// yet checked on real desktops. On Linux they are tested against desktop
// files and mimeapps.list in temporary folders, stand-in programs, and a
// fake file manager on a private D-Bus; Reveal's portal step is tested
// only when no portal answers, and no real file manager has been driven.
// The macOS (Launch Services, open -b, NSWorkspace) and Windows
// (SHAssocEnumHandlers, IAssocHandler.Invoke, SHOpenFolderAndSelectItems)
// code has only been compiled and vetted, not run.
package assoc

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/appimage"
	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// App identifies the program being registered.
type App struct {
	// ID is the app ID ("org.example.App"): the desktop file's name on
	// Linux, the bundle identifier on macOS.
	ID string
	// Name is shown in "Open with" lists (Linux, when Register writes the
	// desktop file) and names the URL schemes on Windows.
	Name string
	// Exec is the command to run (Linux, Windows). Empty means this
	// executable; the URLs or files are appended (%U on Linux, "%1" in
	// quotes on Windows).
	//
	// What is appended comes from whoever made the link, and on Windows a
	// URL with a quote in it can become several arguments. A program that
	// has command-line flags should end Exec with "--", so that package
	// flag takes none of them for a flag (Targets skips the "--"), and
	// should check a URL before acting on it.
	Exec []string
	// Icon is an icon theme name or absolute path (Linux). On Windows an
	// absolute .ico path is used; anything else means the program's own
	// icon.
	Icon string
}

// FileType describes a file type the program opens.
type FileType struct {
	// MIME is the type's MIME name ("image/png", or for a type of the
	// program's own, "application/x-example" or "application/vnd.example").
	MIME string
	// Patterns are glob patterns ("*.ex") that define the type when the
	// system doesn't know it yet (Linux). Leave empty for known types.
	// Windows uses the "*.ext" patterns as the type's extensions, and the
	// MIME type's known extensions when there are none.
	Patterns []string
	// Description names the type for people ("Example document").
	Description string
	// Icon is an icon theme name for files of this type (Linux), or an
	// absolute .ico path (Windows).
	Icon string
	// UTI is the type's Uniform Type Identifier on macOS
	// ("public.png", "org.example.document").
	UTI string
}

// Types lists what to register.
type Types struct {
	Schemes []string   // URL schemes without the colon: "example"
	Files   []FileType // file types
}

// Errors.
var (
	ErrUnsupported = errs.Unsupported("assoc: not supported on this system")
	ErrNotBundled  = errors.New("assoc: the program is not running from an app bundle")
	// ErrDefaults (Linux, BSD) means that everything was done except the
	// change to the user's mimeapps.list, which could not be written: it
	// may be a link into a read-only place, as on NixOS. After
	// RegisterContext the program is in the "Open with" lists but is not
	// the default of every type; the user has to choose it.
	ErrDefaults = errors.New("assoc: the default programs could not be changed")
)

// Targets sorts command-line arguments into URLs (with a scheme other
// than file) and file paths (made absolute against dir; file: URLs are
// converted to paths: file:///C:/a.txt to C:\a.txt and
// file://server/share/a.txt to \\server\share\a.txt on Windows). A file:
// URL naming another host is returned with the URLs on systems without
// UNC paths. Arguments starting with "-" are skipped.
func Targets(args []string, dir string) (urls []*url.URL, files []string) {
	for _, a := range args {
		if a == "" || strings.HasPrefix(a, "-") {
			continue
		}
		if u, err := url.Parse(a); err == nil && len(u.Scheme) > 1 && !filepath.IsAbs(a) {
			if u.Scheme == "file" {
				if p, ok := fileURLPath(u, runtime.GOOS); ok {
					files = append(files, p)
				} else {
					urls = append(urls, u)
				}
				continue
			}
			urls = append(urls, u)
			continue
		}
		if !filepath.IsAbs(a) && dir != "" {
			a = filepath.Join(dir, a)
		}
		files = append(files, a)
	}
	return urls, files
}

// fileURLPath turns a file: URL into a path for goos (#378). On Windows
// "/C:/dir" loses its leading slash and a host other than localhost
// makes a UNC path; elsewhere such a host has no path (ok false).
func fileURLPath(u *url.URL, goos string) (string, bool) {
	local := u.Host == "" || u.Host == "localhost"
	if goos != "windows" {
		return u.Path, local
	}
	p := strings.ReplaceAll(u.Path, "/", `\`)
	if !local {
		return `\\` + u.Host + p, true
	}
	if len(p) >= 3 && p[0] == '\\' && p[2] == ':' && isLetter(p[1]) {
		p = p[1:]
	}
	return p, true
}

func isLetter(c byte) bool { return 'a' <= c|0x20 && c|0x20 <= 'z' }

// checkID reports an App.ID that cannot be a file name: Register and
// Unregister put it in paths (<ID>.desktop, <ID>.xml) and in
// mimeapps.list.
func checkID(id string) error {
	if id == "" {
		return errors.New("assoc: App.ID is empty")
	}
	if strings.ContainsAny(id, `/\;=[]`) || hasControl(id) {
		return fmt.Errorf("assoc: App.ID %q is not a valid desktop file ID", id)
	}
	return nil
}

// checkScheme reports a URL scheme that does not follow RFC 3986
// (a letter, then letters, digits, "+", "-" and ".").
func checkScheme(s string) error {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.') {
			continue
		}
		return fmt.Errorf("assoc: invalid URL scheme %q", s)
	}
	if s == "" {
		return errors.New("assoc: empty URL scheme")
	}
	return nil
}

// checkMIME reports a MIME type that is not type/subtype made of RFC 2045
// token characters. A type is written as a key of mimeapps.list, where
// a newline, "=" or "[" would start another entry or group.
func checkMIME(m string) error {
	typ, sub, ok := strings.Cut(m, "/")
	if !ok || !isToken(typ) || !isToken(sub) {
		return fmt.Errorf("assoc: invalid MIME type %q", m)
	}
	return nil
}

func isToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= ' ' || c >= 0x7f || strings.IndexByte(`()<>@,;:\"/[]?=`, c) >= 0 {
			return false
		}
	}
	return true
}

func hasControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < ' ' || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// optionSafe keeps a target from being read as an option by xdg-open or
// open(1). Only a relative path can start with "-" (a URL starts with its
// scheme, an absolute path with "/"), and "./" in front names the same
// file.
func optionSafe(target string) string {
	if strings.HasPrefix(target, "-") {
		return "./" + target
	}
	return target
}

func (a App) exec() ([]string, error) {
	if len(a.Exec) > 0 {
		return a.Exec, nil
	}
	// Inside an AppImage, register the image, not the mounted binary.
	exe, err := appimage.Executable()
	if err != nil {
		return nil, fmt.Errorf("assoc: App.Exec is empty: %w", err)
	}
	return []string{exe}, nil
}

// Register is RegisterContext with context.Background(): on Linux each
// cache-refresh tool is bounded only by its own 20 second cap.
//
// Deprecated: use RegisterContext.
func Register(app App, t Types) error {
	return RegisterContext(context.Background(), app, t)
}

// Unregister is UnregisterContext with context.Background().
//
// Deprecated: use UnregisterContext.
func Unregister(app App) error {
	return UnregisterContext(context.Background(), app)
}
