//go:build !windows && (!unix || aix || (solaris && !illumos))

package kv

import "os"

// Platforms with neither flock nor LockFileEx get no file lock: the database
// is not protected from other processes, nor from a second Open in the same
// process, and Open never returns ErrLocked. These are js/wasm, wasip1 and
// plan9, and also Solaris (but not illumos) and AIX.
//
// Solaris and AIX have no flock in package syscall, only fcntl record locks.
// Those do not fit: they are held per process, so a second Open in the same
// process would not see the first one's lock, and closing any descriptor of
// the file (as a failed second Open does) drops every lock the process holds
// on it. They get no lock rather than one that silently stops working.
func lockFile(f *os.File, exclusive bool) error { return nil }
func unlockFile(f *os.File)                     {}

const fileLocking = false
