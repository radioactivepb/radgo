//go:build linux && (386 || amd64 || arm || arm64 || riscv64 || loong64 || s390x)

package term

import "syscall"

// termios flags of the asm-generic layout these architectures share
// (include/uapi/asm-generic/termbits.h); package syscall leaves them out
// on 386 and amd64.
const (
	ioctlGetattr = syscall.TCGETS
	ioctlSetattr = syscall.TCSETS

	tIGNBRK = 0x1
	tBRKINT = 0x2
	tPARMRK = 0x8
	tISTRIP = 0x20
	tINLCR  = 0x40
	tIGNCR  = 0x80
	tICRNL  = 0x100
	tIXON   = 0x400

	tOPOST = 0x1

	tCSIZE  = 0x30
	tCS8    = 0x30
	tPARENB = 0x100

	tISIG   = 0x1
	tICANON = 0x2
	tECHO   = 0x8
	tECHONL = 0x40
	tIEXTEN = 0x8000

	tVTIME = 5
	tVMIN  = 6
)
