package elevate

import (
	"fmt"
	"io/fs"
	"path"
)

// unixStat is what the Unix secure-location check reads about one path,
// with Lstat (links are not followed).
type unixStat struct {
	Mode fs.FileMode
	UID  uint32
}

// unixMount is what it reads about the file system a path is on.
type unixMount struct {
	NoSUID bool // mounted nosuid: udisks loop and FUSE user mounts
	FUSE   bool
	Remote bool // macOS: not MNT_LOCAL, a network volume
	// macOS: MNT_IGNORE_OWNERSHIP, and the mount's owner.
	IgnoreOwnership bool
	OwnerUID        int
}

// unixFS reads the system for the check; tests give a fake table.
type unixFS interface {
	lstat(p string) (unixStat, error)
	statfs(p string) (unixMount, error)
	// acl reads p's access list on macOS, of p itself if it is a link.
	// It is nil on Linux, where the mode's group bits cap every entry
	// of a POSIX ACL.
	acl(p string) ([]macACE, error)
}

// checkUnix is the secure-location rule for Linux and macOS (design
// section 3 rule 2, SR0 I5). p must already have its symlinks resolved.
// p must be a regular file owned by root, without setuid or setgid, not
// writable by group or others, on a file system that is not nosuid,
// FUSE or ownership-ignoring; and every folder up to / must be a real
// folder (not a link) owned by root and not writable by group or others
// (a world-writable folder is refused even with the sticky bit). On
// macOS no access list on the way may let anyone but root change
// anything, and the file must not be on a network volume.
// setuidOK allows setuid and setgid on the file itself: pkexec's own
// binary is checked with it.
func checkUnix(fsys unixFS, p string, setuidOK bool) error {
	if !path.IsAbs(p) || path.Clean(p) != p {
		return &PathError{p, "not a clean absolute path"}
	}
	st, err := fsys.lstat(p)
	if err != nil {
		return &PathError{p, err.Error()}
	}
	switch {
	case st.Mode&fs.ModeSymlink != 0:
		return &PathError{p, "is a symbolic link (changed while being checked)"}
	case !st.Mode.IsRegular():
		return &PathError{p, "not a regular file"}
	case st.Mode&(fs.ModeSetuid|fs.ModeSetgid) != 0 && !setuidOK:
		return &PathError{p, "has setuid or setgid set"}
	}
	if err := checkOwner(fsys, p, st); err != nil {
		return err
	}
	if err := checkMount(fsys, p); err != nil {
		return err
	}
	return checkFolders(fsys, path.Dir(p))
}

// checkUnixFolder is the rule for a folder.
func checkUnixFolder(fsys unixFS, p string) error {
	if !path.IsAbs(p) || path.Clean(p) != p {
		return &PathError{p, "not a clean absolute path"}
	}
	if err := checkFolders(fsys, p); err != nil {
		return err
	}
	return checkMount(fsys, p)
}

func checkMount(fsys unixFS, p string) error {
	m, err := fsys.statfs(p)
	if err != nil {
		return &PathError{p, "file system: " + err.Error()}
	}
	switch {
	case m.NoSUID:
		return &PathError{p, "on a nosuid mount (a user mount)"}
	case m.FUSE:
		return &PathError{p, "on a FUSE mount"}
	case m.Remote:
		return &PathError{p, "on a network volume"}
	case m.IgnoreOwnership:
		return &PathError{p, "on a mount that ignores ownership"}
	case m.OwnerUID != 0:
		return &PathError{p, fmt.Sprintf("on a mount owned by uid %d", m.OwnerUID)}
	}
	return nil
}

// checkFolders checks dir and every folder above it.
func checkFolders(fsys unixFS, dir string) error {
	for ; ; dir = path.Dir(dir) {
		st, err := fsys.lstat(dir)
		if err != nil {
			return &PathError{dir, err.Error()}
		}
		if st.Mode&fs.ModeSymlink != 0 {
			return &PathError{dir, "is a symbolic link (changed while being checked)"}
		}
		if !st.Mode.IsDir() {
			return &PathError{dir, "not a folder"}
		}
		if err := checkOwner(fsys, dir, st); err != nil {
			return err
		}
		if dir == "/" {
			return nil
		}
	}
}

func checkOwner(fsys unixFS, p string, st unixStat) error {
	if st.UID != 0 {
		return &PathError{p, fmt.Sprintf("owned by uid %d", st.UID)}
	}
	if st.Mode.Perm()&0o020 != 0 {
		return &PathError{p, "writable by its group"}
	}
	if st.Mode.Perm()&0o002 != 0 {
		return &PathError{p, "writable by everyone"}
	}
	aces, err := fsys.acl(p)
	if err != nil {
		return &PathError{p, "access list: " + err.Error()}
	}
	if reason := checkMacACL(aces); reason != "" {
		return &PathError{p, reason}
	}
	return nil
}
