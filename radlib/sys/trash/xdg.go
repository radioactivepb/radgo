//go:build unix && !darwin

package trash

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/sys/dirs"
)

// maxTries bounds the search for a free name in a trash folder.
const maxTries = 100000

// testHookBeforeRename, when set by a test, runs just before the item is
// renamed into files/.
var testHookBeforeRename func(dst string)

// nameMax is the longest file name most file systems allow, in bytes.
const nameMax = 255

func move(ctx context.Context, abs string) error {
	if sandboxed() {
		return movePortal(ctx, abs)
	}
	return moveXDG(abs, dirs.Default().DataHome(), os.Getuid(), time.Now())
}

// moveXDG trashes abs (absolute, existing) following the freedesktop.org
// Trash specification, with dataHome as $XDG_DATA_HOME.
func moveXDG(abs, dataHome string, uid int, now time.Time) error {
	base := filepath.Base(abs)
	if base == "/" || base == "." {
		return fmt.Errorf("trash: %s: cannot trash the root folder", abs)
	}
	// Resolve the folder the item is in, so the walk up to the mount point
	// follows the real folders, not a symbolic link into another drive.
	// The item itself is not resolved: a link is trashed as a link.
	parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return fmt.Errorf("trash: %w", err)
	}
	abs = filepath.Join(parent, base)
	dev, err := devOf(parent)
	if err != nil {
		return fmt.Errorf("trash: %w", err)
	}

	if dataHome != "" {
		if hdev, err := devOfNearest(dataHome); err == nil && hdev == dev {
			t := filepath.Join(dataHome, "Trash")
			if err := os.MkdirAll(t, 0o700); err != nil {
				return fmt.Errorf("trash: home trash: %w", err)
			}
			if real, err := filepath.EvalSymlinks(t); err == nil {
				t = real
			}
			return toTrash(abs, t, "", now)
		}
	}

	top, err := topdir(parent, dev)
	if err != nil {
		return fmt.Errorf("trash: %w", err)
	}
	t, err := topTrash(top, uid)
	if err != nil {
		return fmt.Errorf("trash: %s: %w (%v)", abs, ErrNoTrash, err)
	}
	return toTrash(abs, t, top, now)
}

// devOf returns the device number of the file system holding p.
func devOf(p string) (uint64, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return 0, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("cannot read the device of %s", p)
	}
	return uint64(st.Dev), nil
}

// devOfNearest returns the device of p, or of its nearest existing
// ancestor when p does not exist yet (the trash would be created there).
func devOfNearest(p string) (uint64, error) {
	p = filepath.Clean(p)
	for {
		d, err := devOf(p)
		if err == nil || !errors.Is(err, os.ErrNotExist) {
			return d, err
		}
		up := filepath.Dir(p)
		if up == p {
			return 0, err
		}
		p = up
	}
}

// topdir returns the mount point of the file system holding dir (dev),
// found by walking up until the device changes.
func topdir(dir string, dev uint64) (string, error) {
	for {
		up := filepath.Dir(dir)
		if up == dir {
			return dir, nil
		}
		d, err := devOf(up)
		if err != nil {
			return "", err
		}
		if d != dev {
			return dir, nil
		}
		dir = up
	}
}

// topTrash returns the trash folder for the file system mounted at top:
// $top/.Trash/$uid when $top/.Trash is a sticky folder that is not a
// symbolic link and belongs to root or uid (method 1), else $top/.Trash-$uid (method 2), creating it
// when missing.
func topTrash(top string, uid int) (string, error) {
	u := strconv.Itoa(uid)
	admin := filepath.Join(top, ".Trash")
	if fi, err := os.Lstat(admin); err == nil && fi.IsDir() && fi.Mode()&os.ModeSticky != 0 && adminOwned(fi, uid) {
		if t := filepath.Join(admin, u); ownDir(t, uid) == nil {
			return t, nil
		}
	}
	t := filepath.Join(top, ".Trash-"+u)
	if err := ownDir(t, uid); err != nil {
		return "", err
	}
	return t, nil
}

// adminOwned reports whether $topdir/.Trash belongs to root or to uid.
// The specification only asks for the sticky bit, but on a file system
// where anyone may create folders at the top (a /tmp on tmpfs, a shared
// data drive) another user could make a sticky .Trash; as its owner they
// may rename the $uid folder inside it and put a link in its place
// between the checks and the rename, redirecting the item into a folder
// they control. Such a .Trash is skipped for $topdir/.Trash-$uid.
func adminOwned(fi os.FileInfo, uid int) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && (st.Uid == 0 || int64(st.Uid) == int64(uid))
}

// ownDir creates dir (mode 0700) if missing and checks that it is a real
// folder, not a symbolic link, owned by uid.
func ownDir(dir string, uid int) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a folder", dir)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int64(st.Uid) != int64(uid) {
		return fmt.Errorf("%s belongs to another user", dir)
	}
	return nil
}

// subdir creates t/name (mode 0700) if missing and checks it is a folder
// and not a symbolic link.
func subdir(t, name string) (string, error) {
	d := filepath.Join(t, name)
	if err := os.Mkdir(d, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	fi, err := os.Lstat(d)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s is not a folder", d)
	}
	return d, nil
}

// within reports whether p is dir or inside it.
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// toTrash moves abs into the trash folder t. top is the mount point for a
// $topdir trash, whose .trashinfo paths are written relative to it, or ""
// for the home trash (absolute paths).
func toTrash(abs, t, top string, now time.Time) error {
	if within(abs, t) {
		return fmt.Errorf("trash: %s is in the trash already", abs)
	}
	if within(t, abs) {
		return fmt.Errorf("trash: %s holds the trash folder %s", abs, t)
	}
	files, err := subdir(t, "files")
	if err != nil {
		return fmt.Errorf("trash: %w", err)
	}
	info, err := subdir(t, "info")
	if err != nil {
		return fmt.Errorf("trash: %w", err)
	}

	orig := abs
	if top != "" {
		if rel, err := filepath.Rel(top, abs); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			orig = rel
		}
	}
	content := "[Trash Info]\nPath=" + escapePath(orig) +
		"\nDeletionDate=" + now.Format("2006-01-02T15:04:05") + "\n"

	base := filepath.Base(abs)
	for i := 1; i <= maxTries; i++ {
		name := trashName(base, i)
		infoPath := filepath.Join(info, name+".trashinfo")
		f, err := os.OpenFile(infoPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("trash: %w", err)
		}
		// An entry in files/ without its .trashinfo (left by a crash or
		// another program) keeps its name too: rename would replace it.
		dst := filepath.Join(files, name)
		if _, err := os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
			f.Close()
			os.Remove(infoPath)
			if err != nil {
				return fmt.Errorf("trash: %w", err)
			}
			continue
		}
		_, werr := f.WriteString(content)
		if err := f.Close(); werr == nil {
			werr = err
		}
		if werr != nil {
			os.Remove(infoPath)
			return fmt.Errorf("trash: %w", werr)
		}
		if testHookBeforeRename != nil {
			testHookBeforeRename(dst)
		}
		if err := rename(abs, dst); err != nil {
			os.Remove(infoPath)
			if errors.Is(err, syscall.EEXIST) {
				// dst appeared after the Lstat above (a program that
				// does not reserve a .trashinfo first) and was kept.
				continue
			}
			if errors.Is(err, syscall.EXDEV) {
				// Same device number, different mount (a bind mount):
				// the trash cannot be reached without copying.
				return fmt.Errorf("trash: %s: %w (%v)", abs, ErrNoTrash, err)
			}
			return fmt.Errorf("trash: %w", err)
		}
		return nil
	}
	return fmt.Errorf("trash: %s: no free name in %s", abs, files)
}

// rename renames src to dst without replacing an existing dst where the
// system allows it (renameat2 RENAME_NOREPLACE on Linux), and otherwise
// with os.Rename, which refuses to replace a folder but replaces a file.
func rename(src, dst string) error {
	if ok, err := renameNoReplace(src, dst); ok {
		return err
	}
	return os.Rename(src, dst)
}

// trashName returns the name for the i-th try (1 is the name itself,
// then "name.2", "name.3", ...), shortened so that name.trashinfo fits
// the 255-byte limit.
func trashName(base string, i int) string {
	suffix := ""
	if i > 1 {
		suffix = "." + strconv.Itoa(i)
	}
	limit := nameMax - len(".trashinfo") - len(suffix)
	if len(base) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(base[cut]) {
			cut-- // do not split a UTF-8 sequence
		}
		base = base[:cut]
	}
	return base + suffix
}

// escapePath percent-encodes p as the Trash specification asks (like a
// URL path, RFC 2396): every byte but unreserved characters and '/'.
func escapePath(p string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		c := p[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' ||
			c == '-' || c == '_' || c == '.' || c == '~' || c == '/' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}
