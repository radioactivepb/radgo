//go:build linux && arm64 && !cgo

// Adapted: from the Go runtime's runtime/cgo, Go 1.24.7 (BSD-style
// license; see NOTICE for the parts and the license text).

#include "textflag.h"

// The "fake cgo" runtime hooks, in the AAPCS64 C ABI: Go assembly
// translations of runtime/cgo's gcc_linux_arm64.c, gcc_libinit.c,
// gcc_stack_unix.c, gcc_setenv.c and crosscall1 in gcc_arm64.S (see
// NOTICE), the same functions as fakecgo_linux_amd64.s. Every function is
// entered from C or from runtime·asmcgocall on a system stack with RSP
// 16-byte aligned.
//
// Registers: C expects x19-x28, x29 and d8-d15 back unchanged, and x18 is
// the platform register, which nothing here touches. Go's assembler uses
// R27 (REGTMP) for itself whenever an instruction loads or stores a
// symbol (·setgGCC) or uses a constant it cannot encode, so every
// function that calls out or does either saves R27 with the other
// callee-saved registers it uses, and nothing keeps a value in R27.
// (Branch veneers, Go's linker trampolines and the system linker's
// alike, use x16/x17, which C does not expect back.) R28 is Go's g: only threadentry_tr changes it (through
// setg_gcc, as crosscall1 does), and it restores the C caller's value.

// x_cgo_init(G *g, void (*setg)(void*), void **tlsg, void **tlsbase) runs
// once from rt0_go on the main thread. It keeps setg_gcc for threadentry
// and sets g0's stack.lo from the thread's real stack (_cgo_set_stacklo).
// tlsg and tlsbase are only used on Android.
//   0(RSP) x29, x30; 16(RSP) x19, x27; 32(RSP) uintptr bounds[2]
TEXT x_cgo_init_tr(SB),NOSPLIT|NOFRAME,$0-0
	STP.W	(R29, R30), -48(RSP)
	STP	(R19, R27), 16(RSP)
	MOVD	RSP, R29
	MOVD	R0, R19			// g
	MOVD	R1, ·setgGCC(SB)
	ADD	$32, RSP, R0
	BL	x_cgo_getstackbound_tr(SB)
	MOVD	32(RSP), R0
	CBZ	R0, keep		// unknown: keep the runtime's estimate
	MOVD	8(R19), R1		// g->stack.hi
	CMP	R1, R0
	BHS	bad
	MOVD	R0, 0(R19)		// g->stack.lo
keep:
	LDP	16(RSP), (R19, R27)
	LDP.P	48(RSP), (R29, R30)
	RET
bad:
	BL	libc_abort(SB)
	RET

// x_cgo_getstackbound(uintptr bounds[2]) stores the calling thread's
// stack [lo, hi) from pthread_getattr_np.
//   0(RSP) x29, x30; 16(RSP) x19, x27;
//   32(RSP) pthread_attr_t (64 bytes), 96(RSP) addr, 104(RSP) size
TEXT x_cgo_getstackbound_tr(SB),NOSPLIT|NOFRAME,$0-0
	STP.W	(R29, R30), -112(RSP)
	STP	(R19, R27), 16(RSP)
	MOVD	RSP, R29
	MOVD	R0, R19
	MOVD	ZR, 96(RSP)
	MOVD	ZR, 104(RSP)
	ADD	$32, RSP, R0
	BL	libc_pthread_attr_init(SB)	// needed before glibc 2.32 (Go #65625)
	BL	libc_pthread_self(SB)
	ADD	$32, RSP, R1
	BL	libc_pthread_getattr_np(SB)
	ADD	$32, RSP, R0
	ADD	$96, RSP, R1
	ADD	$104, RSP, R2
	BL	libc_pthread_attr_getstack(SB)
	ADD	$32, RSP, R0
	BL	libc_pthread_attr_destroy(SB)
	MOVD	96(RSP), R0
	MOVD	R0, 0(R19)
	MOVD	104(RSP), R1
	ADD	R1, R0
	MOVD	R0, 8(R19)
	LDP	16(RSP), (R19, R27)
	LDP.P	112(RSP), (R29, R30)
	RET

// x_cgo_thread_start(ThreadStart *ts) makes a detached pthread that runs
// ts->fn (runtime·mstart) with g = ts->g, with every signal blocked while
// the thread is created; pthread_create is retried on EAGAIN up to 20
// times, sleeping 1, 2, ... ms (_cgo_try_pthread_create).
//
// Frame (RSP 16-byte aligned):
//   0(RSP)   x29, x30
//   16(RSP)  x19, x20 (ts, the malloc'd copy)
//   32(RSP)  x21, x22 (tries, pthread_create result)
//   48(RSP)  x27
//   64(RSP)  pthread_attr_t (64 bytes)
//   128(RSP) size_t stack size
//   136(RSP) pthread_t
//   144(RSP) sigset_t ign (128 bytes), reused as the retry timespec
//   272(RSP) sigset_t oset (128 bytes)
TEXT x_cgo_thread_start_tr(SB),NOSPLIT|NOFRAME,$0-0
	STP.W	(R29, R30), -400(RSP)
	STP	(R19, R20), 16(RSP)
	STP	(R21, R22), 32(RSP)
	MOVD	R27, 48(RSP)
	MOVD	RSP, R29
	MOVD	R0, R19

	MOVD	$24, R0			// sizeof(ThreadStart): g, tls, fn
	BL	libc_malloc(SB)
	CBZ	R0, fail
	MOVD	0(R19), R1
	MOVD	R1, 0(R0)
	MOVD	8(R19), R1
	MOVD	R1, 8(R0)
	MOVD	16(R19), R1
	MOVD	R1, 16(R0)
	MOVD	R0, R20

	ADD	$144, RSP, R0
	BL	libc_sigfillset(SB)
	MOVD	$2, R0			// SIG_SETMASK
	ADD	$144, RSP, R1
	ADD	$272, RSP, R2
	BL	libc_pthread_sigmask(SB)

	ADD	$64, RSP, R0
	BL	libc_pthread_attr_init(SB)
	ADD	$64, RSP, R0
	MOVD	$1, R1			// PTHREAD_CREATE_DETACHED
	BL	libc_pthread_attr_setdetachstate(SB)
	ADD	$64, RSP, R0
	ADD	$128, RSP, R1
	BL	libc_pthread_attr_getstacksize(SB)
	// Leave stack.lo 0 and set stack.hi to the size; mstart does the rest.
	MOVD	0(R20), R1		// ts->g
	MOVD	128(RSP), R2
	MOVD	R2, 8(R1)		// g->stack.hi

	MOVD	$0, R21
retry:
	ADD	$136, RSP, R0
	ADD	$64, RSP, R1
	MOVD	$threadentry_tr(SB), R2
	MOVD	R20, R3
	BL	libc_pthread_create(SB)
	MOVWU	R0, R22			// an int: the upper half is undefined
	CMP	$11, R22		// EAGAIN
	BNE	created
	ADD	$1, R21
	CMP	$20, R21
	BGE	created
	MOVD	$1000000, R1
	MUL	R21, R1			// (tries+1) ms
	MOVD	ZR, 144(RSP)		// tv_sec
	MOVD	R1, 152(RSP)		// tv_nsec
	ADD	$144, RSP, R0
	MOVD	$0, R1
	BL	libc_nanosleep(SB)
	B	retry
created:
	MOVD	$2, R0
	ADD	$272, RSP, R1
	MOVD	$0, R2
	BL	libc_pthread_sigmask(SB)
	ADD	$64, RSP, R0
	BL	libc_pthread_attr_destroy(SB)

	CBNZ	R22, fail

	MOVD	48(RSP), R27
	LDP	32(RSP), (R21, R22)
	LDP	16(RSP), (R19, R20)
	LDP.P	400(RSP), (R29, R30)
	RET
fail:
	BL	libc_abort(SB)
	RET

// threadentry(void *v) is the pthread start routine: it frees the copy of
// ThreadStart, sets g through setg_gcc and calls mstart, like crosscall1.
// Go code clobbers every register but RSP, so it saves all of C's
// callee-saved registers, d8-d15 included (crosscall1 leaves those out;
// saving them costs nothing and keeps glibc's start_thread safe).
//   0(RSP) x29, x30; 16(RSP)-95(RSP) x19-x28; 96(RSP)-159(RSP) d8-d15
TEXT threadentry_tr(SB),NOSPLIT|NOFRAME,$0-0
	STP.W	(R29, R30), -160(RSP)
	STP	(R19, R20), 16(RSP)
	STP	(R21, R22), 32(RSP)
	STP	(R23, R24), 48(RSP)
	STP	(R25, R26), 64(RSP)
	STP	(R27, g), 80(RSP)
	FSTPD	(F8, F9), 96(RSP)
	FSTPD	(F10, F11), 112(RSP)
	FSTPD	(F12, F13), 128(RSP)
	FSTPD	(F14, F15), 144(RSP)
	MOVD	RSP, R29
	MOVD	0(R0), R19		// g
	MOVD	16(R0), R20		// fn
	BL	libc_free(SB)		// v is still in R0
	MOVD	R19, R0
	MOVD	·setgGCC(SB), R1
	BL	(R1)
	BL	(R20)
	FLDPD	144(RSP), (F14, F15)
	FLDPD	128(RSP), (F12, F13)
	FLDPD	112(RSP), (F10, F11)
	FLDPD	96(RSP), (F8, F9)
	LDP	80(RSP), (R27, g)
	LDP	64(RSP), (R25, R26)
	LDP	48(RSP), (R23, R24)
	LDP	32(RSP), (R21, R22)
	LDP	16(RSP), (R19, R20)
	LDP.P	160(RSP), (R29, R30)
	MOVD	$0, R0
	RET

// x_cgo_notify_runtime_init_done wakes C threads waiting to call into Go.
// There are none without callbacks.
TEXT x_cgo_notify_tr(SB),NOSPLIT|NOFRAME,$0-0
	RET

// x_cgo_setenv(char **arg): setenv(arg[0], arg[1], 1), so C sees os.Setenv.
// A tail call: the libc function returns straight to the caller.
TEXT x_cgo_setenv_tr(SB),NOSPLIT|NOFRAME,$0-0
	MOVD	8(R0), R1
	MOVD	0(R0), R0
	MOVD	$1, R2
	B	libc_setenv(SB)

// x_cgo_unsetenv(char **arg): unsetenv(arg[0]).
TEXT x_cgo_unsetenv_tr(SB),NOSPLIT|NOFRAME,$0-0
	MOVD	0(R0), R0
	B	libc_unsetenv(SB)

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
