//go:build unix

package filesync

import "syscall"

// openFlags keeps an open from waiting, should the file have become a named
// pipe.
const openFlags = syscall.O_NONBLOCK
