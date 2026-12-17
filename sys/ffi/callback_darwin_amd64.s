#include "textflag.h"

// Callback entry points (see callback.go and CALLBACKS.md). cbslots is a
// table of MaxCallbacks entries, each CALL cbcommon (5 bytes, never
// padded), so cbcommon knows the slot from its return address. They are
// C functions (System V AMD64 ABI, as on macOS) called on any thread; they run no Go
// code and touch no Go runtime state.

#define S1 CALL ·cbcommon(SB);
#define S8 S1 S1 S1 S1 S1 S1 S1 S1
#define S64 S8 S8 S8 S8 S8 S8 S8 S8
#define S512 S64 S64 S64 S64 S64 S64 S64 S64

TEXT ·cbslots(SB),NOSPLIT|NOFRAME,$0-0
	S512
	S512

GLOBL	·cbslotsABI0(SB), RODATA, $8
DATA	·cbslotsABI0(SB)/8, $·cbslots(SB)

// cbcommon: [SP] is the slot's return address, [SP+8] the C caller's.
// Frame (256 bytes below the saved BP): the request at 0 (cbRequest,
// 208 bytes), then the callee-saved registers it uses.
TEXT ·cbcommon(SB),NOSPLIT|NOFRAME,$0-0
	MOVQ	0(SP), R11	// slot entry + 5
	ADDQ	$8, SP
	PUSHQ	BP
	MOVQ	SP, BP
	SUBQ	$256, SP
	MOVQ	BX, 208(SP)
	MOVQ	R12, 216(SP)

	MOVQ	DI, 24(SP)
	MOVQ	SI, 32(SP)
	MOVQ	DX, 40(SP)
	MOVQ	CX, 48(SP)
	MOVQ	R8, 56(SP)
	MOVQ	R9, 64(SP)
	MOVQ	$0, 72(SP)
	MOVQ	$0, 80(SP)
	MOVSD	X0, 88(SP)
	MOVSD	X1, 96(SP)
	MOVSD	X2, 104(SP)
	MOVSD	X3, 112(SP)
	MOVSD	X4, 120(SP)
	MOVSD	X5, 128(SP)
	MOVSD	X6, 136(SP)
	MOVSD	X7, 144(SP)
	LEAQ	16(BP), AX	// the caller's stack arguments
	MOVQ	AX, 152(SP)
	MOVQ	$0, 16(SP)	// state
	MOVQ	$0, 160(SP)
	MOVQ	$0, 168(SP)
	MOVQ	$0, 176(SP)
	MOVQ	$0, 184(SP)

	// slot = (entry+5 - cbslots)/5 - 1
	LEAQ	·cbslots(SB), AX
	SUBQ	AX, R11
	MOVQ	R11, AX
	XORL	DX, DX
	MOVQ	$5, CX
	DIVQ	CX
	DECQ	AX
	MOVQ	AX, 8(SP)

	// Push the request on cbQueue.
	MOVQ	SP, BX		// the request, kept across system calls
	LEAQ	·cbQueue(SB), R12
push:
	MOVQ	(R12), AX
	MOVQ	AX, 0(BX)
	LOCK
	CMPXCHGQ	BX, (R12)
	JNE	push

	// cbSeq++, __ulock_wake(UL_COMPARE_AND_WAIT|ULF_NO_ERRNO, &cbSeq, 0)
	LEAQ	·cbSeq(SB), SI
	MOVL	$1, AX
	LOCK
	XADDL	AX, (SI)
	MOVL	$0x01000001, DI
	XORL	DX, DX
	CALL	libc___ulock_wake(SB)

	// Sleep until Go sets state: __ulock_wait(op, &state, 0, 0). errno
	// is left alone (ULF_NO_ERRNO).
wait:
	MOVL	16(BX), AX
	TESTL	AX, AX
	JNZ	done
	MOVL	$0x01000001, DI
	LEAQ	16(BX), SI
	XORL	DX, DX
	XORL	CX, CX
	CALL	libc___ulock_wait(SB)
	JMP	wait

done:
	MOVQ	160(BX), AX
	MOVQ	168(BX), DX
	MOVSD	176(BX), X0
	MOVSD	184(BX), X1
	MOVQ	216(SP), R12
	MOVQ	208(SP), BX
	MOVQ	BP, SP
	POPQ	BP
	RET

// For Go (cbWait, cbWake), through syscall.syscall6.
TEXT libc___ulock_wait_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc___ulock_wait(SB)
GLOBL	·libc___ulock_wait_trampoline_addr(SB), RODATA, $8
DATA	·libc___ulock_wait_trampoline_addr(SB)/8, $libc___ulock_wait_trampoline<>(SB)

TEXT libc___ulock_wake_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc___ulock_wake(SB)
GLOBL	·libc___ulock_wake_trampoline_addr(SB), RODATA, $8
DATA	·libc___ulock_wake_trampoline_addr(SB)/8, $libc___ulock_wake_trampoline<>(SB)
