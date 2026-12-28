// butterfliesGo with NEON, four butterflies at once. Its results differ
// from the Go code by rounding in the last bits at most, since the
// compiler joins multiplications and additions there as it sees fit.

#include "textflag.h"

// The Go assembler has no names for these; d = n op m, on four floats.
#define FADD(m, n, d) WORD $(0x4E20D400 | (m)<<16 | (n)<<5 | (d))
#define FSUB(m, n, d) WORD $(0x4EA0D400 | (m)<<16 | (n)<<5 | (d))
#define FMUL(m, n, d) WORD $(0x6E20DC00 | (m)<<16 | (n)<<5 | (d))

// func butterflies(z, w []cpx)
TEXT ·butterflies(SB), NOSPLIT, $0-48
	MOVD z_base+0(FP), R0
	MOVD z_len+8(FP), R1
	MOVD w_base+24(FP), R2
	MOVD w_len+32(FP), R3
	ADD  R1<<3, R0, R1  // the end of z
	LSL  $3, R3         // bytes of w and of half a transform

block:
	ADD  R3<<1, R0, R4  // the end of this transform
	CMP  R1, R4
	BHI  done
	ADD  R3, R0, R5     // hi
	MOVD R2, R6         // w
	ADD  R3, R0, R7     // the end of lo

four:
	VLD2.P 32(R5), [V2.S4, V3.S4] // br, bi
	VLD2.P 32(R6), [V4.S4, V5.S4] // tr, ti
	VLD2   (R0), [V0.S4, V1.S4]   // ar, ai
	FMUL(4, 2, 6)                 // br*tr
	VFMLS  V5.S4, V3.S4, V6.S4    // - bi*ti
	FMUL(5, 2, 7)                 // br*ti
	VFMLA  V4.S4, V3.S4, V7.S4    // + bi*tr
	FADD(6, 0, 16)
	FADD(7, 1, 17)
	FSUB(6, 0, 18)
	FSUB(7, 1, 19)
	VST2.P [V16.S4, V17.S4], 32(R0)
	SUB    $32, R5
	VST2.P [V18.S4, V19.S4], 32(R5)
	CMP    R7, R0
	BLO    four

	MOVD R4, R0
	B    block

done:
	RET
