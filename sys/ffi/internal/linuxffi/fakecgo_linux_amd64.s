//go:build linux && amd64 && !cgo

#include "textflag.h"

// The "fake cgo" runtime hooks, in the System V AMD64 C ABI. Every
// function here is entered from C or from runtime·asmcgocall on a system
// stack with SP+8 16-byte aligned, and keeps BX, BP and R12-R15.

// x_cgo_init(G *g, void (*setg)(void*), void **tlsg, void **tlsbase) is
// called once from rt0_go on the main thread. The runtime has already set
// g0's stack to 64 KiB below SP, which is what a non-cgo binary uses, so
// all that is left is to keep setg_gcc for threadentry.
TEXT x_cgo_init_tr(SB),NOSPLIT|NOFRAME,$0-0
	MOVQ	SI, ·setgGCC(SB)
	RET

// x_cgo_thread_start(ThreadStart *ts) makes a detached pthread that runs
// ts->fn (runtime·mstart) with g = ts->g, with every signal blocked while
// the thread is created (as runtime/cgo/gcc_linux_amd64.c does).
//
// Frame (after the three pushes, SP is 16-byte aligned):
//   0(SP)   pthread_attr_t (64 bytes)
//   64(SP)  size_t stack size
//   72(SP)  pthread_t
//   80(SP)  sigset_t ign (128 bytes)
//   208(SP) sigset_t oset (128 bytes)
//   336(SP) pthread_create result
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

	LEAQ	72(SP), DI
	LEAQ	0(SP), SI
	LEAQ	threadentry_tr(SB), DX
	MOVQ	R12, CX
	CALL	libc_pthread_create(SB)
	MOVQ	AX, 336(SP)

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

// x_cgo_notify_runtime_init_done wakes C threads that wait to call into
// Go. There are none without callbacks.
TEXT x_cgo_notify_tr(SB),NOSPLIT|NOFRAME,$0-0
	RET

// x_cgo_setenv(char **arg): setenv(arg[0], arg[1], 1), so C code sees
// os.Setenv.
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
