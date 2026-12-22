//go:build unix

package install

import "syscall"

// recordOpenFlags: a FIFO swapped in after the Lstat must not block the
// read, and a link must not be followed.
const recordOpenFlags = syscall.O_NONBLOCK | syscall.O_NOFOLLOW
