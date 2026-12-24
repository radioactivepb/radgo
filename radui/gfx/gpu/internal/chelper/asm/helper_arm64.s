#include "textflag.h"

// The helper process's code for arm64. See asm.go for what it may use.
//
// R19 = the table, 64 KiB after the code: __libc_start_main, dlopen,
// dlsym, the arena's address, the arena's size.

// start is at offset 0 of the code page, the ELF entry point.
TEXT ·start(SB), NOSPLIT|NOFRAME, $0
	WORD $0x10080013            // ADR 0x10000(PC), R19
	MOVD R0, R5                 // rtld_fini
	MOVD (RSP), R1              // argc
	ADD  $8, RSP, R2            // argv
	SUB  $0x10000, R19, R0
	ADD  $0x100, R0             // main
	MOVD ZR, R3                 // init
	MOVD ZR, R4                 // fini
	MOVD RSP, R6                // stack_end
	MOVD (0*8)(R19), R7
	BL   (R7)
	BRK

// loop, the C main function, is at offset 0x100 of the code page.
TEXT ·loop(SB), NOSPLIT|NOFRAME, $0
	WORD $0x1007f813            // ADR 0xff00(PC), R19
	// RSP+0..31 the stack arguments of a call, 32..95 its register
	// arguments, 96 the message.
	SUB $112, RSP

	// mmap(arena, size, READ|WRITE, SHARED|FIXED_NOREPLACE, 5, 0)
	MOVD (3*8)(R19), R0
	MOVD (4*8)(R19), R1
	MOVD $3, R2
	MOVD $1, R3
	MOVK $(0x10<<16), R3
	MOVD $5, R4
	MOVD ZR, R5
	MOVD $222, R8
	SVC
	MOVD (3*8)(R19), R20
	CMP  R0, R20
	MOVD $101, R0 // exitClash
	BNE  exit

	// madvise(arena, size, MADV_DONTDUMP): the core dump of a driver that
	// crashes must not hold the app's pictures, nor keep it waiting while
	// they are written. A kernel that can't is no reason to stop.
	MOVD R20, R0
	MOVD (4*8)(R19), R1
	MOVD $16, R2
	MOVD $233, R8
	SVC

	MOVD (1*8)(R19), R1
	MOVD R1, 0(R20)
	MOVD (2*8)(R19), R1
	MOVD R1, 8(R20)

	// close_range(5, ~0, 0): the memory, this program and whatever the
	// app inherited itself.
	MOVD $5, R0
	MOVW $-1, R1
	MOVD ZR, R2
	MOVD $436, R8
	SVC
	CBZ  R0, ready
	MOVD $65535, R21 // before Linux 5.9
closing:
	MOVD R21, R0
	MOVD $57, R8
	SVC
	SUB  $1, R21
	CMP  $5, R21
	BGE  closing

ready:
	// fcntl(3 and 4, F_SETFD, FD_CLOEXEC): a program that a driver starts
	// must not keep the sockets open.
	MOVD $3, R21
keep:
	MOVD R21, R0
	MOVD $2, R1
	MOVD $1, R2
	MOVD $25, R8
	SVC
	ADD  $1, R21
	CMP  $4, R21
	BLE  keep
	MOVD ZR, R23

answer:
	// write(3, &done, 8)
	MOVD R23, 96(RSP)
	MOVD $3, R0
	ADD  $96, RSP, R1
	MOVD $8, R2
	MOVD $64, R8
	SVC
	CMN  $4, R0 // EINTR
	BEQ  answer

wait:
	// read(3, &batch, 8): the address of a batch, or the end.
	MOVD $3, R0
	ADD  $96, RSP, R1
	MOVD $8, R2
	MOVD $63, R8
	SVC
	CMN  $4, R0 // EINTR
	BEQ  wait
	CMP  $8, R0
	MOVD ZR, R0
	BNE  exit
	MOVD 96(RSP), R22
	MOVD (R22), R21     // calls left
	ADD  $16, R22, R20  // the next call
	MOVD ZR, R23        // calls done
	B    next

call:
	MOVD 16(R20), R10 // load bits
	ADD  $32, R20, R11
	MOVD ZR, R9
arg:
	MOVD (R11)(R9<<3), R12
	LSR  R9, R10, R13
	TBZ  $0, R13, value
	MOVD (R12), R12
value:
	ADD  $32, RSP, R14
	SUB  $64, RSP, R15
	CMP  $8, R9
	CSEL GE, R15, R14, R14 // arguments 8..11 go to the stack
	MOVD R12, (R14)(R9<<3)
	ADD  $1, R9
	CMP  $12, R9
	BLT  arg
	LDP  32(RSP), (R0, R1)
	LDP  48(RSP), (R2, R3)
	LDP  64(RSP), (R4, R5)
	LDP  80(RSP), (R6, R7)
	MOVD (R20), R16
	MOVD (R16), R16
	BL   (R16)
	MOVD 24(R20), R1
	MOVD R0, (R1)
	MOVD 8(R20), R1
	CBZ  R1, ok
	TBNZ $31, R0, answer
ok:
	ADD  $1, R23
	ADD  $128, R20
	SUB  $1, R21
next:
	CBNZ R21, call
	B    answer

exit:
	MOVD $94, R8 // exit_group
	SVC
	BRK
