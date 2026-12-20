//go:build linux && amd64 && !cgo

#include "textflag.h"

// Addresses of libc's loader functions, through the PLT.
TEXT dlopen_tr<>(SB),NOSPLIT|NOFRAME,$0-0
	JMP	libc_dlopen(SB)
TEXT dlsym_tr<>(SB),NOSPLIT|NOFRAME,$0-0
	JMP	libc_dlsym(SB)
TEXT dlerror_tr<>(SB),NOSPLIT|NOFRAME,$0-0
	JMP	libc_dlerror(SB)
TEXT errno_tr<>(SB),NOSPLIT|NOFRAME,$0-0
	JMP	libc___errno_location(SB)
GLOBL	·dlopenAddr(SB), RODATA, $8
DATA	·dlopenAddr(SB)/8, $dlopen_tr<>(SB)
GLOBL	·dlsymAddr(SB), RODATA, $8
DATA	·dlsymAddr(SB)/8, $dlsym_tr<>(SB)
GLOBL	·dlerrorAddr(SB), RODATA, $8
DATA	·dlerrorAddr(SB)/8, $dlerror_tr<>(SB)
GLOBL	·errnoAddr(SB), RODATA, $8
DATA	·errnoAddr(SB)/8, $errno_tr<>(SB)
