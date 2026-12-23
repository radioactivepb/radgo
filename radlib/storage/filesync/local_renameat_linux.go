//go:build !riscv64 && !loong64

package filesync

import "syscall"

const sysRenameat = syscall.SYS_RENAMEAT
