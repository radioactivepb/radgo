package fswatch

import "os"

// The kqueue backend's table of descriptors, kept here without kqueue
// calls so that its bookkeeping is tested on every system.

// watched is a descriptor of the kqueue backend.
type watched struct {
	f     *os.File
	id    fileID          // the identity the scan gave the path when opened; zero if unknown
	roots map[string]bool // the roots to rescan when it changes
}

// unrootFiles removes the given roots from every entry of files, deletes
// the entries no root needs any more from files and byFD, and returns
// them for their descriptors to be closed.
func unrootFiles(files map[string]*watched, byFD map[uintptr]*watched, roots []string) []*watched {
	gone := make(map[string]bool, len(roots))
	for _, r := range roots {
		gone[r] = true
	}
	var stale []*watched
	for p, wf := range files {
		dropped := false
		for r := range wf.roots {
			if gone[r] {
				delete(wf.roots, r)
				dropped = true
			}
		}
		if dropped && len(wf.roots) == 0 {
			delete(byFD, wf.f.Fd())
			delete(files, p)
			stale = append(stale, wf)
		}
	}
	return stale
}
