//go:build linux

package trash

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radlib/sys/sandbox"
)

const (
	portalName  = "org.freedesktop.portal.Desktop"
	portalPath  = "/org/freedesktop/portal/desktop"
	portalIface = "org.freedesktop.portal.Trash"

	// oPath is O_PATH, the same on every Linux architecture; package
	// syscall lacks it on 386, amd64 and arm.
	oPath = 0x200000

	// portalTimeout bounds the whole portal exchange, including D-Bus
	// activation of the portal service, when the caller's context has no
	// deadline.
	portalTimeout = 2 * time.Minute
)

// sandboxed reports whether the program runs inside Flatpak or belongs to
// a Snap, classic ones too, whose launchers may move $XDG_DATA_HOME. The
// sandbox's $XDG_DATA_HOME is private to the app, so its Trash is one no
// file manager shows; the Trash portal is used instead.
func sandboxed() bool { return sandbox.Flatpak() || sandbox.Snap() }

// movePortal trashes abs through the org.freedesktop.portal.Trash
// portal on the session bus.
func movePortal(ctx context.Context, abs string) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, portalTimeout)
		defer cancel()
	}
	bus, err := dbus.SessionClientContext(ctx)
	if err != nil {
		cerr := ctx.Err()
		if d, ok := ctx.Deadline(); cerr == nil && ok && !time.Now().Before(d) {
			// The connection's own timer, set from ctx's deadline, can
			// go off a moment before ctx says that it has ended.
			cerr = context.DeadlineExceeded
		}
		if cerr != nil {
			// Not ErrNoTrash, which has apps offer to delete for good.
			return fmt.Errorf("trash: %s: %w (portal: %v)", abs, cerr, err)
		}
		return fmt.Errorf("trash: %s: %w (portal: %v)", abs, ErrNoTrash, err)
	}
	defer bus.Close()
	return trashPortal(ctx, bus, abs)
}

// trashPortal asks the Trash portal on bus to trash abs. TrashFile takes
// a file descriptor and returns 1 on success, 0 on failure. The portal
// refuses an O_PATH descriptor opened with O_NOFOLLOW (it resolves the
// descriptor to its target), so the item is first opened with
// O_PATH|O_NOFOLLOW, checked not to be a symbolic link, and then reopened
// through /proc/self/fd, which yields the same file without O_NOFOLLOW and
// without a window in which the path could be swapped for a link. Flatpak
// apps may pass O_PATH; other sandboxes (Snap) may not, so a regular file
// is tried again opened read-write, which the portal accepts as proof of
// write access. A folder has no such second form.
func trashPortal(ctx context.Context, bus *dbus.Client, abs string) error {
	if base := filepath.Base(abs); base == "/" || base == "." {
		return fmt.Errorf("trash: %s: cannot trash the root folder", abs)
	}
	fd, err := syscall.Open(abs, oPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("trash: %w", &os.PathError{Op: "open", Path: abs, Err: err})
	}
	item := os.NewFile(uintptr(fd), abs)
	defer item.Close()
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return fmt.Errorf("trash: %w", &os.PathError{Op: "fstat", Path: abs, Err: err})
	}
	switch st.Mode & syscall.S_IFMT {
	case syscall.S_IFLNK:
		// The portal follows the descriptor to the link's target and would
		// trash that instead.
		return fmt.Errorf("trash: %s: %w (the trash portal cannot trash a symbolic link)", abs, ErrNoTrash)
	case syscall.S_IFDIR, syscall.S_IFREG:
	default:
		return fmt.Errorf("trash: %s: %w (the trash portal takes only files and folders)", abs, ErrNoTrash)
	}

	self := "/proc/self/fd/" + strconv.Itoa(fd)
	modes := []int{oPath}
	if st.Mode&syscall.S_IFMT == syscall.S_IFREG {
		modes = append(modes, syscall.O_RDWR|syscall.O_NOCTTY)
	}
	var last error
	for _, mode := range modes {
		h, err := syscall.Open(self, mode|syscall.O_CLOEXEC, 0)
		if err != nil {
			last = err
			continue
		}
		f := os.NewFile(uintptr(h), abs)
		vs, err := bus.Call(ctx, portalName, portalPath, portalIface, "TrashFile", "h", f)
		f.Close()
		if err != nil {
			last = err
			if ctx.Err() != nil {
				break
			}
			continue
		}
		if len(vs) == 1 && vs[0] == uint32(1) {
			return nil
		}
		last = fmt.Errorf("TrashFile returned %v", vs)
	}
	if cerr := ctx.Err(); cerr != nil {
		// The call may have been in flight when ctx ended, so the item may
		// or may not have been trashed.
		return fmt.Errorf("trash: %s: %w (portal: %v; the item may or may not have been moved)", abs, cerr, last)
	}
	return fmt.Errorf("trash: %s: %w (portal: %v)", abs, ErrNoTrash, last)
}
