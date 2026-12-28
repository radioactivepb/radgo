//go:build linux

package chelper

import "debug/elf"

const (
	machine      = elf.EM_AARCH64
	pageSize     = 0x10000 // the largest page the kernel may use
	relocGlobDat = uint64(elf.R_AARCH64_GLOB_DAT)
	sysMmap      = 222
	sysFcntl     = 25
	sysFallocate = 47
)
