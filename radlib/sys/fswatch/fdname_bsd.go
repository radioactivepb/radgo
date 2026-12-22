//go:build freebsd || netbsd || openbsd || dragonfly

package fswatch

// nameExists would report whether an open file still has a name; the link
// count, which moved checks first, says so on the BSDs.
func nameExists(uintptr) bool { return true }
