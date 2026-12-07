//go:build linux && !amd64

package memfd

import "syscall"

const sysMemfdCreate = syscall.SYS_MEMFD_CREATE
