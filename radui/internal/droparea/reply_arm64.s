//go:build darwin || linux

#include "textflag.h"

// updated is a C function (see Method): self x0, the selector x1, the
// NSDraggingInfo x2. It uses only registers that a C function may change
// (x18, Apple's platform register, is not one), but Go's assembler may
// take R27 (REGTMP) for the address of a global, always so with -dynlink,
// so x27 is saved. The two doubles of an NSPoint come back in d0 and d1.
//
// Frame (48 bytes): 0 fp, 8 lr, 16 x27, 32 self, 40 the NSDraggingInfo.
TEXT ·updated(SB),NOSPLIT|NOFRAME,$0-0
	SUB	$48, RSP
	STP	(R29, R30), 0(RSP)
	MOVD	RSP, R29
	MOVD	R27, 16(RSP)
	STP	(R0, R2), 32(RSP)
	MOVD	$·state(SB), R16
	MOVD	(R16), R16
	BL	(R16)
	CBNZ	R0, out

	MOVD	$·state(SB), R9
	MOVD	32(RSP), R10
	MOVD	24(R9), R11
	CMP	R10, R11
	BNE	out
	MOVD	32(R9), R12
	CBZ	R12, out
	MOVD	40(RSP), R0
	MOVD	16(R9), R1
	MOVD	8(R9), R16
	BL	(R16)

	// From the last area, 40 bytes each, to the first.
	MOVD	$·state(SB), R9
	MOVD	32(R9), R12
	ADD	R12<<2, R12, R13
	ADD	$40, R9
	ADD	R13<<3, R9
next:
	MOVD	ZR, R0
	CBZ	R12, out
	SUB	$1, R12
	SUB	$40, R9
	FMOVD	0(R9), F2
	FCMPD	F2, F0	// x < x0, or no number
	BLT	next
	FMOVD	8(R9), F2
	FCMPD	F2, F0	// x1 <= x
	BGE	next
	FMOVD	16(R9), F2
	FCMPD	F2, F1	// y <= y0, or no number
	BLE	next
	FMOVD	24(R9), F2
	FCMPD	F2, F1	// y1 < y
	BGT	next
	MOVD	32(R9), R0

out:
	MOVD	16(RSP), R27
	LDP	0(RSP), (R29, R30)
	ADD	$48, RSP
	RET

GLOBL	·updatedABI0(SB), RODATA, $8
DATA	·updatedABI0(SB)/8, $·updated(SB)
