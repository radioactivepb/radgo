// butterfliesGo with NEON, four butterflies at once, their real parts in
// one register and their imaginary parts in another. The results differ
// from those of the Go code by rounding in the last bits at most, since the
// compiler joins multiplications and additions there as it sees fit.

#include "textflag.h"

// The Go assembler has no names for these; d = n op m, on four floats.
#define FADD(m, n, d) WORD $(0x4E20D400 | (m)<<16 | (n)<<5 | (d))
#define FSUB(m, n, d) WORD $(0x4EA0D400 | (m)<<16 | (n)<<5 | (d))
#define FMUL(m, n, d) WORD $(0x6E20DC00 | (m)<<16 | (n)<<5 | (d))

// func butterfly2(y, x, turn *complex64, done, left int)
TEXT ·butterfly2(SB), NOSPLIT, $0-40
	MOVD y+0(FP), R0
	MOVD x+8(FP), R1
	MOVD turn+16(FP), R3
	MOVD done+24(FP), R4
	MOVD left+32(FP), R5
	LSL  $3, R4          // bytes of done values
	MUL  R5, R4, R6      // bytes between the inputs of a butterfly

place:
	VLD1R.P 4(R3), [V24.S4]
	VLD1R.P 4(R3), [V25.S4]
	MOVD R1, R7
	ADD  R6, R7, R8
	MOVD R0, R12
	ADD  R4, R12, R13
	ADD  R1, R4, R2    // where the inputs of this place end

values:
	VLD2.P 32(R7), [V0.S4, V1.S4]
	VLD2.P 32(R8), [V2.S4, V3.S4]
	FADD(2, 0, 4)
	FADD(3, 1, 5)
	VST2.P [V4.S4, V5.S4], 32(R12)
	FSUB(2, 0, 6)
	FSUB(3, 1, 7)
	FMUL(24, 6, 10)
	VFMLS V25.S4, V7.S4, V10.S4
	FMUL(25, 6, 11)
	VFMLA V24.S4, V7.S4, V11.S4
	VST2.P [V10.S4, V11.S4], 32(R13)

	CMP R2, R7
	BLO values

	ADD  R4, R1
	ADD  R4, R0
	ADD  R4, R0
	SUB  $1, R5
	CBNZ R5, place
	RET

// func butterfly3(y, x, turn *complex64, done, left int)
TEXT ·butterfly3(SB), NOSPLIT, $0-40
	MOVD y+0(FP), R0
	MOVD x+8(FP), R1
	MOVD turn+16(FP), R3
	MOVD done+24(FP), R4
	MOVD left+32(FP), R5
	LSL  $3, R4          // bytes of done values
	MUL  R5, R4, R6      // bytes between the inputs of a butterfly
	MOVW $0x3f5db3d7, R2 // h = 0.8660254037844386
	VDUP R2, V16.S4
	MOVW $0x3f000000, R2 // half = 0.5
	VDUP R2, V17.S4

place:
	VLD1R.P 4(R3), [V24.S4]
	VLD1R.P 4(R3), [V25.S4]
	VLD1R.P 4(R3), [V26.S4]
	VLD1R.P 4(R3), [V27.S4]
	MOVD R1, R7
	ADD  R6, R7, R8
	ADD  R6, R8, R9
	MOVD R0, R12
	ADD  R4, R12, R13
	ADD  R4, R13, R14
	ADD  R1, R4, R2    // where the inputs of this place end

values:
	VLD2.P 32(R7), [V0.S4, V1.S4]
	VLD2.P 32(R8), [V2.S4, V3.S4]
	VLD2.P 32(R9), [V4.S4, V5.S4]
	FADD(4, 2, 8)
	FADD(5, 3, 9)
	FSUB(4, 2, 10)
	FSUB(5, 3, 11)
	FMUL(17, 8, 12)
	FSUB(12, 0, 12)
	FMUL(17, 9, 13)
	FSUB(13, 1, 13)
	FADD(8, 0, 14)
	FADD(9, 1, 15)
	VST2.P [V14.S4, V15.S4], 32(R12)
	FMUL(16, 11, 20)
	FMUL(16, 10, 21)
	FADD(20, 12, 22)
	FSUB(21, 13, 23)
	FSUB(20, 12, 6)
	FADD(21, 13, 7)
	FMUL(24, 22, 0)
	VFMLS V25.S4, V23.S4, V0.S4
	FMUL(25, 22, 1)
	VFMLA V24.S4, V23.S4, V1.S4
	VST2.P [V0.S4, V1.S4], 32(R13)
	FMUL(26, 6, 2)
	VFMLS V27.S4, V7.S4, V2.S4
	FMUL(27, 6, 3)
	VFMLA V26.S4, V7.S4, V3.S4
	VST2.P [V2.S4, V3.S4], 32(R14)

	CMP R2, R7
	BLO values

	ADD  R4, R1
	ADD  R4, R0
	ADD  R4, R0
	ADD  R4, R0
	SUB  $1, R5
	CBNZ R5, place
	RET

// func butterfly4(y, x, turn *complex64, done, left int)
TEXT ·butterfly4(SB), NOSPLIT, $0-40
	MOVD y+0(FP), R0
	MOVD x+8(FP), R1
	MOVD turn+16(FP), R3
	MOVD done+24(FP), R4
	MOVD left+32(FP), R5
	LSL  $3, R4          // bytes of done values
	MUL  R5, R4, R6      // bytes between the inputs of a butterfly

place:
	VLD1R.P 4(R3), [V24.S4]
	VLD1R.P 4(R3), [V25.S4]
	VLD1R.P 4(R3), [V26.S4]
	VLD1R.P 4(R3), [V27.S4]
	VLD1R.P 4(R3), [V28.S4]
	VLD1R.P 4(R3), [V29.S4]
	MOVD R1, R7
	ADD  R6, R7, R8
	ADD  R6, R8, R9
	ADD  R6, R9, R10
	MOVD R0, R12
	ADD  R4, R12, R13
	ADD  R4, R13, R14
	ADD  R4, R14, R15
	ADD  R1, R4, R2    // where the inputs of this place end

values:
	VLD2.P 32(R7), [V0.S4, V1.S4]
	VLD2.P 32(R8), [V2.S4, V3.S4]
	VLD2.P 32(R9), [V4.S4, V5.S4]
	VLD2.P 32(R10), [V6.S4, V7.S4]
	FADD(4, 0, 8)
	FADD(5, 1, 9)
	FSUB(4, 0, 10)
	FSUB(5, 1, 11)
	FADD(6, 2, 12)
	FADD(7, 3, 13)
	FSUB(6, 2, 14)
	FSUB(7, 3, 15)
	FADD(12, 8, 16)
	FADD(13, 9, 17)
	VST2.P [V16.S4, V17.S4], 32(R12)
	FSUB(12, 8, 18)
	FSUB(13, 9, 19)
	FADD(15, 10, 20)
	FSUB(14, 11, 21)
	FSUB(15, 10, 22)
	FADD(14, 11, 23)
	FMUL(24, 20, 0)
	VFMLS V25.S4, V21.S4, V0.S4
	FMUL(25, 20, 1)
	VFMLA V24.S4, V21.S4, V1.S4
	VST2.P [V0.S4, V1.S4], 32(R13)
	FMUL(26, 18, 2)
	VFMLS V27.S4, V19.S4, V2.S4
	FMUL(27, 18, 3)
	VFMLA V26.S4, V19.S4, V3.S4
	VST2.P [V2.S4, V3.S4], 32(R14)
	FMUL(28, 22, 4)
	VFMLS V29.S4, V23.S4, V4.S4
	FMUL(29, 22, 5)
	VFMLA V28.S4, V23.S4, V5.S4
	VST2.P [V4.S4, V5.S4], 32(R15)

	CMP R2, R7
	BLO values

	ADD  R4, R1
	ADD  R4, R0
	ADD  R4, R0
	ADD  R4, R0
	ADD  R4, R0
	SUB  $1, R5
	CBNZ R5, place
	RET

// func butterfly5(y, x, turn *complex64, done, left int)
TEXT ·butterfly5(SB), NOSPLIT, $0-40
	MOVD y+0(FP), R0
	MOVD x+8(FP), R1
	MOVD turn+16(FP), R3
	MOVD done+24(FP), R4
	MOVD left+32(FP), R5
	LSL  $3, R4          // bytes of done values
	MUL  R5, R4, R6      // bytes between the inputs of a butterfly
	MOVW $0x3e9e377a, R2 // c1 = 0.30901699437494745
	VDUP R2, V16.S4
	MOVW $0xbf4f1bbd, R2 // c2 = -0.80901699437494734
	VDUP R2, V17.S4
	MOVW $0x3f737871, R2 // s1 = 0.95105651629515353
	VDUP R2, V18.S4
	MOVW $0x3f167918, R2 // s2 = 0.58778525229247325
	VDUP R2, V19.S4

place:
	VLD1R.P 4(R3), [V24.S4]
	VLD1R.P 4(R3), [V25.S4]
	VLD1R.P 4(R3), [V26.S4]
	VLD1R.P 4(R3), [V27.S4]
	VLD1R.P 4(R3), [V28.S4]
	VLD1R.P 4(R3), [V29.S4]
	VLD1R.P 4(R3), [V30.S4]
	VLD1R.P 4(R3), [V31.S4]
	MOVD R1, R7
	ADD  R6, R7, R8
	ADD  R6, R8, R9
	ADD  R6, R9, R10
	ADD  R6, R10, R11
	MOVD R0, R12
	ADD  R4, R12, R13
	ADD  R4, R13, R14
	ADD  R4, R14, R15
	ADD  R4, R15, R16
	ADD  R1, R4, R2    // where the inputs of this place end

values:
	VLD2.P 32(R7), [V0.S4, V1.S4]
	VLD2.P 32(R8), [V2.S4, V3.S4]
	VLD2.P 32(R9), [V4.S4, V5.S4]
	VLD2.P 32(R10), [V6.S4, V7.S4]
	VLD2.P 32(R11), [V8.S4, V9.S4]
	FADD(8, 2, 10)
	FADD(9, 3, 11)
	FSUB(8, 2, 12)
	FSUB(9, 3, 13)
	FADD(6, 4, 14)
	FADD(7, 5, 15)
	FSUB(6, 4, 20)
	FSUB(7, 5, 21)
	FADD(10, 0, 22)
	FADD(11, 1, 23)
	FADD(14, 22, 22)
	FADD(15, 23, 23)
	VST2.P [V22.S4, V23.S4], 32(R12)
	FMUL(16, 10, 2)
	VFMLA V17.S4, V14.S4, V2.S4
	FADD(2, 0, 2)
	FMUL(17, 10, 4)
	VFMLA V16.S4, V14.S4, V4.S4
	FADD(4, 0, 4)
	FMUL(16, 11, 3)
	VFMLA V17.S4, V15.S4, V3.S4
	FADD(3, 1, 3)
	FMUL(17, 11, 5)
	VFMLA V16.S4, V15.S4, V5.S4
	FADD(5, 1, 5)
	FMUL(18, 13, 6)
	VFMLA V19.S4, V21.S4, V6.S4
	FMUL(18, 12, 7)
	VFMLA V19.S4, V20.S4, V7.S4
	FMUL(19, 13, 8)
	VFMLS V18.S4, V21.S4, V8.S4
	FMUL(19, 12, 9)
	VFMLS V18.S4, V20.S4, V9.S4
	FADD(6, 2, 10)
	FSUB(7, 3, 11)
	FSUB(6, 2, 12)
	FADD(7, 3, 13)
	FADD(8, 4, 14)
	FSUB(9, 5, 15)
	FSUB(8, 4, 20)
	FADD(9, 5, 21)
	FMUL(24, 10, 0)
	VFMLS V25.S4, V11.S4, V0.S4
	FMUL(25, 10, 1)
	VFMLA V24.S4, V11.S4, V1.S4
	VST2.P [V0.S4, V1.S4], 32(R13)
	FMUL(26, 14, 2)
	VFMLS V27.S4, V15.S4, V2.S4
	FMUL(27, 14, 3)
	VFMLA V26.S4, V15.S4, V3.S4
	VST2.P [V2.S4, V3.S4], 32(R14)
	FMUL(28, 20, 4)
	VFMLS V29.S4, V21.S4, V4.S4
	FMUL(29, 20, 5)
	VFMLA V28.S4, V21.S4, V5.S4
	VST2.P [V4.S4, V5.S4], 32(R15)
	FMUL(30, 12, 6)
	VFMLS V31.S4, V13.S4, V6.S4
	FMUL(31, 12, 7)
	VFMLA V30.S4, V13.S4, V7.S4
	VST2.P [V6.S4, V7.S4], 32(R16)

	CMP R2, R7
	BLO values

	ADD  R4, R1
	ADD  R4, R0
	ADD  R4, R0
	ADD  R4, R0
	ADD  R4, R0
	ADD  R4, R0
	SUB  $1, R5
	CBNZ R5, place
	RET

