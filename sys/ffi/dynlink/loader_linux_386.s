//go:build linux && 386 && !cgo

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
GLOBL	·dlopenAddr(SB), RODATA, $4
DATA	·dlopenAddr(SB)/4, $dlopen_tr<>(SB)
GLOBL	·dlsymAddr(SB), RODATA, $4
DATA	·dlsymAddr(SB)/4, $dlsym_tr<>(SB)
GLOBL	·dlerrorAddr(SB), RODATA, $4
DATA	·dlerrorAddr(SB)/4, $dlerror_tr<>(SB)
GLOBL	·errnoAddr(SB), RODATA, $4
DATA	·errnoAddr(SB)/4, $errno_tr<>(SB)
