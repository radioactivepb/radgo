package term

import "syscall"

const (
	ioctlGetattr = syscall.TIOCGETA
	ioctlSetattr = syscall.TIOCSETA

	tIGNBRK = syscall.IGNBRK
	tBRKINT = syscall.BRKINT
	tPARMRK = syscall.PARMRK
	tISTRIP = syscall.ISTRIP
	tINLCR  = syscall.INLCR
	tIGNCR  = syscall.IGNCR
	tICRNL  = syscall.ICRNL
	tIXON   = syscall.IXON

	tOPOST = syscall.OPOST

	tCSIZE  = syscall.CSIZE
	tCS8    = syscall.CS8
	tPARENB = syscall.PARENB

	tISIG   = syscall.ISIG
	tICANON = syscall.ICANON
	tECHO   = syscall.ECHO
	tECHONL = syscall.ECHONL
	tIEXTEN = syscall.IEXTEN

	tVTIME = syscall.VTIME
	tVMIN  = syscall.VMIN
)
