//go:build linux && arm64

#include "textflag.h"

// trampoline is entered from runtime·cgocall (asmcgocall) with the C ABI
// (AAPCS64) on the system stack, R0 = *Frame. It is the darwin/arm64
// trampoline plus errno and x8: errno is cleared before the call and read
// back after it, on the same thread, and x8 carries the address for a
// struct result returned in memory (Frame.IndirectResult).
//
// It keeps x19-x21 (saved here) and never touches x18 or the other
// callee-saved registers. It takes no symbol address, so Go's assembler
// does not use R27 (REGTMP) here; TestAsmKeepsCalleeSaved checks that.
TEXT ·trampoline(SB),NOSPLIT|NOFRAME,$0-0
	STP.W	(R29, R30), -48(RSP)
	STP	(R19, R20), 16(RSP)
	MOVD	R21, 32(RSP)
	MOVD	RSP, R29
	MOVD	R0, R19

	MOVD	$0, R21
	MOVD	320(R19), R16	// __errno_location
	CBZ	R16, args
	BL	(R16)
	MOVD	R0, R21		// &errno, callee-saved across the call
	MOVW	ZR, (R21)
args:
	// Reserve 16-byte aligned space for the stack slots and copy them.
	MOVD	136(R19), R20
	ADD	$1, R20, R2
	AND	$~1, R2
	LSL	$3, R2
	MOVD	RSP, R3
	SUB	R2, R3
	MOVD	R3, RSP
	MOVD	$0, R4
	ADD	$144, R19, R5
copy:
	CMP	R20, R4
	BGE	loaded
	MOVD	(R5)(R4<<3), R6
	MOVD	R6, (R3)(R4<<3)
	ADD	$1, R4
	B	copy
loaded:
	FMOVD	72(R19), F0
	FMOVD	80(R19), F1
	FMOVD	88(R19), F2
	FMOVD	96(R19), F3
	FMOVD	104(R19), F4
	FMOVD	112(R19), F5
	FMOVD	120(R19), F6
	FMOVD	128(R19), F7
	MOVD	16(R19), R1
	MOVD	24(R19), R2
	MOVD	32(R19), R3
	MOVD	40(R19), R4
	MOVD	48(R19), R5
	MOVD	56(R19), R6
	MOVD	64(R19), R7
	MOVD	336(R19), R8	// indirect result address
	MOVD	0(R19), R16
	MOVD	8(R19), R0
	BL	(R16)

	MOVD	R0, 272(R19)
	MOVD	R1, 280(R19)
	FMOVD	F0, 288(R19)
	FMOVD	F1, 296(R19)
	FMOVD	F2, 304(R19)
	FMOVD	F3, 312(R19)
	CBZ	R21, done
	MOVWU	(R21), R2
	MOVW	R2, 328(R19)
done:
	MOVD	R29, RSP
	LDP	16(RSP), (R19, R20)
	MOVD	32(RSP), R21
	LDP.P	48(RSP), (R29, R30)
	MOVD	$0, R0
	RET

GLOBL	·trampolineABI0(SB), RODATA, $8
DATA	·trampolineABI0(SB)/8, $·trampoline(SB)
