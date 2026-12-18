package volume

import "syscall"

// getfsstat calls getfsstat(2) with MNT_NOWAIT. On arm64 the libc
// symbol the syscall package uses takes the 64-bit struct statfs.
func getfsstat(buf []syscall.Statfs_t) (int, error) {
	return syscall.Getfsstat(buf, mntNoWait)
}
