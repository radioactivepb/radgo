// Package recent adds files to the desktop's list of recently used files,
// the list that file dialogs, file managers, the dock or taskbar and
// "Open Recent" menus of other programs show, and reads it back. It also
// keeps an app's own most-recently-used list (MRU) for its "Open Recent"
// menu.
//
//	// After opening or saving a document:
//	if err := recent.Add(ctx, "/home/me/notes/plan.md", nil); err != nil {
//		log.Print(err) // not worth bothering the user about
//	}
//
// Add needs the file to exist; a relative path is taken relative to the
// working directory.
//
// # Linux and the BSDs
//
// The list is the freedesktop.org recently-used.xbel file in
// $XDG_DATA_HOME (default ~/.local/share), which GTK's GtkRecentManager,
// KDE's KRecentDocument, the file chooser portal and most file managers
// read and write. Type XBEL reads and changes it, or another file in the
// same format; Add and List use the default file. An entry records the
// file's URI, its MIME type, when it was added, changed and last used, the
// applications that used it (name, command line, how often, when last)
// and optional groups and a private flag (a hint that only the
// applications listed in the entry should show it). Writing keeps what
// GLib's GBookmarkFile keeps of other programs' entries (title,
// description, icon, MIME type, groups, applications, private flag) and,
// as GLib does, drops anything else in the file.
//
// The file is replaced atomically (sys/atomicfile) with mode 0600, so a
// crash never leaves it half written. Programs using this package also
// take an exclusive lock (sys/flock) on the file's folder while they read,
// change and write it, so two of them never lose each other's entries, and
// on Linux and the BSDs KDE's lock file (recently-used.xbel.lock) too, so
// neither do KDE programs and they. KDE drops its own entry rather than
// wait more than 100 ms for that lock. GTK takes no lock, so an entry
// written at the same moment as a GTK program writes can still be lost, as
// between two GTK programs. Where the folder cannot be locked (some
// network file systems, and most likely on Windows, where a folder handle
// cannot be locked) the change goes ahead without the lock: updates from
// one process still run one at a time, but two processes can then lose
// each other's entries. It also goes ahead when KDE's lock file stays
// held for a second.
//
// GTK and KDE escape a few characters of a file name differently in its
// URI ([ ] ; for one), so the list can have an entry from each for one
// file. Add marks the first of them used, and Remove removes both.
//
// The file is input from other programs: reading stops with an error
// wrapping ErrTooLarge past XBEL.MaxFileSize (DefaultMaxFileSize), and
// writing keeps the XBEL.MaxItems (DefaultMaxItems) most recently
// changed entries. A file that does not parse is never overwritten: Add
// and Remove return the parse error.
//
// Inside a Flatpak sandbox $XDG_DATA_HOME is the app's own folder, so the
// app writes its own list unless it was given access to the host's file
// (--filesystem=xdg-data/recently-used.xbel); there is no portal for it.
//
// # Windows
//
// Add calls SHAddToRecentDocs with SHARD_PATHW, which puts a shortcut in
// the user's Recent folder and the program's Jump List. List returns
// ErrUnsupported.
//
// # macOS
//
// Add calls noteNewRecentDocumentURL: on the shared NSDocumentController
// (AppKit, through sys/objc), which is what fills the app's "Open Recent"
// menu and the Dock's recent items. AppKit wants that call on the main
// thread: Add makes it directly when it runs there and otherwise queues
// it to the main thread without waiting, so the entry appears once the
// app's main run loop runs (never, in a program that does not run one).
// List returns ErrUnsupported.
//
// # Status
//
// Experimental: on Linux, the list was written and read side by side with
// GTK 4.14's GtkRecentManager and KDE Frameworks 5.115's KRecentDocument
// (names with spaces, % # ? quotes, brackets, emoji, a newline and bytes
// that are not UTF-8, groups, titles, the private flag, both writing at
// once), but not on a running GNOME or Plasma desktop. The Windows and
// macOS Add are written to their documentation and compile-checked, but
// have not been run on a real Windows or macOS machine (the tests skip
// them there). On other systems Add and List return an error matching
// ErrUnsupported.
package recent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Errors returned by the package; other failures are returned as they
// come, wrapped with the package name, so errors.Is(err, fs.ErrNotExist)
// and fs.ErrPermission work as usual.
var (
	// ErrUnsupported means this system has no recent-files list the
	// package can use for the call. It matches errors.ErrUnsupported too.
	ErrUnsupported = fmt.Errorf("recent: %w", errors.ErrUnsupported)

	// ErrTooLarge means a recently-used.xbel file or MRU file is larger
	// than the limit for it.
	ErrTooLarge = errors.New("recent: file too large")
)

// Options describe the use of a file that Add records. A nil *Options
// means all defaults. Only the recently-used.xbel list (Linux and the
// BSDs, and type XBEL) records them; Windows and macOS keep only the
// file.
type Options struct {
	// AppName names the application in the entry, as GTK does with the
	// program name ("gedit"). Zero means the base name of os.Args[0]
	// without an ".exe".
	AppName string

	// AppExec is the command line that opens the file with the
	// application, with %u for the file's URI or %f for its path, as in
	// a .desktop file's Exec key. Zero means "'<AppName> %u'", which is
	// what GTK writes.
	AppExec string

	// MIMEType is the file's MIME type. Zero means the type the system
	// tells for the file (sys/mimeinfo, by name and content, as GTK and
	// KDE record it: "inode/directory" for a folder,
	// "application/x-zerosize" for an empty file), else one for its
	// extension, or "application/octet-stream".
	MIMEType string

	// Groups are added to the entry's groups (GTK's "groups", such as
	// "Graphics"). Zero means none are added.
	Groups []string

	// Private sets the entry's private flag: a hint that only the
	// applications listed in the entry should show it. False leaves an
	// existing entry's flag as it is.
	Private bool
}

// Item is an entry of the recent-files list.
type Item struct {
	// URI is the entry's URI, usually "file:///...".
	URI string
	// Path is the local file the URI names, or "" when it is not a
	// file: URI on this machine.
	Path string
	// Title and Description are optional texts some programs set.
	Title, Description string
	// MIMEType is the file's MIME type, or "" when the entry has none.
	MIMEType string
	// Added, Modified and Visited are when the entry was added, last
	// changed and last used. A time the file does not give is zero.
	Added, Modified, Visited time.Time
	// Apps are the applications that used the file.
	Apps []App
	// Groups are the entry's groups.
	Groups []string
	// Private is the entry's private flag: a hint that only the
	// applications in Apps should show it.
	Private bool
}

// App is an application's use of a file, in an Item.
type App struct {
	// Name is the application's name, and Exec the command line that
	// opens the file with it.
	Name, Exec string
	// Count is how many times the application recorded the file.
	Count int
	// Modified is when it last did.
	Modified time.Time
}

// Add adds the file or folder at path to the desktop's recent-files list,
// or marks it used again if it is already there. ctx bounds the wait for
// another program holding the list's lock on Linux and the BSDs; if ctx
// is already done Add returns its error and does nothing. A path that
// does not exist gives an error matching fs.ErrNotExist. Add is safe for
// concurrent use.
func Add(ctx context.Context, path string, o *Options) error {
	abs, fi, err := check(ctx, path)
	if err != nil {
		return err
	}
	return addDesktop(ctx, abs, fi, o)
}

// List returns the desktop's recent-files list, most recently changed
// first, including entries marked Private. It returns ErrUnsupported on
// Windows and macOS, and an empty list when the list does not exist yet.
func List(ctx context.Context) ([]Item, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("recent: %w", err)
	}
	return listDesktop(ctx)
}

// check validates path and returns it made absolute, with its FileInfo.
func check(ctx context.Context, path string) (string, os.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, fmt.Errorf("recent: %w", err)
	}
	if path == "" {
		return "", nil, errors.New("recent: empty path")
	}
	if strings.IndexByte(path, 0) >= 0 {
		return "", nil, fmt.Errorf("recent: %q: path contains NUL", path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", nil, fmt.Errorf("recent: %s: %w", path, err)
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return "", nil, fmt.Errorf("recent: %w", err)
	}
	return abs, fi, nil
}
