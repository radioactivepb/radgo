//go:build unix

package service

import (
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"syscall"
)

// adminGID is the macOS admin group. Its members can become root anyway,
// and /Applications is writable by it.
const adminGID = 80

// maxSymlinks bounds symbolic links followed while checking a path, as
// the kernel's own limit (40) does.
const maxSymlinks = 40

// checkExecSafe returns nil when only root (and on macOS the admin group)
// can change the program at path: the file and every folder on the way
// to it, including the folders that hold any symbolic link followed, are
// owned by root and not writable by group or others. Otherwise it
// returns an error wrapping ErrUnsafeExec that names the first unsafe
// item.
func checkExecSafe(path string) error {
	return checkPathSafe(path, runtime.GOOS == "darwin")
}

func checkPathSafe(path string, allowAdmin bool) error {
	if !strings.HasPrefix(path, "/") {
		return fmt.Errorf("%w: %s is not an absolute path", ErrUnsafeExec, path)
	}
	if err := checkItemSafe("/", allowAdmin); err != nil {
		return err
	}
	// todo holds the components still to walk; cur is a resolved folder
	// whose own chain has been checked.
	todo := splitPath(path)
	cur := "/"
	links := 0
	for len(todo) > 0 {
		name := todo[0]
		todo = todo[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			cur = parentDir(cur)
			continue
		}
		next := joinPath(cur, name)
		fi, err := os.Lstat(next)
		if err != nil {
			return fmt.Errorf("service: checking the program: %w", err)
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			// The link lives in cur, which is checked, so only root can
			// change it; its target is walked like the rest of the path.
			links++
			if links > maxSymlinks {
				return fmt.Errorf("service: checking the program: %s: too many symbolic links", path)
			}
			t, err := os.Readlink(next)
			if err != nil {
				return fmt.Errorf("service: checking the program: %w", err)
			}
			if strings.HasPrefix(t, "/") {
				cur = "/"
			}
			todo = append(splitPath(t), todo...)
			continue
		}
		if err := checkInfoSafe(next, fi, allowAdmin); err != nil {
			return err
		}
		if !fi.IsDir() && !onlyDots(todo) {
			return fmt.Errorf("service: checking the program: %s is not a folder", next)
		}
		cur = next
	}
	if fi, err := os.Lstat(cur); err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("service: checking the program: %s is not a regular file", path)
	}
	return nil
}

func onlyDots(s []string) bool {
	for _, x := range s {
		if x != "" && x != "." {
			return false
		}
	}
	return true
}

func checkItemSafe(p string, allowAdmin bool) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return fmt.Errorf("service: checking the program: %w", err)
	}
	return checkInfoSafe(p, fi, allowAdmin)
}

func checkInfoSafe(p string, fi fs.FileInfo, allowAdmin bool) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("%w: cannot read the owner of %s", ErrUnsafeExec, p)
	}
	return modeSafe(p, uint32(st.Uid), uint32(st.Gid), fi.Mode(), allowAdmin)
}

// modeSafe is the ownership rule: owner root, no write for others, and
// no write for the group unless allowAdmin and the group is admin.
func modeSafe(p string, uid, gid uint32, mode fs.FileMode, allowAdmin bool) error {
	switch {
	case uid != 0:
		return fmt.Errorf("%w: %s is owned by user %d, not root", ErrUnsafeExec, p, uid)
	case mode&0o002 != 0:
		return fmt.Errorf("%w: %s is writable by all users", ErrUnsafeExec, p)
	case mode&0o020 != 0 && !(allowAdmin && gid == adminGID):
		return fmt.Errorf("%w: %s is writable by group %d", ErrUnsafeExec, p, gid)
	}
	return nil
}

func splitPath(p string) []string { return strings.Split(p, "/") }

func joinPath(dir, name string) string {
	if dir == "/" {
		return "/" + name
	}
	return dir + "/" + name
}

func parentDir(p string) string {
	i := strings.LastIndexByte(p, '/')
	if i <= 0 {
		return "/"
	}
	return p[:i]
}
