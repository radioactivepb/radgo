//go:build linux && amd64

#include "textflag.h"

// trampoline is entered from runtime·cgocall (asmcgocall) with the C ABI
// on the system stack, DI = *Frame. It is the darwin/amd64 trampoline
// (the System V ABI is the same) plus errno: errno is cleared before the
// call and read back after it, on the same thread.
TEXT ·trampoline(SB),NOSPLIT|NOFRAME,$0-0
	PUSHQ	BP
	MOVQ	SP, BP
	PUSHQ	BX
	PUSHQ	R12
	PUSHQ	R13
	PUSHQ	R14		// keeps SP 16-byte aligned
	MOVQ	DI, BX

	XORQ	R13, R13
	MOVQ	320(BX), AX	// __errno_location
	TESTQ	AX, AX
	JZ	args
	CALL	AX
	MOVQ	AX, R13		// &errno, callee-saved across the call
	MOVL	$0, (R13)
args:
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
	TESTQ	R13, R13
	JZ	done
	MOVL	(R13), CX
	MOVL	CX, 328(BX)
done:
	LEAQ	-32(BP), SP
	POPQ	R14
	POPQ	R13
	POPQ	R12
	POPQ	BX
	POPQ	BP
	XORL	AX, AX
	RET

GLOBL	·trampolineABI0(SB), RODATA, $8
DATA	·trampolineABI0(SB)/8, $·trampoline(SB)
