//go:build !purego

#include "textflag.h"

// PAIR mixes the two pixels at off of a and b into eight words of out.
// X6 and X7 hold the weights, X8 one half.
#define PAIR(off, out, t1, t2, t3) \
	MOVOU     off(SI), out \
	MOVOU     off(DX), t2  \
	MOVO      out, t1      \
	PMULLW    X6, out      \
	PMULHUW   X6, t1       \
	MOVO      t2, t3       \
	PMULLW    X7, t2       \
	PMULHUW   X7, t3       \
	MOVO      t2, X9       \
	PUNPCKLWL t3, t2       \
	PUNPCKHWL t3, X9       \
	MOVO      out, t3      \
	PUNPCKLWL t1, out      \
	PUNPCKHWL t1, t3       \
	PADDL     t2, out      \
	PADDL     X9, t3       \
	PADDL     X8, out      \
	PADDL     X8, t3       \
	PSRLL     $16, out     \
	PSRLL     $16, t3      \
	PACKSSLW  t3, out

// func mixRows(dst []byte, a, b []uint64, w0, w1 uint64)
TEXT ·mixRows(SB), NOSPLIT, $0-88
	MOVQ dst_base+0(FP), DI
	MOVQ a_base+24(FP), SI
	MOVQ a_len+32(FP), CX
	MOVQ b_base+48(FP), DX

	// The weights, at most 256, in all eight words.
	MOVQ    w0+72(FP), X6
	PSHUFLW $0, X6, X6
	PSHUFD  $0, X6, X6
	MOVQ    w1+80(FP), X7
	PSHUFLW $0, X7, X7
	PSHUFD  $0, X7, X7
	MOVL    $0x8000, AX
	MOVQ    AX, X8
	PSHUFD  $0, X8, X8

loop:
	CMPQ CX, $4
	JLT  done
	PAIR(0, X0, X1, X2, X3)
	PAIR(16, X4, X1, X2, X3)
	PACKUSWB X4, X0
	MOVOU    X0, (DI)
	ADDQ     $32, SI
	ADDQ     $32, DX
	ADDQ     $16, DI
	SUBQ     $4, CX
	JMP      loop

done:
	RET
