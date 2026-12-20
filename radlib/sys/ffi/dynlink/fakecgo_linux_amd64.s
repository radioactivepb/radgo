//go:build linux && amd64 && !cgo

// Adapted: from the Go runtime's runtime/cgo, Go 1.24.7 (BSD-style
// license; see NOTICE for the parts and the license text).

#include "textflag.h"

// The "fake cgo" runtime hooks, in the System V AMD64 C ABI: Go assembly
// translations of runtime/cgo's gcc_linux_amd64.c, gcc_libinit.c,
// gcc_stack_unix.c, gcc_setenv.c and crosscall1 in gcc_amd64.S (see
// NOTICE). Every function is entered from C or from runtime·asmcgocall
// on a system stack with SP+8 16-byte aligned, and keeps BX, BP and
// R12-R15.

// x_cgo_init(G *g, void (*setg)(void*), void **tlsg, void **tlsbase) runs
// once from rt0_go on the main thread. It keeps setg_gcc for threadentry
// and sets g0's stack.lo from the thread's real stack (_cgo_set_stacklo).
TEXT x_cgo_init_tr(SB),NOSPLIT|NOFRAME,$0-0
	PUSHQ	BP
	MOVQ	SP, BP
	PUSHQ	BX
	PUSHQ	R12
	SUBQ	$16, SP			// uintptr bounds[2]
	MOVQ	DI, BX			// g
	MOVQ	SI, ·setgGCC(SB)
	MOVQ	SP, DI
	CALL	x_cgo_getstackbound_tr(SB)
	MOVQ	0(SP), AX
	TESTQ	AX, AX
	JZ	keep			// unknown: keep the runtime's estimate
	CMPQ	AX, 8(BX)		// g->stack.hi
	JAE	bad
	MOVQ	AX, 0(BX)		// g->stack.lo
keep:
	ADDQ	$16, SP
	POPQ	R12
	POPQ	BX
	POPQ	BP
	RET
bad:
	CALL	libc_abort(SB)
	RET

// x_cgo_getstackbound(uintptr bounds[2]) stores the calling thread's
// stack [lo, hi) from pthread_getattr_np.
//   0(SP) pthread_attr_t (64 bytes), 64(SP) addr, 72(SP) size
TEXT x_cgo_getstackbound_tr(SB),NOSPLIT|NOFRAME,$0-0
	PUSHQ	BP
	MOVQ	SP, BP
	PUSHQ	BX
	SUBQ	$88, SP
	MOVQ	DI, BX
	MOVQ	$0, 64(SP)
	MOVQ	$0, 72(SP)
	LEAQ	0(SP), DI
	CALL	libc_pthread_attr_init(SB)	// needed before glibc 2.32 (Go #65625)
	CALL	libc_pthread_self(SB)
	MOVQ	AX, DI
	LEAQ	0(SP), SI
	CALL	libc_pthread_getattr_np(SB)
	LEAQ	0(SP), DI
	LEAQ	64(SP), SI
	LEAQ	72(SP), DX
	CALL	libc_pthread_attr_getstack(SB)
	LEAQ	0(SP), DI
	CALL	libc_pthread_attr_destroy(SB)
	MOVQ	64(SP), AX
	MOVQ	AX, 0(BX)
	ADDQ	72(SP), AX
	MOVQ	AX, 8(BX)
	ADDQ	$88, SP
	POPQ	BX
	POPQ	BP
	RET

// x_cgo_thread_start(ThreadStart *ts) makes a detached pthread that runs
// ts->fn (runtime·mstart) with g = ts->g, with every signal blocked while
// the thread is created; pthread_create is retried on EAGAIN up to 20
// times, sleeping 1, 2, ... ms (_cgo_try_pthread_create).
//
// Frame (SP 16-byte aligned):
//   0(SP)   pthread_attr_t (64 bytes)
//   64(SP)  size_t stack size
//   72(SP)  pthread_t
//   80(SP)  sigset_t ign (128 bytes), reused as the retry timespec
//   208(SP) sigset_t oset (128 bytes)
//   336(SP) pthread_create result
//   344(SP) tries
TEXT x_cgo_thread_start_tr(SB),NOSPLIT|NOFRAME,$0-0
	PUSHQ	BP
	MOVQ	SP, BP
	PUSHQ	BX
	PUSHQ	R12
	SUBQ	$352, SP
	MOVQ	DI, BX

	MOVQ	$24, DI			// sizeof(ThreadStart): g, tls, fn
	CALL	libc_malloc(SB)
	TESTQ	AX, AX
	JZ	fail
	MOVQ	0(BX), CX
	MOVQ	CX, 0(AX)
	MOVQ	8(BX), CX
	MOVQ	CX, 8(AX)
	MOVQ	16(BX), CX
	MOVQ	CX, 16(AX)
	MOVQ	AX, R12

	LEAQ	80(SP), DI
	CALL	libc_sigfillset(SB)
	MOVL	$2, DI			// SIG_SETMASK
	LEAQ	80(SP), SI
	LEAQ	208(SP), DX
	CALL	libc_pthread_sigmask(SB)

	LEAQ	0(SP), DI
	CALL	libc_pthread_attr_init(SB)
	LEAQ	0(SP), DI
	MOVL	$1, SI			// PTHREAD_CREATE_DETACHED
	CALL	libc_pthread_attr_setdetachstate(SB)
	LEAQ	0(SP), DI
	LEAQ	64(SP), SI
	CALL	libc_pthread_attr_getstacksize(SB)
	// Leave stack.lo 0 and set stack.hi to the size; mstart does the rest.
	MOVQ	0(R12), CX		// ts->g
	MOVQ	64(SP), AX
	MOVQ	AX, 8(CX)		// g->stack.hi

	MOVQ	$0, 344(SP)
retry:
	LEAQ	72(SP), DI
	LEAQ	0(SP), SI
	LEAQ	threadentry_tr(SB), DX
	MOVQ	R12, CX
	CALL	libc_pthread_create(SB)
	MOVQ	AX, 336(SP)
	CMPQ	AX, $11			// EAGAIN
	JNE	created
	MOVQ	344(SP), AX
	INCQ	AX
	MOVQ	AX, 344(SP)
	CMPQ	AX, $20
	JGE	created
	IMULQ	$1000000, AX		// (tries+1) ms
	MOVQ	$0, 80(SP)		// tv_sec
	MOVQ	AX, 88(SP)		// tv_nsec
	LEAQ	80(SP), DI
	XORL	SI, SI
	CALL	libc_nanosleep(SB)
	JMP	retry
created:
	MOVL	$2, DI
	LEAQ	208(SP), SI
	XORL	DX, DX
	CALL	libc_pthread_sigmask(SB)
	LEAQ	0(SP), DI
	CALL	libc_pthread_attr_destroy(SB)

	MOVQ	336(SP), AX
	TESTQ	AX, AX
	JNZ	fail

	ADDQ	$352, SP
	POPQ	R12
	POPQ	BX
	POPQ	BP
	RET
fail:
	CALL	libc_abort(SB)
	RET

// threadentry(void *v) is the pthread start routine: it frees the copy of
// ThreadStart, sets g through setg_gcc and calls mstart, like crosscall1.
TEXT threadentry_tr(SB),NOSPLIT|NOFRAME,$0-0
	PUSHQ	BX
	PUSHQ	BP
	PUSHQ	R12
	PUSHQ	R13
	PUSHQ	R14
	PUSHQ	R15
	SUBQ	$8, SP
	MOVQ	DI, BX
	MOVQ	0(BX), R12		// g
	MOVQ	16(BX), R13		// fn
	MOVQ	BX, DI
	CALL	libc_free(SB)
	MOVQ	R12, DI
	MOVQ	·setgGCC(SB), AX
	CALL	AX
	CALL	R13
	ADDQ	$8, SP
	POPQ	R15
	POPQ	R14
	POPQ	R13
	POPQ	R12
	POPQ	BP
	POPQ	BX
	XORL	AX, AX
	RET

// x_cgo_notify_runtime_init_done wakes C threads waiting to call into Go.
// There are none without callbacks.
TEXT x_cgo_notify_tr(SB),NOSPLIT|NOFRAME,$0-0
	RET

// x_cgo_setenv(char **arg): setenv(arg[0], arg[1], 1), so C sees os.Setenv.
TEXT x_cgo_setenv_tr(SB),NOSPLIT|NOFRAME,$0-0
	MOVQ	8(DI), SI
	MOVQ	0(DI), DI
	MOVL	$1, DX
	JMP	libc_setenv(SB)

// x_cgo_unsetenv(char **arg): unsetenv(arg[0]).
TEXT x_cgo_unsetenv_tr(SB),NOSPLIT|NOFRAME,$0-0
	MOVQ	0(DI), DI
	JMP	libc_unsetenv(SB)

// The runtime's hook variables (runtime/cgo.go). Defining them with
// content overrides the runtime's zero definitions, as runtime/cgo does.
GLOBL	x_cgo_pthread_key_created(SB), NOPTR, $8

GLOBL	_cgo_init(SB), NOPTR, $8
DATA	_cgo_init(SB)/8, $x_cgo_init_tr(SB)
GLOBL	_cgo_thread_start(SB), NOPTR, $8
DATA	_cgo_thread_start(SB)/8, $x_cgo_thread_start_tr(SB)
GLOBL	_cgo_notify_runtime_init_done(SB), NOPTR, $8
DATA	_cgo_notify_runtime_init_done(SB)/8, $x_cgo_notify_tr(SB)
GLOBL	_cgo_pthread_key_created(SB), NOPTR, $8
DATA	_cgo_pthread_key_created(SB)/8, $x_cgo_pthread_key_created(SB)
GLOBL	_cgo_getstackbound(SB), NOPTR, $8
DATA	_cgo_getstackbound(SB)/8, $x_cgo_getstackbound_tr(SB)
