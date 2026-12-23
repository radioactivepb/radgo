#include "textflag.h"

// stub is a C function (see stub_darwin.go) with the System V calling
// convention: integer arguments in DI, SI, DX, CX, R8, R9, floating-point
// ones in X0-X7; BX, BP and R12-R15 must be preserved.
//
// Built with -dynlink (-buildmode=plugin), Go's assembler loads every
// global through the GOT into R15, so R15 is saved and restored too.
//
// Frame below the saved BP (160 bytes): 0-47 the six integer argument
// registers, 48-111 X0-X7, 112 BX, 120 R12, 128 R13, 136 R14, 144 R15.
TEXT ·stub(SB),NOSPLIT|NOFRAME,$0-0
	PUSHQ	BP
	MOVQ	SP, BP
	SUBQ	$160, SP
	MOVQ	BX, 112(SP)
	MOVQ	R12, 120(SP)
	MOVQ	R13, 128(SP)
	MOVQ	R14, 136(SP)
	MOVQ	R15, 144(SP)
	MOVQ	DI, 0(SP)
	MOVQ	SI, 8(SP)
	MOVQ	DX, 16(SP)
	MOVQ	CX, 24(SP)
	MOVQ	R8, 32(SP)
	MOVQ	R9, 40(SP)
	MOVSD	X0, 48(SP)
	MOVSD	X1, 56(SP)
	MOVSD	X2, 64(SP)
	MOVSD	X3, 72(SP)
	MOVSD	X4, 80(SP)
	MOVSD	X5, 88(SP)
	MOVSD	X6, 96(SP)
	MOVSD	X7, 104(SP)

	// Find the entry: the selector is in SI, or in DX for a Stret method.
	MOVQ	·stubN(SB), R9
	LEAQ	·stubEntries(SB), BX
	XORQ	R10, R10
find:
	CMPQ	R10, R9
	JGE	notfound
	MOVQ	0(BX), R11
	TESTQ	$2, 56(BX)
	JNZ	findstret
	CMPQ	R11, SI
	JEQ	found
	JMP	findnext
findstret:
	CMPQ	R11, DX
	JEQ	found
findnext:
	ADDQ	$80, BX
	INCQ	R10
	JMP	find

notfound:
	XORQ	AX, AX
	XORQ	DX, DX
	XORPS	X0, X0
	XORPS	X1, X1
	JMP	out

found:
	// Retain the object arguments the mask names (bits 2-7 count from
	// self, which a Stret method receives one register later).
	MOVQ	64(BX), R12
	MOVQ	72(BX), R14
	TESTQ	$2, 56(BX)
	JZ	noshift
	SHLQ	$1, R12
	SHLQ	$1, R14
noshift:
	MOVQ	$2, R13
retain:
	CMPQ	R13, $6
	JGE	record
	BTQ	R13, R12
	JCC	next
	MOVQ	0(SP)(R13*8), DI
	TESTQ	DI, DI
	JZ	next
	BTQ	R13, R14
	JCC	retainit
	// Copy: [arg copy], recorded in the argument's place.
	MOVQ	·stubCopySel(SB), SI
	MOVQ	·stubMsgSend(SB), R11
	CALL	R11
	MOVQ	AX, 0(SP)(R13*8)
	JMP	next
retainit:
	MOVQ	·stubRetain(SB), R11
	CALL	R11
next:
	INCQ	R13
	JMP	retain

record:
	TESTQ	$1, 56(BX)
	JZ	reply
	MOVQ	$1, R13
	// The address goes through a register: with -dynlink the assembler
	// would load it from the GOT between LOCK and XADDQ, and LOCK would
	// land on that MOVQ.
	LEAQ	·stubCount(SB), R11
	LOCK
	XADDQ	R13, 0(R11)
	// The low half of the count is the place, the high half the buffer.
	MOVL	R13, R14
	CMPQ	R14, $1024
	JGE	notify
	SHRQ	$32, R13
	SHLQ	$10, R13
	ADDQ	R14, R13
	MOVQ	R13, R12
	SHLQ	$7, R13
	LEAQ	·stubCalls(SB), R14
	ADDQ	R13, R14
	XORQ	R13, R13
copy:
	MOVQ	0(SP)(R13*8), R11
	MOVQ	R11, 0(R14)(R13*8)
	INCQ	R13
	CMPQ	R13, $6
	JLT	copy
	MOVQ	$0, 48(R14)
	MOVQ	$0, 56(R14)
	MOVQ	$0, R13
copyf:
	MOVQ	48(SP)(R13*8), R11
	MOVQ	R11, 64(R14)(R13*8)
	INCQ	R13
	CMPQ	R13, $8
	JLT	copyf
	// Complete: StubCalls may read it.
	LEAQ	·stubReady(SB), R11
	MOVQ	$1, 0(R11)(R12*8)

notify:
	// If this selector is the one SetStubTrigger names, take the name
	// away and call its function.
	MOVQ	0(BX), R13
	CMPQ	R13, ·stubTriggerSel(SB)
	JNE	wake
	XORQ	R13, R13
	XCHGQ	R13, ·stubTriggerSel(SB)
	TESTQ	R13, R13
	JZ	wake
	LEAQ	·stubTriggerCall(SB), R13
	MOVQ	0(R13), R11
	MOVQ	8(R13), DI
	MOVQ	16(R13), SI
	MOVQ	24(R13), DX
	MOVQ	32(R13), CX
	CALL	R11

wake:
	// Call the notify function, if set, unless it was called since the
	// last StubCalls.
	MOVQ	·stubNotifyFn(SB), R11
	TESTQ	R11, R11
	JZ	reply
	MOVQ	$1, R13
	XCHGQ	R13, ·stubNotified(SB)
	TESTQ	R13, R13
	JNZ	reply
	LEAQ	·stubNotifyArgs(SB), R13
	MOVQ	0(R13), DI
	MOVQ	8(R13), SI
	MOVQ	16(R13), DX
	MOVQ	24(R13), CX
	CALL	R11

reply:
	TESTQ	$2, 56(BX)
	JNZ	stret
	MOVQ	8(BX), AX
	MOVQ	16(BX), DX
	MOVSD	24(BX), X0
	MOVSD	32(BX), X1
	JMP	out
stret:
	MOVQ	0(SP), AX
	MOVQ	24(BX), R11
	MOVQ	R11, 0(AX)
	MOVQ	32(BX), R11
	MOVQ	R11, 8(AX)
	MOVQ	40(BX), R11
	MOVQ	R11, 16(AX)
	MOVQ	48(BX), R11
	MOVQ	R11, 24(AX)

out:
	MOVQ	112(SP), BX
	MOVQ	120(SP), R12
	MOVQ	128(SP), R13
	MOVQ	136(SP), R14
	MOVQ	144(SP), R15
	MOVQ	BP, SP
	POPQ	BP
	RET

GLOBL	·stubABI0(SB), RODATA, $8
DATA	·stubABI0(SB)/8, $·stub(SB)
