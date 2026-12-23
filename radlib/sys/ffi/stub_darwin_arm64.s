#include "textflag.h"

// stub is a C function (see stub_darwin.go). With the C calling
// convention it may clobber x0-x17 and d0-d7 and d16-d31, and must keep
// x19-x28, d8-d15, the frame pointer and the link register. x18 is
// Apple's platform register: never touch it.
//
// Go's assembler uses R27 (REGTMP) for a load from or store to a symbol
// (MOVD sym(SB), Rn), for some large constants, and, when building with
// -dynlink (-buildmode=plugin), for every symbol address it takes from
// the GOT. Symbol values are loaded through their address in the
// destination register, which needs no R27 in a normal build, and x27 is
// saved and restored as well for -dynlink builds. asm_test.go assembles
// both ways and checks the callee-saved registers.
//
// Frame (176 bytes): 0 fp, 8 lr, 16 x19, 24 x20, 32-95 x0-x7,
// 96-159 d0-d7, 160 x21, 168 x27.
TEXT ·stub(SB),NOSPLIT|NOFRAME,$0-0
	SUB	$176, RSP
	STP	(R29, R30), 0(RSP)
	MOVD	RSP, R29
	STP	(R19, R20), 16(RSP)
	MOVD	R21, 160(RSP)
	MOVD	R27, 168(RSP)
	STP	(R0, R1), 32(RSP)
	STP	(R2, R3), 48(RSP)
	STP	(R4, R5), 64(RSP)
	STP	(R6, R7), 80(RSP)
	FSTPD	(F0, F1), 96(RSP)
	FSTPD	(F2, F3), 112(RSP)
	FSTPD	(F4, F5), 128(RSP)
	FSTPD	(F6, F7), 144(RSP)

	// Find the entry for the selector in x1.
	MOVD	$·stubN(SB), R10
	LDAR	(R10), R9
	MOVD	$·stubEntries(SB), R19
	MOVD	$0, R10
find:
	CMP	R9, R10
	BGE	notfound
	MOVD	(R19), R11
	CMP	R1, R11
	BEQ	found
	ADD	$80, R19
	ADD	$1, R10
	B	find

notfound:
	MOVD	ZR, R0
	MOVD	ZR, R1
	FMOVD	ZR, F0
	FMOVD	ZR, F1
	FMOVD	ZR, F2
	FMOVD	ZR, F3
	B	out

found:
	// Retain or copy the object arguments the masks name (bits 2-7).
	MOVD	64(R19), R20
	MOVD	$2, R21
retain:
	CMP	$8, R21
	BGE	record
	LSR	R21, R20, R11
	TBZ	$0, R11, next
	ADD	$32, RSP, R12
	MOVD	(R12)(R21<<3), R0
	CBZ	R0, next
	MOVD	72(R19), R11
	LSR	R21, R11, R11
	TBZ	$0, R11, retainit
	// Copy: x0 = [arg copy], recorded in the argument's place.
	MOVD	$·stubCopySel(SB), R1
	MOVD	(R1), R1
	MOVD	$·stubMsgSend(SB), R16
	MOVD	(R16), R16
	BL	(R16)
	ADD	$32, RSP, R12
	MOVD	R0, (R12)(R21<<3)
	B	next
retainit:
	MOVD	$·stubRetain(SB), R16
	MOVD	(R16), R16
	BL	(R16)
next:
	ADD	$1, R21
	B	retain

record:
	MOVD	56(R19), R11
	TBZ	$0, R11, reply
	MOVD	$·stubCount(SB), R12
inc:
	LDAXR	(R12), R13
	ADD	$1, R13, R14
	STLXR	R14, (R12), R15
	CBNZ	R15, inc
	// The low half of the count is the place, the high half the buffer.
	MOVWU	R13, R14
	CMP	$1024, R14
	BGE	notify
	LSR	$32, R13
	ADD	R13<<10, R14, R13
	MOVD	$·stubCalls(SB), R12
	ADD	R13<<7, R12
	ADD	$32, RSP, R15
	MOVD	$0, R14
copy:
	MOVD	(R15)(R14<<3), R11
	MOVD	R11, (R12)(R14<<3)
	ADD	$1, R14
	CMP	$16, R14
	BLT	copy
	// Complete: StubCalls may read it.
	MOVD	$·stubReady(SB), R12
	ADD	R13<<3, R12
	MOVD	$1, R14
	STLR	R14, (R12)

notify:
	// If this selector is the one SetStubTrigger names, take the name
	// away and call its function.
	MOVD	$·stubTriggerSel(SB), R12
	LDAR	(R12), R11
	MOVD	(R19), R13
	CMP	R11, R13
	BNE	wake
disarm:
	LDAXR	(R12), R13
	STLXR	ZR, (R12), R15
	CBNZ	R15, disarm
	CBZ	R13, wake
	MOVD	$·stubTriggerCall(SB), R12
	MOVD	0(R12), R16
	MOVD	8(R12), R0
	MOVD	16(R12), R1
	MOVD	24(R12), R2
	MOVD	32(R12), R3
	BL	(R16)

wake:
	// Call the notify function, if set, unless it was called since the
	// last StubCalls.
	MOVD	$·stubNotifyFn(SB), R12
	LDAR	(R12), R16
	CBZ	R16, reply
	MOVD	$·stubNotified(SB), R12
	MOVD	$1, R14
swap:
	LDAXR	(R12), R13
	STLXR	R14, (R12), R15
	CBNZ	R15, swap
	CBNZ	R13, reply
	MOVD	$·stubNotifyArgs(SB), R12
	MOVD	0(R12), R0
	MOVD	8(R12), R1
	MOVD	16(R12), R2
	MOVD	24(R12), R3
	BL	(R16)

reply:
	MOVD	8(R19), R0
	MOVD	16(R19), R1
	FMOVD	24(R19), F0
	FMOVD	32(R19), F1
	FMOVD	40(R19), F2
	FMOVD	48(R19), F3

out:
	MOVD	168(RSP), R27
	MOVD	160(RSP), R21
	LDP	16(RSP), (R19, R20)
	LDP	0(RSP), (R29, R30)
	ADD	$176, RSP
	RET

GLOBL	·stubABI0(SB), RODATA, $8
DATA	·stubABI0(SB)/8, $·stub(SB)
