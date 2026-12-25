// Package trash moves files and folders to the system's trash (the Trash
// on Linux, the BSDs and macOS, the Recycle Bin on Windows), so the user
// can restore them, instead of deleting them with os.Remove.
//
//	if err := trash.Move(ctx, "/home/me/old-report.pdf"); err != nil {
//		if errors.Is(err, trash.ErrNoTrash) {
//			// This drive has no trash: ask before deleting for good.
//		}
//		return err
//	}
//
// Move never deletes anything. When the item cannot go to a trash it
// returns an error and leaves the item where it is; the program decides
// whether to ask the user about deleting it for good. A symbolic link is
// moved itself, not the item it points to.
//
// # Linux and the BSDs
//
// Move follows the freedesktop.org Trash specification 1.0. An item on
// the same file system as $XDG_DATA_HOME (default ~/.local/share) goes to
// the home trash, $XDG_DATA_HOME/Trash. An item on another file system
// goes to the trash at the top of that file system: $topdir/.Trash/$uid
// when the administrator made $topdir/.Trash a sticky folder (not a
// symbolic link, owned by root or the user), otherwise $topdir/.Trash-$uid. Trash folders Move
// creates are private to the user (mode 0700); a $topdir trash folder that
// is a symbolic link or belongs to another user is not used. Move writes
// the item's .trashinfo file first, created exclusively (O_EXCL), with the
// original path percent-encoded (relative to $topdir for a $topdir
// trash) and the deletion time in local time, and then renames the item
// into files/; on Linux the rename uses renameat2 RENAME_NOREPLACE, so an
// entry another program puts at that name meanwhile is never replaced
// (where the kernel or file system lacks it, a plain rename is used).
// When the name is taken, it tries "name.2", "name.3", and so on; names
// are shortened to fit the 255-byte limit. File managers such
// as Nautilus, Dolphin and Thunar show and restore these items. The
// directorysizes cache of the specification is not written (it is
// optional).
//
// Inside a Flatpak or Snap sandbox (/.flatpak-info exists, or the
// program's executable is inside $SNAP; a $SNAP inherited from another
// program does not count) the app's $XDG_DATA_HOME is private, so its Trash is one no file
// manager shows. There Move calls TrashFile on the
// org.freedesktop.portal.Trash portal over the session bus instead,
// passing the item opened by file descriptor. Anything but success from
// the portal (no session bus, no portal, a refusal) gives ErrNoTrash. If
// ctx ends first, the error matches ctx.Err() and not ErrNoTrash, and the
// item may or may not have been moved. The
// portal resolves the descriptor to the file it names, so it cannot trash
// a symbolic link itself: Move returns ErrNoTrash for a link in a
// sandbox. A Snap app (which may not pass O_PATH descriptors) can trash
// files it may write but not folders.
//
// # Windows
//
// Move uses the shell's IFileOperation with FOFX_RECYCLEONDELETE and no
// user interface. Where the shell would delete the item for good instead
// of recycling it (a network share, a removable drive without a Recycle
// Bin, an item larger than the bin's limit), Move stops the operation and
// returns ErrNoTrash. It initialises COM (apartment threaded) on a locked
// OS thread for the call.
//
// # macOS
//
// Move calls NSFileManager trashItemAtURL:resultingItemURL:error: through
// sys/objc, which moves the item to the Trash of its volume. A volume
// without a Trash gives ErrNoTrash.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// The freedesktop.org implementation is tested on Linux
// (home trash, $topdir trash rules, collisions, encoding); the sandbox
// route is tested against a fake portal only, not in a real Flatpak or
// Snap. No test of this package runs the Windows or macOS implementation.
// Both were run on real machines with this version: a file and a folder
// went to the Recycle Bin and came back from there to where they were, and
// they went to the Finder's Trash (Put Back was last tried with 0.2). On GitHub's
// Macs, app/install's end-to-end test moves an app bundle to the Trash.
// On other systems Move returns an error matching ErrUnsupported.
package trash

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Errors that Move can return; other failures are returned as they come,
// wrapped with the package name and path, so errors.Is(err,
// fs.ErrNotExist) and fs.ErrPermission work as usual.
var (
	// ErrNoTrash means the item's drive or file system has no usable
	// trash, so it could only be deleted for good. The item is unchanged.
	ErrNoTrash = errors.New("trash: no trash for this item")

	// ErrUnsupported means this system has no trash Move knows of. It
	// matches errors.ErrUnsupported too.
	ErrUnsupported = fmt.Errorf("trash: %w", errors.ErrUnsupported)
)

// Move moves the file, folder or symbolic link at path to the system's
// trash. A relative path is taken relative to the working directory. Move
// never deletes: on any failure the item stays where it was and the error
// says why; only when ctx ends during the portal call of a sandbox may it
// have been moved all the same. An item that does not exist gives an error matching
// fs.ErrNotExist; a drive without a trash gives ErrNoTrash.
//
// ctx bounds the wait for another process: the portal call in a Flatpak
// or Snap sandbox, which may start the portal service and so take a
// while. Without a deadline in ctx that call gets a 2-minute limit, after
// which the error matches context.DeadlineExceeded. If
// ctx is already done, Move returns its error and does nothing. The
// local rename on Linux and the BSDs and the shell calls on Windows and
// macOS cannot be interrupted once started, so ctx is checked before
// them (on Windows also before the shell is asked to run the operation);
// an item is never left half moved.
//
// Move is safe for concurrent use. On Windows it may take a while for a
// large folder and should not run on a goroutine that runs a window's
// message loop.
func Move(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("trash: %w", err)
	}
	if path == "" {
		return errors.New("trash: empty path")
	}
	if strings.IndexByte(path, 0) >= 0 {
		return fmt.Errorf("trash: %q: path contains NUL", path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("trash: %s: %w", path, err)
	}
	if _, err := os.Lstat(abs); err != nil {
		return fmt.Errorf("trash: %w", err)
	}
	if err := move(ctx, abs); err != nil {
		return err
	}
	return nil
}
