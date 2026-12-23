//go:build unix

package lsp

import (
	"os"
	"syscall"
)

// openFlags opens a file without blocking on a FIFO swapped in for it;
// reading a regular file is unaffected.
const openFlags = os.O_RDONLY | syscall.O_NONBLOCK
