//go:build linux

package chelper

import "debug/elf"

const (
	machine      = elf.EM_X86_64
	pageSize     = 0x1000
	relocGlobDat = uint64(elf.R_X86_64_GLOB_DAT)
	sysMmap      = 9
	sysFcntl     = 72
	sysFallocate = 285
)
