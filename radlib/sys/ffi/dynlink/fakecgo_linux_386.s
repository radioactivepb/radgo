//go:build linux && 386 && !cgo

// Adapted: from the Go runtime's runtime/cgo, Go 1.24.7 (BSD-style
// license; see NOTICE for the parts and the license text).

#include "textflag.h"

// The "fake cgo" runtime hooks, in the i386 System V (cdecl) C ABI: Go
// assembly translations of runtime/cgo's gcc_linux.c, gcc_libinit.c,
// gcc_stack_unix.c, gcc_setenv.c and crosscall1 in gcc_386.S (see
// NOTICE). Every function is entered from C or from runtime·asmcgocall
// with its arguments on the stack (the first at 4(SP) on entry), keeps
// BX, SI, DI and BP, and aligns SP to 16 bytes before calling libc.
//
// Each one opens the same frame: BP is the entry SP minus 4, so the
// arguments are at 8(BP), 12(BP), ...; the outgoing arguments of libc
// calls are at 0(SP), 4(SP), ...

#define PROLOGUE(size) \
	PUSHL	BP \
	MOVL	SP, BP \
	PUSHL	BX \
	PUSHL	SI \
	PUSHL	DI \
	SUBL	$size, SP \
	ANDL	$~15, SP

#define EPILOGUE \
	LEAL	-12(BP), SP \
	POPL	DI \
	POPL	SI \
	POPL	BX \
	POPL	BP

// x_cgo_init(G *g, void (*setg)(void*), void **tlsg, void **tlsbase) runs
// once from rt0_go on the main thread. It keeps setg_gcc for threadentry
// and sets g0's stack.lo from the thread's real stack (_cgo_set_stacklo).
//   0(SP) argument, 16(SP) uintptr bounds[2]
TEXT x_cgo_init_tr(SB),NOSPLIT|NOFRAME,$0-0
	PROLOGUE(32)
	MOVL	8(BP), BX		// g
	MOVL	12(BP), AX
	MOVL	AX, ·setgGCC(SB)
	MOVL	$0, 16(SP)
	LEAL	16(SP), AX
	MOVL	AX, 0(SP)
	CALL	x_cgo_getstackbound_tr(SB)
	MOVL	16(SP), AX
	TESTL	AX, AX
	JZ	keep			// unknown: keep the runtime's estimate
	CMPL	AX, 4(BX)		// g->stack.hi
	JAE	bad
	MOVL	AX, 0(BX)		// g->stack.lo
keep:
	EPILOGUE
	RET
bad:
	CALL	libc_abort(SB)
	RET

// x_cgo_getstackbound(uintptr bounds[2]) stores the calling thread's
// stack [lo, hi) from pthread_getattr_np.
//   0(SP) arguments, 16(SP) pthread_attr_t (36 bytes; 64 kept),
//   80(SP) addr, 84(SP) size
TEXT x_cgo_getstackbound_tr(SB),NOSPLIT|NOFRAME,$0-0
	PROLOGUE(96)
	MOVL	8(BP), BX
	MOVL	$0, 80(SP)
	MOVL	$0, 84(SP)
	LEAL	16(SP), AX
	MOVL	AX, 0(SP)
	CALL	libc_pthread_attr_init(SB)	// needed before glibc 2.32 (Go #65625)
	CALL	libc_pthread_self(SB)
	MOVL	AX, 0(SP)
	LEAL	16(SP), AX
	MOVL	AX, 4(SP)
	CALL	libc_pthread_getattr_np(SB)
	LEAL	16(SP), AX
	MOVL	AX, 0(SP)
	LEAL	80(SP), AX
	MOVL	AX, 4(SP)
	LEAL	84(SP), AX
	MOVL	AX, 8(SP)
	CALL	libc_pthread_attr_getstack(SB)
	LEAL	16(SP), AX
	MOVL	AX, 0(SP)
	CALL	libc_pthread_attr_destroy(SB)
	MOVL	80(SP), AX
	MOVL	AX, 0(BX)
	ADDL	84(SP), AX
	MOVL	AX, 4(BX)
	EPILOGUE
	RET

// x_cgo_thread_start(ThreadStart *ts) makes a detached pthread that runs
// ts->fn (runtime·mstart) with g = ts->g, with every signal blocked while
// the thread is created; pthread_create is retried on EAGAIN up to 20
// times, sleeping 1, 2, ... ms (_cgo_try_pthread_create).
//
// SI holds the malloc'd copy of ThreadStart. Frame:
//   0(SP)   outgoing arguments (16 bytes)
//   16(SP)  pthread_attr_t (36 bytes; 64 kept)
//   80(SP)  size_t stack size
//   84(SP)  pthread_t
//   88(SP)  sigset_t ign (128 bytes), reused as the retry timespec
//   216(SP) sigset_t oset (128 bytes)
//   344(SP) pthread_create result
//   348(SP) tries
TEXT x_cgo_thread_start_tr(SB),NOSPLIT|NOFRAME,$0-0
	PROLOGUE(368)
	MOVL	8(BP), BX

	MOVL	$12, 0(SP)		// sizeof(ThreadStart): g, tls, fn
	CALL	libc_malloc(SB)
	TESTL	AX, AX
	JZ	fail
	MOVL	0(BX), CX
	MOVL	CX, 0(AX)
	MOVL	4(BX), CX
	MOVL	CX, 4(AX)
	MOVL	8(BX), CX
	MOVL	CX, 8(AX)
	MOVL	AX, SI

	LEAL	88(SP), AX
	MOVL	AX, 0(SP)
	CALL	libc_sigfillset(SB)
	MOVL	$2, 0(SP)		// SIG_SETMASK
	LEAL	88(SP), AX
	MOVL	AX, 4(SP)
	LEAL	216(SP), AX
	MOVL	AX, 8(SP)
	CALL	libc_pthread_sigmask(SB)

	LEAL	16(SP), AX
	MOVL	AX, 0(SP)
	CALL	libc_pthread_attr_init(SB)
	LEAL	16(SP), AX
	MOVL	AX, 0(SP)
	MOVL	$1, 4(SP)		// PTHREAD_CREATE_DETACHED
	CALL	libc_pthread_attr_setdetachstate(SB)
	LEAL	16(SP), AX
	MOVL	AX, 0(SP)
	LEAL	80(SP), AX
	MOVL	AX, 4(SP)
	CALL	libc_pthread_attr_getstacksize(SB)
	// Leave stack.lo 0 and set stack.hi to the size; mstart does the rest.
	MOVL	0(SI), CX		// ts->g
	MOVL	80(SP), AX
	MOVL	AX, 4(CX)		// g->stack.hi

	MOVL	$0, 348(SP)
retry:
	LEAL	84(SP), AX
	MOVL	AX, 0(SP)
	LEAL	16(SP), AX
	MOVL	AX, 4(SP)
	MOVL	$threadentry_tr(SB), 8(SP)
	MOVL	SI, 12(SP)
	CALL	libc_pthread_create(SB)
	MOVL	AX, 344(SP)
	CMPL	AX, $11			// EAGAIN
	JNE	created
	MOVL	348(SP), AX
	INCL	AX
	MOVL	AX, 348(SP)
	CMPL	AX, $20
	JGE	created
	IMULL	$1000000, AX		// (tries+1) ms
	MOVL	$0, 88(SP)		// tv_sec
	MOVL	AX, 92(SP)		// tv_nsec
	LEAL	88(SP), AX
	MOVL	AX, 0(SP)
	MOVL	$0, 4(SP)
	CALL	libc_nanosleep(SB)
	JMP	retry
created:
	MOVL	$2, 0(SP)
	LEAL	216(SP), AX
	MOVL	AX, 4(SP)
	MOVL	$0, 8(SP)
	CALL	libc_pthread_sigmask(SB)
	LEAL	16(SP), AX
	MOVL	AX, 0(SP)
	CALL	libc_pthread_attr_destroy(SB)

	MOVL	344(SP), AX
	TESTL	AX, AX
	JNZ	fail

	EPILOGUE
	RET
fail:
	CALL	libc_abort(SB)
	RET

// threadentry(void *v) is the pthread start routine: it frees the copy of
// ThreadStart, sets g through setg_gcc and calls mstart, like crosscall1.
// Go code uses BP as a general register, so the entry SP is kept at
// 12(SP) rather than in BP; mstart returns with SP as it was.
TEXT threadentry_tr(SB),NOSPLIT|NOFRAME,$0-0
	PUSHL	BP
	PUSHL	BX
	PUSHL	SI
	PUSHL	DI
	MOVL	SP, CX
	SUBL	$16, SP
	ANDL	$~15, SP
	MOVL	CX, 12(SP)
	MOVL	20(CX), BX		// v
	MOVL	0(BX), SI		// g
	MOVL	8(BX), DI		// fn
	MOVL	BX, 0(SP)
	CALL	libc_free(SB)
	MOVL	SI, 0(SP)
	MOVL	·setgGCC(SB), AX
	CALL	AX
	CALL	DI
	MOVL	12(SP), SP
	POPL	DI
	POPL	SI
	POPL	BX
	POPL	BP
	XORL	AX, AX
	RET

// x_cgo_notify_runtime_init_done wakes C threads waiting to call into Go.
// There are none without callbacks.
TEXT x_cgo_notify_tr(SB),NOSPLIT|NOFRAME,$0-0
	RET

// x_cgo_setenv(char **arg): setenv(arg[0], arg[1], 1), so C sees os.Setenv.
TEXT x_cgo_setenv_tr(SB),NOSPLIT|NOFRAME,$0-0
	PROLOGUE(16)
	MOVL	8(BP), BX
	MOVL	0(BX), AX
	MOVL	AX, 0(SP)
	MOVL	4(BX), AX
	MOVL	AX, 4(SP)
	MOVL	$1, 8(SP)
	CALL	libc_setenv(SB)
	EPILOGUE
	RET

// x_cgo_unsetenv(char **arg): unsetenv(arg[0]).
TEXT x_cgo_unsetenv_tr(SB),NOSPLIT|NOFRAME,$0-0
	PROLOGUE(16)
	MOVL	8(BP), BX
	MOVL	0(BX), AX
	MOVL	AX, 0(SP)
	CALL	libc_unsetenv(SB)
	EPILOGUE
	RET

// The runtime's hook variables (runtime/cgo.go). Defining them with
// content overrides the runtime's zero definitions, as runtime/cgo does.
GLOBL	x_cgo_pthread_key_created(SB), NOPTR, $4

GLOBL	_cgo_init(SB), NOPTR, $4
DATA	_cgo_init(SB)/4, $x_cgo_init_tr(SB)
GLOBL	_cgo_thread_start(SB), NOPTR, $4
DATA	_cgo_thread_start(SB)/4, $x_cgo_thread_start_tr(SB)
GLOBL	_cgo_notify_runtime_init_done(SB), NOPTR, $4
DATA	_cgo_notify_runtime_init_done(SB)/4, $x_cgo_notify_tr(SB)
GLOBL	_cgo_pthread_key_created(SB), NOPTR, $4
DATA	_cgo_pthread_key_created(SB)/4, $x_cgo_pthread_key_created(SB)
GLOBL	_cgo_getstackbound(SB), NOPTR, $4
DATA	_cgo_getstackbound(SB)/4, $x_cgo_getstackbound_tr(SB)
