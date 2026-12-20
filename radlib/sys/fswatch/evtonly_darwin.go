//go:build darwin

package fswatch

import "syscall"

// openFlags opens a file for event notification only, without keeping it
// from being unmounted.
const openFlags = syscall.O_EVTONLY
