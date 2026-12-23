//go:build unix

package download

import "syscall"

// oNoFollow makes opening a ".part" file fail on a symbolic link.
const oNoFollow = syscall.O_NOFOLLOW
