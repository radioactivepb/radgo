#include "textflag.h"

// Callback entry points (see callback.go and CALLBACKS.md). cbslots is a
// table of MaxCallbacks entries of two instructions each: MOVD R30, R12
// keeps the C caller's return address, and BL cbcommon leaves the
// entry's own end in R30, from which cbcommon works out the slot. They
// are C functions (Apple's AAPCS64) called on any thread; they run no Go code
// and touch no Go runtime state.
//
// cbcommon may clobber x0-x17 and d0-d7, d16-d31, and keeps x19, x20
// and x27 (saved here; Go's assembler may use R27 for symbol addresses)
// and never touches x18 (Apple's platform register) or the other callee-saved registers.

#define S1 MOVD R30, R12; BL ·cbcommon(SB);
#define S8 S1 S1 S1 S1 S1 S1 S1 S1
#define S64 S8 S8 S8 S8 S8 S8 S8 S8
#define S512 S64 S64 S64 S64 S64 S64 S64 S64

TEXT ·cbslots(SB),NOSPLIT|NOFRAME,$0-0
	S512
	S512

GLOBL	·cbslotsABI0(SB), RODATA, $8
DATA	·cbslotsABI0(SB)/8, $·cbslots(SB)

// Frame (256 bytes): 0 fp, 8 lr (the C caller's), 16 x19, 24 x20,
// 32 x27, 40 the caller's errno, 48 the request (cbRequest, 208 bytes).
TEXT ·cbcommon(SB),NOSPLIT|NOFRAME,$0-0
	MOVD	R30, R9		// slot entry + 8
	SUB	$256, RSP
	STP	(R29, R12), 0(RSP)
	MOVD	RSP, R29
	STP	(R19, R20), 16(RSP)
	MOVD	R27, 32(RSP)
	ADD	$48, RSP, R19	// the request, kept across system calls

	STP	(R0, R1), 24(R19)
	STP	(R2, R3), 40(R19)
	STP	(R4, R5), 56(R19)
	STP	(R6, R7), 72(R19)
	FSTPD	(F0, F1), 88(R19)
	FSTPD	(F2, F3), 104(R19)
	FSTPD	(F4, F5), 120(R19)
	FSTPD	(F6, F7), 136(R19)
	ADD	$256, RSP, R10	// the caller's stack arguments
	MOVD	R10, 152(R19)
	MOVD	ZR, 16(R19)	// state
	STP	(ZR, ZR), 160(R19)
	STP	(ZR, ZR), 176(R19)
	STP	(ZR, ZR), 192(R19)

	// slot = (entry+8 - cbslots)/8 - 1
	MOVD	$·cbslots(SB), R10
	SUB	R10, R9
	LSR	$3, R9
	SUB	$1, R9
	MOVD	R9, 8(R19)

	// Push the request on cbQueue.
	MOVD	$·cbQueue(SB), R20
push:
	LDAXR	(R20), R10
	MOVD	R10, 0(R19)
	STLXR	R19, (R20), R11
	CBNZ	R11, push

	// Keep errno: the pthread calls may set it, and C must not see
	// a change.
	BL	libc___error(SB)
	MOVWU	(R0), R10
	MOVW	R10, 40(RSP)

	// cbSeq++, then under cbPMu: broadcast on cbPCond (wakes the
	// dispatcher) and wait on it until Go sets state.
	MOVD	$·cbSeq(SB), R1
inc:
	LDAXRW	(R1), R10
	ADDW	$1, R10
	STLXRW	R10, (R1), R11
	CBNZ	R11, inc
	MOVD	$·cbPMu(SB), R0
	BL	libc_pthread_mutex_lock(SB)
	MOVD	$·cbPCond(SB), R0
	BL	libc_pthread_cond_broadcast(SB)
wait:
	ADD	$16, R19, R1
	LDARW	(R1), R10
	CBNZW	R10, ready
	MOVD	$·cbPCond(SB), R0
	MOVD	$·cbPMu(SB), R1
	BL	libc_pthread_cond_wait(SB)
	B	wait
ready:
	MOVD	$·cbPMu(SB), R0
	BL	libc_pthread_mutex_unlock(SB)
	BL	libc___error(SB)
	MOVWU	40(RSP), R10
	MOVW	R10, (R0)

done:
	MOVD	160(R19), R0
	MOVD	168(R19), R1
	FMOVD	176(R19), F0
	FMOVD	184(R19), F1
	FMOVD	192(R19), F2
	FMOVD	200(R19), F3
	MOVD	32(RSP), R27
	LDP	16(RSP), (R19, R20)
	LDP	0(RSP), (R29, R30)
	ADD	$256, RSP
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
