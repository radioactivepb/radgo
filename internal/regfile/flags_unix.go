//go:build unix

package regfile

import (
	"os"
	"syscall"
)

// O_NONBLOCK opens a named pipe without waiting for a writer. It does not
// change reads of regular files.
const flags = os.O_RDONLY | syscall.O_NONBLOCK | syscall.O_NOCTTY
