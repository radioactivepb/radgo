//go:build unix

package lsp

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// planted reports whether the marker name in dir may be there to mislead:
// another user could put it there, and did.
func planted(dir, name string) bool {
	d, err := os.Stat(dir)
	if err != nil {
		return true
	}
	m, err := os.Lstat(filepath.Join(dir, name)) // of a link, who made it
	if err != nil {
		return true
	}
	ds, ok1 := d.Sys().(*syscall.Stat_t)
	ms, ok2 := m.Sys().(*syscall.Stat_t)
	return ok1 && ok2 && plantedBy(d.Mode(), ds.Uid, ms.Uid, uint32(os.Geteuid()))
}

// plantedBy is planted for a folder of the given mode and owner, a marker
// of the user marker, and this user me.
func plantedBy(dir fs.FileMode, owner, marker, me uint32) bool {
	const others = 0o002 // may write
	return dir.Perm()&others != 0 && marker != me && marker != 0 && marker != owner
}
