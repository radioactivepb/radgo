//go:build linux && !amd64

package wayland

import "syscall"

const sysMemfdCreate = syscall.SYS_MEMFD_CREATE
