// Package sharedir has the rule for files in a shared folder, one with the
// sticky bit that others may write to, such as /tmp: only what the
// process's own user, the folder's owner or root put there is used.
//
// It follows Linux's fs.protected_symlinks and fs.protected_regular
// settings, which do not cover a link that a program reads and resolves
// itself, and which other systems do not have. (The kernel does not except
// root, and for links it looks only at folders that everyone may write
// to.) In a folder without the sticky bit, whoever may write to it can
// replace every file in it anyway.
// Where files have no numeric owner, as on Windows, nothing is refused.
package sharedir

import (
	"io/fs"
	"os"
)

// ForeignIn reports whether a file of user uid in a folder with the mode
// and owner given is to be refused to a process of user euid.
func ForeignIn(folder fs.FileMode, folderUID, uid, euid int) bool {
	return shared(folder) && uid != euid && uid != folderUID && uid != 0
}

func shared(folder fs.FileMode) bool {
	return folder&fs.ModeSticky != 0 && folder&0o022 != 0
}

// Is reports whether dir is a folder where ForeignIn can hold.
func Is(dir string) bool {
	di, err := os.Stat(dir)
	return err == nil && shared(di.Mode())
}

// Foreign reports whether fi, a file or (from os.Lstat) a link in dir, is
// another user's in the sense of ForeignIn. A link is judged by its own
// owner, not by what it points at.
func Foreign(dir string, fi fs.FileInfo) bool {
	di, err := os.Stat(dir)
	if err != nil {
		return false
	}
	folderUID, _, ok1 := OwnerAndLinks(di)
	uid, _, ok2 := OwnerAndLinks(fi)
	return ok1 && ok2 && ForeignIn(di.Mode(), folderUID, uid, os.Geteuid())
}
