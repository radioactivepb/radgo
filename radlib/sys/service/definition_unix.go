//go:build linux || darwin

package service

import (
	"os"
	"path/filepath"
)

// chownSystem gives a new System definition to root. Tests that run as a
// normal user replace it.
var chownSystem = func(f *os.File) error { return f.Chown(0, 0) }

// writeDefinition replaces a unit file or plist atomically. The new file
// is written to a temporary file in the same folder, given owner root
// (System scope) and mode 0644 there, and then renamed over the old one,
// so no other user can open or change it at any point, whoever owned the
// old file. launchd also ignores a daemon plist that others can write.
// The caller has refused a symbolic link at path.
func writeDefinition(path string, data []byte, scope Scope) (err error) {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return fileErr(err)
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if scope == System {
		if err := chownSystem(f); err != nil {
			return fileErr(err)
		}
	}
	if err := f.Chmod(0o644); err != nil {
		return fileErr(err)
	}
	if _, err := f.Write(data); err != nil {
		return fileErr(err)
	}
	if err := f.Sync(); err != nil {
		return fileErr(err)
	}
	if err := f.Close(); err != nil {
		return fileErr(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fileErr(err)
	}
	if d, err := os.Open(dir); err == nil {
		d.Sync() // the rename on disk; best effort
		d.Close()
	}
	return nil
}
