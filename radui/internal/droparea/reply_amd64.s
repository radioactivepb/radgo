//go:build darwin || linux

#include "textflag.h"

// updated is a C function (see Method) with the System V calling
// convention: self DI, the selector SI, the NSDraggingInfo DX. It keeps
// BX, BP and R12-R15: it uses none of them itself, but with -dynlink Go's
// assembler loads the address of a global through R15, which is therefore
// saved. The two doubles of an NSPoint come back in X0 and X1.
//
// Frame below the saved BP: 0 R15, 8 self, 16 the NSDraggingInfo.
TEXT ·updated(SB),NOSPLIT|NOFRAME,$0-0
	PUSHQ	BP
	MOVQ	SP, BP
	SUBQ	$32, SP
	MOVQ	R15, 0(SP)
	MOVQ	DI, 8(SP)
	MOVQ	DX, 16(SP)
	LEAQ	·state(SB), R11
	MOVQ	0(R11), R11
	CALL	R11
	TESTQ	AX, AX
	JNZ	out

	LEAQ	·state(SB), R11
	MOVQ	8(SP), CX
	CMPQ	CX, 24(R11)
	JNE	out
	CMPQ	32(R11), $0
	JEQ	out
	MOVQ	16(SP), DI
	MOVQ	16(R11), SI
	MOVQ	8(R11), R11
	CALL	R11

	// From the last area, 40 bytes each, to the first.
	LEAQ	·state(SB), R11
	MOVQ	32(R11), CX
	LEAQ	(CX)(CX*4), DX
	LEAQ	40(R11)(DX*8), R11
next:
	XORL	AX, AX
	TESTQ	CX, CX
	JZ	out
	DECQ	CX
	SUBQ	$40, R11
	UCOMISD	0(R11), X0	// x < x0, or no number
	JCS	next
	MOVSD	8(R11), X2
	UCOMISD	X0, X2	// x1 <= x
	JLS	next
	UCOMISD	16(R11), X1	// y <= y0, or no number
	JLS	next
	MOVSD	24(R11), X2
	UCOMISD	X1, X2	// y1 < y
	JCS	next
	MOVQ	32(R11), AX

out:
	MOVQ	0(SP), R15
	MOVQ	BP, SP
	POPQ	BP
	RET

GLOBL	·updatedABI0(SB), RODATA, $8
DATA	·updatedABI0(SB)/8, $·updated(SB)
