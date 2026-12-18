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
// 208 bytes), then the callee-saved registers it uses at 208 and 216,
// and the caller's errno at 224.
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

	// Keep errno: the pthread calls may set it, and C must not see
	// a change.
	CALL	libc___error(SB)
	MOVL	(AX), CX
	MOVL	CX, 224(SP)

	// cbSeq++, then under cbPMu: broadcast on cbPCond (wakes the
	// dispatcher) and wait on it until Go sets state.
	LEAQ	·cbSeq(SB), SI
	MOVL	$1, AX
	LOCK
	XADDL	AX, (SI)
	LEAQ	·cbPMu(SB), DI
	CALL	libc_pthread_mutex_lock(SB)
	LEAQ	·cbPCond(SB), DI
	CALL	libc_pthread_cond_broadcast(SB)
wait:
	MOVL	16(BX), AX
	TESTL	AX, AX
	JNZ	ready
	LEAQ	·cbPCond(SB), DI
	LEAQ	·cbPMu(SB), SI
	CALL	libc_pthread_cond_wait(SB)
	JMP	wait
ready:
	LEAQ	·cbPMu(SB), DI
	CALL	libc_pthread_mutex_unlock(SB)
	CALL	libc___error(SB)
	MOVL	224(SP), CX
	MOVL	CX, (AX)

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

// For Go (cbStart, cbWait, cbWake), through syscall.syscall6.
TEXT libc_pthread_mutex_init_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_pthread_mutex_init(SB)
GLOBL	·libc_pthread_mutex_init_trampoline_addr(SB), RODATA, $8
DATA	·libc_pthread_mutex_init_trampoline_addr(SB)/8, $libc_pthread_mutex_init_trampoline<>(SB)

TEXT libc_pthread_mutex_lock_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_pthread_mutex_lock(SB)
GLOBL	·libc_pthread_mutex_lock_trampoline_addr(SB), RODATA, $8
DATA	·libc_pthread_mutex_lock_trampoline_addr(SB)/8, $libc_pthread_mutex_lock_trampoline<>(SB)

TEXT libc_pthread_mutex_unlock_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_pthread_mutex_unlock(SB)
GLOBL	·libc_pthread_mutex_unlock_trampoline_addr(SB), RODATA, $8
DATA	·libc_pthread_mutex_unlock_trampoline_addr(SB)/8, $libc_pthread_mutex_unlock_trampoline<>(SB)

TEXT libc_pthread_cond_init_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_pthread_cond_init(SB)
GLOBL	·libc_pthread_cond_init_trampoline_addr(SB), RODATA, $8
DATA	·libc_pthread_cond_init_trampoline_addr(SB)/8, $libc_pthread_cond_init_trampoline<>(SB)

TEXT libc_pthread_cond_wait_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_pthread_cond_wait(SB)
GLOBL	·libc_pthread_cond_wait_trampoline_addr(SB), RODATA, $8
DATA	·libc_pthread_cond_wait_trampoline_addr(SB)/8, $libc_pthread_cond_wait_trampoline<>(SB)

TEXT libc_pthread_cond_broadcast_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_pthread_cond_broadcast(SB)
GLOBL	·libc_pthread_cond_broadcast_trampoline_addr(SB), RODATA, $8
DATA	·libc_pthread_cond_broadcast_trampoline_addr(SB)/8, $libc_pthread_cond_broadcast_trampoline<>(SB)
