//go:build unix

package nowplaying

import "syscall"

// artOpenFlags opens a cover file without blocking on a named pipe that
// took the file's place after the check; the check after the open
// refuses it.
const artOpenFlags = syscall.O_RDONLY | syscall.O_NONBLOCK
