// butterfliesGo with SSE2, two butterflies at once. The products and sums
// are those of Cpx.Mul in the same order, so the results are the same to
// the last bit.

#include "textflag.h"

// The signs of the first and the third value: taken off bi*ti, not added.
DATA negateReals<>+0(SB)/4, $0x80000000
DATA negateReals<>+4(SB)/4, $0x00000000
DATA negateReals<>+8(SB)/4, $0x80000000
DATA negateReals<>+12(SB)/4, $0x00000000
GLOBL negateReals<>(SB), RODATA|NOPTR, $16

// func butterflies(z, w []cpx)
TEXT ·butterflies(SB), NOSPLIT, $0-48
	MOVQ z_base+0(FP), DI
	MOVQ z_len+8(FP), CX
	MOVQ w_base+24(FP), SI
	MOVQ w_len+32(FP), DX
	SHLQ $3, CX            // bytes of z
	SHLQ $3, DX            // bytes of w and of half a transform
	LEAQ (DI)(CX*1), CX    // the end of z
	MOVOU negateReals<>(SB), X7

block:
	LEAQ (DI)(DX*2), AX    // the end of this transform
	CMPQ AX, CX
	JA   done
	LEAQ (DI)(DX*1), R8    // hi
	XORQ BX, BX

pair:
	MOVUPS (R8)(BX*1), X0  // br0 bi0 br1 bi1
	MOVUPS (SI)(BX*1), X1  // tr0 ti0 tr1 ti1
	MOVAPS X0, X2
	SHUFPS $0xA0, X2, X2   // br0 br0 br1 br1
	MULPS  X1, X2          // br*tr br*ti
	SHUFPS $0xF5, X0, X0   // bi0 bi0 bi1 bi1
	SHUFPS $0xB1, X1, X1   // ti0 tr0 ti1 tr1
	MULPS  X1, X0          // bi*ti bi*tr
	XORPS  X7, X0
	ADDPS  X0, X2          // b times t
	MOVUPS (DI)(BX*1), X3  // a
	MOVAPS X3, X4
	ADDPS  X2, X3
	SUBPS  X2, X4
	MOVUPS X3, (DI)(BX*1)
	MOVUPS X4, (R8)(BX*1)
	ADDQ   $16, BX
	CMPQ   BX, DX
	JB     pair

	MOVQ AX, DI
	JMP  block

done:
	RET
