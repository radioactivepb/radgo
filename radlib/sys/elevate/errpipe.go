//go:build !plan9

package elevate

import "syscall"

const errPipe = syscall.EPIPE
