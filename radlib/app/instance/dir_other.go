//go:build !windows

package instance

import "git.radon.win/radon/radgo/radlib/sys/dirs"

// userDir is the folder for the files when Options.Dir is empty.
func userDir() (string, error) {
	d := dirs.Default()
	// XDG_RUNTIME_DIR may be another user's, as under "sudo -E", where a
	// normal program could plant files for one that runs as root. The
	// specification wants it owned by this user, so use it only then.
	if rd, ok := d.RuntimeDir(); ok && ownDir(rd) {
		return rd, nil
	}
	// The fallback lives in the shared temporary directory under a name
	// anyone can guess, so it must be checked: in a directory another user
	// made, they could read what later launches send, talk to the
	// instance, or make the lock file a link to one of our files.
	return dirs.EnsurePrivate(d.TempRuntimeDir(""))
}

// elevated is for Windows, where one user runs programs with and without
// administrator rights. Elsewhere root is a user of its own.
func elevated() bool { return false }
