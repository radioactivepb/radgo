//go:build unix

package update

import "syscall"

const noFollow = syscall.O_NOFOLLOW
