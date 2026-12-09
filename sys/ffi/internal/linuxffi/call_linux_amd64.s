//go:build linux && amd64 && !cgo

#include "textflag.h"

// trampoline is entered from runtime·cgocall (asmcgocall) on the system
// stack, with DI = *Frame. The frame layout and this code are the same
// as sys/ffi's darwin/amd64 trampoline: the System V AMD64 ABI is shared.
TEXT ·trampoline(SB),NOSPLIT|NOFRAME,$0-0
	PUSHQ	BP
	MOVQ	SP, BP
	PUSHQ	BX
	PUSHQ	R12
	MOVQ	DI, BX

	MOVQ	136(BX), R12
	MOVQ	R12, AX
	INCQ	AX
	ANDQ	$~1, AX
	SHLQ	$3, AX
	SUBQ	AX, SP
	XORQ	CX, CX
copy:
	CMPQ	CX, R12
	JGE	loaded
	MOVQ	144(BX)(CX*8), AX
	MOVQ	AX, 0(SP)(CX*8)
	INCQ	CX
	JMP	copy
loaded:
	MOVSD	72(BX), X0
	MOVSD	80(BX), X1
	MOVSD	88(BX), X2
	MOVSD	96(BX), X3
	MOVSD	104(BX), X4
	MOVSD	112(BX), X5
	MOVSD	120(BX), X6
	MOVSD	128(BX), X7
	MOVQ	8(BX), DI
	MOVQ	16(BX), SI
	MOVQ	24(BX), DX
	MOVQ	32(BX), CX
	MOVQ	40(BX), R8
	MOVQ	48(BX), R9
	MOVQ	0(BX), R10
	MOVL	$8, AX		// vector register count, for variadic callees
	CALL	R10

	MOVQ	AX, 272(BX)
	MOVQ	DX, 280(BX)
	MOVSD	X0, 288(BX)
	MOVSD	X1, 296(BX)

	LEAQ	-16(BP), SP
	POPQ	R12
	POPQ	BX
	POPQ	BP
	XORL	AX, AX
	RET

GLOBL	·trampolineABI0(SB), RODATA, $8
DATA	·trampolineABI0(SB)/8, $·trampoline(SB)

// Addresses of libc's dl functions, through the PLT.
TEXT dlopen_tr<>(SB),NOSPLIT|NOFRAME,$0-0
	JMP	libc_dlopen(SB)
TEXT dlsym_tr<>(SB),NOSPLIT|NOFRAME,$0-0
	JMP	libc_dlsym(SB)
TEXT dlerror_tr<>(SB),NOSPLIT|NOFRAME,$0-0
	JMP	libc_dlerror(SB)
GLOBL	·dlopenAddr(SB), RODATA, $8
DATA	·dlopenAddr(SB)/8, $dlopen_tr<>(SB)
GLOBL	·dlsymAddr(SB), RODATA, $8
DATA	·dlsymAddr(SB)/8, $dlsym_tr<>(SB)
GLOBL	·dlerrorAddr(SB), RODATA, $8
DATA	·dlerrorAddr(SB)/8, $dlerror_tr<>(SB)
