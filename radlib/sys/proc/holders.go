package proc

import "context"

// Holder is a process that holds something below a folder, as Holders
// found it.
//
// Experimental: may change in a later version.
type Holder struct {
	Process
	// Paths are what the process holds: absolute paths with links
	// resolved, sorted, without duplicates. Each is below the folder
	// given to Holders or is that folder itself.
	Paths []string
}

// Holders returns the processes that hold something below the folder
// dir, in PID order: an open file or folder, a working directory, or a
// memory-mapped file (a running program and its libraries are among
// them). It answers what keeps a folder busy, to tell the user before it
// is moved or removed. A working directory or open descriptor that is
// dir itself counts too. When dir is a file, the processes that have it
// open or mapped are returned.
//
// Only the caller's own processes are looked at: those with the caller's
// effective user ID. Other users' processes, the administrator's
// included, are neither listed nor counted by complete, and root sees
// only root's. The calling process is left out.
//
// complete is false when one of the caller's processes could not be
// read, so there may be holders that are not listed; on Linux that is
// usual for a program that made itself non-dumpable, such as ssh-agent.
// complete true means that all of them were read, not that dir is free:
// processes come and go, and other users' are not looked at.
//
// Links in dir are resolved first, as the system reports resolved paths.
// On Linux the " (deleted)" the kernel adds to the path of a removed
// file is stripped, and a process in a container or sandbox with mounts
// of its own is matched by the path that it sees. On macOS dir is
// matched as the system spells it, so its case need not be right on a
// volume that ignores case, and a path longer than 1023 bytes is not
// reported by the system and so is missed.
//
// Holders returns an error matching fs.ErrNotExist when dir does not
// exist, an error wrapping ctx.Err() if ctx ends first, and on Windows
// and other systems an error matching ErrUnsupported (and so
// errors.ErrUnsupported). holders is nil with an error.
//
// Experimental: may change in a later version.
func Holders(ctx context.Context, dir string) (holders []Holder, complete bool, err error) {
	return findHolders(ctx, dir)
}
