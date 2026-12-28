#include "textflag.h"

// The helper process's code for amd64. See asm.go for what it may use.
//
// BX = the table, one page after the code: __libc_start_main, dlopen,
// dlsym, the arena's address, the arena's size.

// start is at offset 0 of the code page, the ELF entry point.
TEXT ·start(SB), NOSPLIT|NOFRAME, $0
	BYTE $0x48; BYTE $0x8d; BYTE $0x1d; LONG $0x0ff9 // LEAQ 0x1000-7(IP), BX
	MOVQ DX, R9                  // rtld_fini
	MOVQ (SP), SI                // argc
	LEAQ 8(SP), DX               // argv
	LEAQ (0x100-0x1000)(BX), DI  // main
	XORL CX, CX                  // init
	XORL R8, R8                  // fini
	MOVQ SP, AX
	ANDQ $~15, SP
	PUSHQ AX
	PUSHQ AX                     // stack_end
	CALL (0*8)(BX)
	INT $3

// loop, the C main function, is at offset 0x100 of the code page.
TEXT ·loop(SB), NOSPLIT|NOFRAME, $0
	BYTE $0x48; BYTE $0x8d; BYTE $0x1d; LONG $0x0ef9 // LEAQ 0x1000-0x100-7(IP), BX
	// SP is 8 below a multiple of 16: 0..47 the stack arguments of a
	// call, 48..95 its register arguments, 96 the message.
	SUBQ $120, SP

	// mmap(arena, size, READ|WRITE, SHARED|FIXED_NOREPLACE, 5, 0)
	MOVQ (3*8)(BX), DI
	MOVQ (4*8)(BX), SI
	MOVL $3, DX
	MOVL $0x100001, R10
	MOVL $5, R8
	XORL R9, R9
	MOVL $9, AX
	SYSCALL
	MOVQ (3*8)(BX), R12
	MOVL $101, DI // exitClash
	CMPQ AX, R12
	JNE  exit

	// madvise(arena, size, MADV_DONTDUMP): the core dump of a driver that
	// crashes must not hold the app's pictures, nor keep it waiting while
	// they are written. A kernel that can't is no reason to stop.
	MOVQ R12, DI
	MOVQ (4*8)(BX), SI
	MOVL $16, DX
	MOVL $28, AX
	SYSCALL

	MOVQ (1*8)(BX), AX
	MOVQ AX, 0(R12)
	MOVQ (2*8)(BX), AX
	MOVQ AX, 8(R12)

	// close_range(5, ~0, 0): the memory, this program and whatever the
	// app inherited itself.
	MOVL $5, DI
	MOVL $-1, SI
	XORL DX, DX
	MOVL $436, AX
	SYSCALL
	TESTQ AX, AX
	JEQ  ready
	MOVL $65535, R13 // before Linux 5.9
closing:
	MOVL R13, DI
	MOVL $3, AX
	SYSCALL
	DECQ R13
	CMPQ R13, $5
	JGE  closing

ready:
	// fcntl(3 and 4, F_SETFD, FD_CLOEXEC): a program that a driver starts
	// must not keep the sockets open.
	MOVL $3, R13
keep:
	MOVL R13, DI
	MOVL $2, SI
	MOVL $1, DX
	MOVL $72, AX
	SYSCALL
	INCQ R13
	CMPQ R13, $4
	JLE  keep
	XORL R15, R15

answer:
	// write(3, &done, 8)
	MOVQ R15, 96(SP)
	MOVL $3, DI
	LEAQ 96(SP), SI
	MOVL $8, DX
	MOVL $1, AX
	SYSCALL
	CMPQ AX, $-4 // EINTR
	JEQ  answer

wait:
	// read(3, &batch, 8): the address of a batch, or the end.
	MOVL $3, DI
	LEAQ 96(SP), SI
	MOVL $8, DX
	XORL AX, AX
	SYSCALL
	CMPQ AX, $-4 // EINTR
	JEQ  wait
	XORL DI, DI
	CMPQ AX, $8
	JNE  exit
	MOVQ 96(SP), R14
	MOVQ (R14), R13   // calls left
	LEAQ 16(R14), R12 // the next call
	XORL R15, R15     // calls done
	JMP  next

call:
	MOVQ 16(R12), R10 // load bits
	XORL CX, CX
arg:
	MOVQ 32(R12)(CX*8), AX
	BTQ  CX, R10
	JCC  value
	MOVQ (AX), AX
value:
	LEAQ 48(SP)(CX*8), DX
	LEAQ -48(SP)(CX*8), SI
	CMPQ CX, $6
	CMOVQGE SI, DX // arguments 6..11 go to the stack
	MOVQ AX, (DX)
	INCQ CX
	CMPQ CX, $12
	JLT  arg
	MOVQ 48(SP), DI
	MOVQ 56(SP), SI
	MOVQ 64(SP), DX
	MOVQ 72(SP), CX
	MOVQ 80(SP), R8
	MOVQ 88(SP), R9
	MOVQ (R12), R11
	XORL AX, AX // no vector arguments, for variadic functions
	CALL (R11)
	MOVQ 24(R12), DX
	MOVQ AX, (DX)
	CMPQ 8(R12), $0
	JEQ  ok
	TESTL AX, AX
	JLT  answer
ok:
	INCQ R15
	ADDQ $128, R12
	DECQ R13
next:
	TESTQ R13, R13
	JNE  call
	JMP  answer

exit:
	MOVL $231, AX // exit_group
	SYSCALL
	INT $3
