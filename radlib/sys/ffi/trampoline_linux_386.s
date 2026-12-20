//go:build linux && 386

#include "textflag.h"

// trampoline is entered from runtime·cgocall (asmcgocall) with the C ABI
// (cdecl) on the system stack, the *Frame at 4(SP). It copies the
// frame's stack slots to a 16-byte aligned stack, calls fn, and stores
// EAX, EDX and, when the callee left one, the x87 st0 result. errno is
// cleared before the call and read back after it, on the same thread.
// BX, SI, DI and BP are callee-saved in C, so they survive the call; SP
// is restored from BP, since a callee that returns a struct pops the
// hidden pointer.
TEXT ·trampoline(SB),NOSPLIT|NOFRAME,$0-0
	PUSHL	BP
	MOVL	SP, BP
	PUSHL	BX
	PUSHL	SI
	PUSHL	DI
	MOVL	8(BP), BX	// *Frame
	SUBL	$16, SP
	ANDL	$~15, SP

	XORL	DI, DI
	MOVL	176(BX), AX	// __errno_location
	TESTL	AX, AX
	JZ	args
	CALL	AX
	MOVL	AX, DI		// &errno
	MOVL	$0, (DI)
args:
	MOVL	4(BX), SI	// nstack
	MOVL	SI, AX
	SHLL	$2, AX
	SUBL	AX, SP
	ANDL	$~15, SP
	XORL	CX, CX
copy:
	CMPL	CX, SI
	JGE	loaded
	MOVL	8(BX)(CX*4), AX
	MOVL	AX, 0(SP)(CX*4)
	INCL	CX
	JMP	copy
loaded:
	MOVL	0(BX), AX
	CALL	AX

	MOVL	AX, 136(BX)
	MOVL	DX, 140(BX)
	// st0 is empty unless the callee returns a float or double: FXAM
	// sets C3 C2 C0 = 1 0 1 for an empty register.
	FXAM
	FSTSW	AX
	ANDL	$0x4500, AX
	CMPL	AX, $0x4100
	JEQ	nofloat
	FMOVDP	F0, 144(BX)
	JMP	errno
nofloat:
	MOVL	$0, 144(BX)
	MOVL	$0, 148(BX)
errno:
	TESTL	DI, DI
	JZ	done
	MOVL	(DI), CX
	MOVL	CX, 180(BX)
done:
	LEAL	-12(BP), SP
	POPL	DI
	POPL	SI
	POPL	BX
	POPL	BP
	XORL	AX, AX
	RET

GLOBL	·trampolineABI0(SB), RODATA, $4
DATA	·trampolineABI0(SB)/4, $·trampoline(SB)
