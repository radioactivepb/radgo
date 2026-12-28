// The DCT and the windowing of the synthesis filter for four time slots at
// once, one in each lane, with NEON: synth_amd64.s for arm64. Its
// samples differ from those of dct32 and windowRow by rounding in the last
// bits at most, since the compiler joins multiplications and additions
// there as it sees fit.

#include "textflag.h"

// The Go assembler has no names for these; d = n op m, on four floats.
#define FADD(m, n, d) WORD $(0x4E20D400 | (m)<<16 | (n)<<5 | (d))
#define FSUB(m, n, d) WORD $(0x4EA0D400 | (m)<<16 | (n)<<5 | (d))
#define FMUL(m, n, d) WORD $(0x6E20DC00 | (m)<<16 | (n)<<5 | (d))
#define FNEG(n, d) WORD $(0x6EA0F800 | (n)<<5 | (d))
// d = n times, and d += or -= n times, value i of the four in m, which is
// one of the registers 0 to 15.
#define FMULE(m, i, n, d) WORD $(0x4F809000 | ((i)&1)<<21 | ((i)>>1)<<11 | (m)<<16 | (n)<<5 | (d))
#define FMLAE(m, i, n, d) WORD $(0x4F801000 | ((i)&1)<<21 | ((i)>>1)<<11 | (m)<<16 | (n)<<5 | (d))
#define FMLSE(m, i, n, d) WORD $(0x4F805000 | ((i)&1)<<21 | ((i)>>1)<<11 | (m)<<16 | (n)<<5 | (d))

// func dct32x4(y *[31*18 + 4]float32, out *[32][33]float32, t int)
//
// The stack holds s[4][8] of dct32, each value a vector of four.
TEXT ·dct32x4(SB), 0, $512-24
	MOVD y+0(FP), R0
	MOVD out+8(FP), R1
	MOVD t+16(FP), R2
	ADD  R2<<2, R1
	MOVD $·secants(SB), R2

	// i = 0
	ADD  $0, R0, R3
	VLD1 (R3), [V0.S4]
	ADD  $1080, R0, R3
	VLD1 (R3), [V1.S4]
	ADD  $1152, R0, R3
	VLD1 (R3), [V2.S4]
	ADD  $2232, R0, R3
	VLD1 (R3), [V3.S4]
	VLD1R.P 4(R2), [V8.S4]
	VLD1R.P 4(R2), [V9.S4]
	VLD1R.P 4(R2), [V10.S4]
	FADD(3, 0, 4)
	FADD(2, 1, 5)
	FSUB(2, 1, 1)
	FMUL(8, 1, 1)
	FSUB(3, 0, 0)
	FMUL(9, 0, 0)
	FADD(5, 4, 6)
	ADD  $16, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(5, 4, 4)
	FMUL(10, 4, 4)
	ADD  $144, RSP, R3
	VST1 [V4.S4], (R3)
	FADD(1, 0, 6)
	ADD  $272, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(1, 0, 0)
	FMUL(10, 0, 0)
	ADD  $400, RSP, R3
	VST1 [V0.S4], (R3)

	// i = 1
	ADD  $72, R0, R3
	VLD1 (R3), [V0.S4]
	ADD  $1008, R0, R3
	VLD1 (R3), [V1.S4]
	ADD  $1224, R0, R3
	VLD1 (R3), [V2.S4]
	ADD  $2160, R0, R3
	VLD1 (R3), [V3.S4]
	VLD1R.P 4(R2), [V8.S4]
	VLD1R.P 4(R2), [V9.S4]
	VLD1R.P 4(R2), [V10.S4]
	FADD(3, 0, 4)
	FADD(2, 1, 5)
	FSUB(2, 1, 1)
	FMUL(8, 1, 1)
	FSUB(3, 0, 0)
	FMUL(9, 0, 0)
	FADD(5, 4, 6)
	ADD  $32, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(5, 4, 4)
	FMUL(10, 4, 4)
	ADD  $160, RSP, R3
	VST1 [V4.S4], (R3)
	FADD(1, 0, 6)
	ADD  $288, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(1, 0, 0)
	FMUL(10, 0, 0)
	ADD  $416, RSP, R3
	VST1 [V0.S4], (R3)

	// i = 2
	ADD  $144, R0, R3
	VLD1 (R3), [V0.S4]
	ADD  $936, R0, R3
	VLD1 (R3), [V1.S4]
	ADD  $1296, R0, R3
	VLD1 (R3), [V2.S4]
	ADD  $2088, R0, R3
	VLD1 (R3), [V3.S4]
	VLD1R.P 4(R2), [V8.S4]
	VLD1R.P 4(R2), [V9.S4]
	VLD1R.P 4(R2), [V10.S4]
	FADD(3, 0, 4)
	FADD(2, 1, 5)
	FSUB(2, 1, 1)
	FMUL(8, 1, 1)
	FSUB(3, 0, 0)
	FMUL(9, 0, 0)
	FADD(5, 4, 6)
	ADD  $48, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(5, 4, 4)
	FMUL(10, 4, 4)
	ADD  $176, RSP, R3
	VST1 [V4.S4], (R3)
	FADD(1, 0, 6)
	ADD  $304, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(1, 0, 0)
	FMUL(10, 0, 0)
	ADD  $432, RSP, R3
	VST1 [V0.S4], (R3)

	// i = 3
	ADD  $216, R0, R3
	VLD1 (R3), [V0.S4]
	ADD  $864, R0, R3
	VLD1 (R3), [V1.S4]
	ADD  $1368, R0, R3
	VLD1 (R3), [V2.S4]
	ADD  $2016, R0, R3
	VLD1 (R3), [V3.S4]
	VLD1R.P 4(R2), [V8.S4]
	VLD1R.P 4(R2), [V9.S4]
	VLD1R.P 4(R2), [V10.S4]
	FADD(3, 0, 4)
	FADD(2, 1, 5)
	FSUB(2, 1, 1)
	FMUL(8, 1, 1)
	FSUB(3, 0, 0)
	FMUL(9, 0, 0)
	FADD(5, 4, 6)
	ADD  $64, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(5, 4, 4)
	FMUL(10, 4, 4)
	ADD  $192, RSP, R3
	VST1 [V4.S4], (R3)
	FADD(1, 0, 6)
	ADD  $320, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(1, 0, 0)
	FMUL(10, 0, 0)
	ADD  $448, RSP, R3
	VST1 [V0.S4], (R3)

	// i = 4
	ADD  $288, R0, R3
	VLD1 (R3), [V0.S4]
	ADD  $792, R0, R3
	VLD1 (R3), [V1.S4]
	ADD  $1440, R0, R3
	VLD1 (R3), [V2.S4]
	ADD  $1944, R0, R3
	VLD1 (R3), [V3.S4]
	VLD1R.P 4(R2), [V8.S4]
	VLD1R.P 4(R2), [V9.S4]
	VLD1R.P 4(R2), [V10.S4]
	FADD(3, 0, 4)
	FADD(2, 1, 5)
	FSUB(2, 1, 1)
	FMUL(8, 1, 1)
	FSUB(3, 0, 0)
	FMUL(9, 0, 0)
	FADD(5, 4, 6)
	ADD  $80, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(5, 4, 4)
	FMUL(10, 4, 4)
	ADD  $208, RSP, R3
	VST1 [V4.S4], (R3)
	FADD(1, 0, 6)
	ADD  $336, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(1, 0, 0)
	FMUL(10, 0, 0)
	ADD  $464, RSP, R3
	VST1 [V0.S4], (R3)

	// i = 5
	ADD  $360, R0, R3
	VLD1 (R3), [V0.S4]
	ADD  $720, R0, R3
	VLD1 (R3), [V1.S4]
	ADD  $1512, R0, R3
	VLD1 (R3), [V2.S4]
	ADD  $1872, R0, R3
	VLD1 (R3), [V3.S4]
	VLD1R.P 4(R2), [V8.S4]
	VLD1R.P 4(R2), [V9.S4]
	VLD1R.P 4(R2), [V10.S4]
	FADD(3, 0, 4)
	FADD(2, 1, 5)
	FSUB(2, 1, 1)
	FMUL(8, 1, 1)
	FSUB(3, 0, 0)
	FMUL(9, 0, 0)
	FADD(5, 4, 6)
	ADD  $96, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(5, 4, 4)
	FMUL(10, 4, 4)
	ADD  $224, RSP, R3
	VST1 [V4.S4], (R3)
	FADD(1, 0, 6)
	ADD  $352, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(1, 0, 0)
	FMUL(10, 0, 0)
	ADD  $480, RSP, R3
	VST1 [V0.S4], (R3)

	// i = 6
	ADD  $432, R0, R3
	VLD1 (R3), [V0.S4]
	ADD  $648, R0, R3
	VLD1 (R3), [V1.S4]
	ADD  $1584, R0, R3
	VLD1 (R3), [V2.S4]
	ADD  $1800, R0, R3
	VLD1 (R3), [V3.S4]
	VLD1R.P 4(R2), [V8.S4]
	VLD1R.P 4(R2), [V9.S4]
	VLD1R.P 4(R2), [V10.S4]
	FADD(3, 0, 4)
	FADD(2, 1, 5)
	FSUB(2, 1, 1)
	FMUL(8, 1, 1)
	FSUB(3, 0, 0)
	FMUL(9, 0, 0)
	FADD(5, 4, 6)
	ADD  $112, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(5, 4, 4)
	FMUL(10, 4, 4)
	ADD  $240, RSP, R3
	VST1 [V4.S4], (R3)
	FADD(1, 0, 6)
	ADD  $368, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(1, 0, 0)
	FMUL(10, 0, 0)
	ADD  $496, RSP, R3
	VST1 [V0.S4], (R3)

	// i = 7
	ADD  $504, R0, R3
	VLD1 (R3), [V0.S4]
	ADD  $576, R0, R3
	VLD1 (R3), [V1.S4]
	ADD  $1656, R0, R3
	VLD1 (R3), [V2.S4]
	ADD  $1728, R0, R3
	VLD1 (R3), [V3.S4]
	VLD1R.P 4(R2), [V8.S4]
	VLD1R.P 4(R2), [V9.S4]
	VLD1R.P 4(R2), [V10.S4]
	FADD(3, 0, 4)
	FADD(2, 1, 5)
	FSUB(2, 1, 1)
	FMUL(8, 1, 1)
	FSUB(3, 0, 0)
	FMUL(9, 0, 0)
	FADD(5, 4, 6)
	ADD  $128, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(5, 4, 4)
	FMUL(10, 4, 4)
	ADD  $256, RSP, R3
	VST1 [V4.S4], (R3)
	FADD(1, 0, 6)
	ADD  $384, RSP, R3
	VST1 [V6.S4], (R3)
	FSUB(1, 0, 0)
	FMUL(10, 0, 0)
	ADD  $512, RSP, R3
	VST1 [V0.S4], (R3)

	MOVW $0x3f3504f3, R3 // 0.70710678118654746
	VDUP R3, V24.S4
	MOVW $0x3e4bafaf, R3 // 0.19891236737965801
	VDUP R3, V25.S4
	MOVW $0x3ec3ef15, R3 // 0.38268343236508978
	VDUP R3, V26.S4
	MOVW $0x3f0281f7, R3 // 0.50979557910415918
	VDUP R3, V17.S4
	MOVW $0x3f0a8bd4, R3 // 0.54119610014619701
	VDUP R3, V18.S4
	MOVW $0x3f19f1bd, R3 // 0.60134488693504529
	VDUP R3, V19.S4
	MOVW $0x3f6664d7, R3 // 0.89997622313641568
	VDUP R3, V21.S4
	MOVW $0x3fa73d75, R3 // 1.3065629648763766
	VDUP R3, V22.S4
	MOVW $0x402406cf, R3 // 2.5629154477415064
	VDUP R3, V23.S4

	// row 0
	ADD    $16, RSP, R3
	VLD1.P 64(R3), [V0.S4, V1.S4, V2.S4, V3.S4]
	VLD1   (R3), [V4.S4, V5.S4, V6.S4, V7.S4]
	FSUB(7, 0, 8)
	FADD(7, 0, 0)
	FSUB(6, 1, 7)
	FADD(6, 1, 1)
	FSUB(5, 2, 6)
	FADD(5, 2, 2)
	FSUB(4, 3, 5)
	FADD(4, 3, 3)
	FSUB(3, 0, 4)
	FADD(3, 0, 0)
	FSUB(2, 1, 3)
	FADD(2, 1, 1)
	FADD(1, 0, 9)
	ADD  $16, RSP, R3
	VST1 [V9.S4], (R3)
	FSUB(1, 0, 0)
	FMUL(24, 0, 0)
	ADD  $80, RSP, R3
	VST1 [V0.S4], (R3)
	FADD(6, 5, 5)
	FADD(7, 6, 6)
	FMUL(24, 6, 6)
	FADD(8, 7, 7)
	FADD(4, 3, 3)
	FMUL(24, 3, 3)
	FMUL(25, 7, 9)
	FSUB(9, 5, 5)
	FMUL(26, 5, 9)
	FADD(9, 7, 7)
	FMUL(25, 7, 9)
	FSUB(9, 5, 5)
	FSUB(6, 8, 0)
	FADD(6, 8, 8)
	FADD(7, 8, 9)
	FMUL(17, 9, 9)
	ADD  $32, RSP, R3
	VST1 [V9.S4], (R3)
	FADD(3, 4, 9)
	FMUL(18, 9, 9)
	ADD  $48, RSP, R3
	VST1 [V9.S4], (R3)
	FSUB(5, 0, 9)
	FMUL(19, 9, 9)
	ADD  $64, RSP, R3
	VST1 [V9.S4], (R3)
	FADD(5, 0, 0)
	FMUL(21, 0, 0)
	ADD  $96, RSP, R3
	VST1 [V0.S4], (R3)
	FSUB(3, 4, 4)
	FMUL(22, 4, 4)
	ADD  $112, RSP, R3
	VST1 [V4.S4], (R3)
	FSUB(7, 8, 8)
	FMUL(23, 8, 8)
	ADD  $128, RSP, R3
	VST1 [V8.S4], (R3)

	// row 1
	ADD    $144, RSP, R3
	VLD1.P 64(R3), [V0.S4, V1.S4, V2.S4, V3.S4]
	VLD1   (R3), [V4.S4, V5.S4, V6.S4, V7.S4]
	FSUB(7, 0, 8)
	FADD(7, 0, 0)
	FSUB(6, 1, 7)
	FADD(6, 1, 1)
	FSUB(5, 2, 6)
	FADD(5, 2, 2)
	FSUB(4, 3, 5)
	FADD(4, 3, 3)
	FSUB(3, 0, 4)
	FADD(3, 0, 0)
	FSUB(2, 1, 3)
	FADD(2, 1, 1)
	FADD(1, 0, 9)
	ADD  $144, RSP, R3
	VST1 [V9.S4], (R3)
	FSUB(1, 0, 0)
	FMUL(24, 0, 0)
	ADD  $208, RSP, R3
	VST1 [V0.S4], (R3)
	FADD(6, 5, 5)
	FADD(7, 6, 6)
	FMUL(24, 6, 6)
	FADD(8, 7, 7)
	FADD(4, 3, 3)
	FMUL(24, 3, 3)
	FMUL(25, 7, 9)
	FSUB(9, 5, 5)
	FMUL(26, 5, 9)
	FADD(9, 7, 7)
	FMUL(25, 7, 9)
	FSUB(9, 5, 5)
	FSUB(6, 8, 0)
	FADD(6, 8, 8)
	FADD(7, 8, 9)
	FMUL(17, 9, 9)
	ADD  $160, RSP, R3
	VST1 [V9.S4], (R3)
	FADD(3, 4, 9)
	FMUL(18, 9, 9)
	ADD  $176, RSP, R3
	VST1 [V9.S4], (R3)
	FSUB(5, 0, 9)
	FMUL(19, 9, 9)
	ADD  $192, RSP, R3
	VST1 [V9.S4], (R3)
	FADD(5, 0, 0)
	FMUL(21, 0, 0)
	ADD  $224, RSP, R3
	VST1 [V0.S4], (R3)
	FSUB(3, 4, 4)
	FMUL(22, 4, 4)
	ADD  $240, RSP, R3
	VST1 [V4.S4], (R3)
	FSUB(7, 8, 8)
	FMUL(23, 8, 8)
	ADD  $256, RSP, R3
	VST1 [V8.S4], (R3)

	// row 2
	ADD    $272, RSP, R3
	VLD1.P 64(R3), [V0.S4, V1.S4, V2.S4, V3.S4]
	VLD1   (R3), [V4.S4, V5.S4, V6.S4, V7.S4]
	FSUB(7, 0, 8)
	FADD(7, 0, 0)
	FSUB(6, 1, 7)
	FADD(6, 1, 1)
	FSUB(5, 2, 6)
	FADD(5, 2, 2)
	FSUB(4, 3, 5)
	FADD(4, 3, 3)
	FSUB(3, 0, 4)
	FADD(3, 0, 0)
	FSUB(2, 1, 3)
	FADD(2, 1, 1)
	FADD(1, 0, 9)
	ADD  $272, RSP, R3
	VST1 [V9.S4], (R3)
	FSUB(1, 0, 0)
	FMUL(24, 0, 0)
	ADD  $336, RSP, R3
	VST1 [V0.S4], (R3)
	FADD(6, 5, 5)
	FADD(7, 6, 6)
	FMUL(24, 6, 6)
	FADD(8, 7, 7)
	FADD(4, 3, 3)
	FMUL(24, 3, 3)
	FMUL(25, 7, 9)
	FSUB(9, 5, 5)
	FMUL(26, 5, 9)
	FADD(9, 7, 7)
	FMUL(25, 7, 9)
	FSUB(9, 5, 5)
	FSUB(6, 8, 0)
	FADD(6, 8, 8)
	FADD(7, 8, 9)
	FMUL(17, 9, 9)
	ADD  $288, RSP, R3
	VST1 [V9.S4], (R3)
	FADD(3, 4, 9)
	FMUL(18, 9, 9)
	ADD  $304, RSP, R3
	VST1 [V9.S4], (R3)
	FSUB(5, 0, 9)
	FMUL(19, 9, 9)
	ADD  $320, RSP, R3
	VST1 [V9.S4], (R3)
	FADD(5, 0, 0)
	FMUL(21, 0, 0)
	ADD  $352, RSP, R3
	VST1 [V0.S4], (R3)
	FSUB(3, 4, 4)
	FMUL(22, 4, 4)
	ADD  $368, RSP, R3
	VST1 [V4.S4], (R3)
	FSUB(7, 8, 8)
	FMUL(23, 8, 8)
	ADD  $384, RSP, R3
	VST1 [V8.S4], (R3)

	// row 3
	ADD    $400, RSP, R3
	VLD1.P 64(R3), [V0.S4, V1.S4, V2.S4, V3.S4]
	VLD1   (R3), [V4.S4, V5.S4, V6.S4, V7.S4]
	FSUB(7, 0, 8)
	FADD(7, 0, 0)
	FSUB(6, 1, 7)
	FADD(6, 1, 1)
	FSUB(5, 2, 6)
	FADD(5, 2, 2)
	FSUB(4, 3, 5)
	FADD(4, 3, 3)
	FSUB(3, 0, 4)
	FADD(3, 0, 0)
	FSUB(2, 1, 3)
	FADD(2, 1, 1)
	FADD(1, 0, 9)
	ADD  $400, RSP, R3
	VST1 [V9.S4], (R3)
	FSUB(1, 0, 0)
	FMUL(24, 0, 0)
	ADD  $464, RSP, R3
	VST1 [V0.S4], (R3)
	FADD(6, 5, 5)
	FADD(7, 6, 6)
	FMUL(24, 6, 6)
	FADD(8, 7, 7)
	FADD(4, 3, 3)
	FMUL(24, 3, 3)
	FMUL(25, 7, 9)
	FSUB(9, 5, 5)
	FMUL(26, 5, 9)
	FADD(9, 7, 7)
	FMUL(25, 7, 9)
	FSUB(9, 5, 5)
	FSUB(6, 8, 0)
	FADD(6, 8, 8)
	FADD(7, 8, 9)
	FMUL(17, 9, 9)
	ADD  $416, RSP, R3
	VST1 [V9.S4], (R3)
	FADD(3, 4, 9)
	FMUL(18, 9, 9)
	ADD  $432, RSP, R3
	VST1 [V9.S4], (R3)
	FSUB(5, 0, 9)
	FMUL(19, 9, 9)
	ADD  $448, RSP, R3
	VST1 [V9.S4], (R3)
	FADD(5, 0, 0)
	FMUL(21, 0, 0)
	ADD  $480, RSP, R3
	VST1 [V0.S4], (R3)
	FSUB(3, 4, 4)
	FMUL(22, 4, 4)
	ADD  $496, RSP, R3
	VST1 [V4.S4], (R3)
	FSUB(7, 8, 8)
	FMUL(23, 8, 8)
	ADD  $512, RSP, R3
	VST1 [V8.S4], (R3)

	// The sums of neighbours, into the rows of out.
	ADD  $400, RSP, R3
	VLD1 (R3), [V0.S4]
	ADD  $416, RSP, R3
	VLD1 (R3), [V1.S4]
	FADD(1, 0, 0)
	ADD  $16, RSP, R3
	VLD1 (R3), [V2.S4]
	ADD  $0, R1, R3
	VST1 [V2.S4], (R3)
	ADD  $272, RSP, R3
	VLD1 (R3), [V3.S4]
	FADD(0, 3, 3)
	ADD  $132, R1, R3
	VST1 [V3.S4], (R3)
	ADD  $144, RSP, R3
	VLD1 (R3), [V4.S4]
	ADD  $160, RSP, R3
	VLD1 (R3), [V5.S4]
	FADD(5, 4, 4)
	ADD  $264, R1, R3
	VST1 [V4.S4], (R3)
	ADD  $288, RSP, R3
	VLD1 (R3), [V6.S4]
	FADD(0, 6, 6)
	ADD  $396, R1, R3
	VST1 [V6.S4], (R3)
	ADD  $416, RSP, R3
	VLD1 (R3), [V0.S4]
	ADD  $432, RSP, R3
	VLD1 (R3), [V1.S4]
	FADD(1, 0, 0)
	ADD  $32, RSP, R3
	VLD1 (R3), [V2.S4]
	ADD  $528, R1, R3
	VST1 [V2.S4], (R3)
	ADD  $288, RSP, R3
	VLD1 (R3), [V3.S4]
	FADD(0, 3, 3)
	ADD  $660, R1, R3
	VST1 [V3.S4], (R3)
	ADD  $160, RSP, R3
	VLD1 (R3), [V4.S4]
	ADD  $176, RSP, R3
	VLD1 (R3), [V5.S4]
	FADD(5, 4, 4)
	ADD  $792, R1, R3
	VST1 [V4.S4], (R3)
	ADD  $304, RSP, R3
	VLD1 (R3), [V6.S4]
	FADD(0, 6, 6)
	ADD  $924, R1, R3
	VST1 [V6.S4], (R3)
	ADD  $432, RSP, R3
	VLD1 (R3), [V0.S4]
	ADD  $448, RSP, R3
	VLD1 (R3), [V1.S4]
	FADD(1, 0, 0)
	ADD  $48, RSP, R3
	VLD1 (R3), [V2.S4]
	ADD  $1056, R1, R3
	VST1 [V2.S4], (R3)
	ADD  $304, RSP, R3
	VLD1 (R3), [V3.S4]
	FADD(0, 3, 3)
	ADD  $1188, R1, R3
	VST1 [V3.S4], (R3)
	ADD  $176, RSP, R3
	VLD1 (R3), [V4.S4]
	ADD  $192, RSP, R3
	VLD1 (R3), [V5.S4]
	FADD(5, 4, 4)
	ADD  $1320, R1, R3
	VST1 [V4.S4], (R3)
	ADD  $320, RSP, R3
	VLD1 (R3), [V6.S4]
	FADD(0, 6, 6)
	ADD  $1452, R1, R3
	VST1 [V6.S4], (R3)
	ADD  $448, RSP, R3
	VLD1 (R3), [V0.S4]
	ADD  $464, RSP, R3
	VLD1 (R3), [V1.S4]
	FADD(1, 0, 0)
	ADD  $64, RSP, R3
	VLD1 (R3), [V2.S4]
	ADD  $1584, R1, R3
	VST1 [V2.S4], (R3)
	ADD  $320, RSP, R3
	VLD1 (R3), [V3.S4]
	FADD(0, 3, 3)
	ADD  $1716, R1, R3
	VST1 [V3.S4], (R3)
	ADD  $192, RSP, R3
	VLD1 (R3), [V4.S4]
	ADD  $208, RSP, R3
	VLD1 (R3), [V5.S4]
	FADD(5, 4, 4)
	ADD  $1848, R1, R3
	VST1 [V4.S4], (R3)
	ADD  $336, RSP, R3
	VLD1 (R3), [V6.S4]
	FADD(0, 6, 6)
	ADD  $1980, R1, R3
	VST1 [V6.S4], (R3)
	ADD  $464, RSP, R3
	VLD1 (R3), [V0.S4]
	ADD  $480, RSP, R3
	VLD1 (R3), [V1.S4]
	FADD(1, 0, 0)
	ADD  $80, RSP, R3
	VLD1 (R3), [V2.S4]
	ADD  $2112, R1, R3
	VST1 [V2.S4], (R3)
	ADD  $336, RSP, R3
	VLD1 (R3), [V3.S4]
	FADD(0, 3, 3)
	ADD  $2244, R1, R3
	VST1 [V3.S4], (R3)
	ADD  $208, RSP, R3
	VLD1 (R3), [V4.S4]
	ADD  $224, RSP, R3
	VLD1 (R3), [V5.S4]
	FADD(5, 4, 4)
	ADD  $2376, R1, R3
	VST1 [V4.S4], (R3)
	ADD  $352, RSP, R3
	VLD1 (R3), [V6.S4]
	FADD(0, 6, 6)
	ADD  $2508, R1, R3
	VST1 [V6.S4], (R3)
	ADD  $480, RSP, R3
	VLD1 (R3), [V0.S4]
	ADD  $496, RSP, R3
	VLD1 (R3), [V1.S4]
	FADD(1, 0, 0)
	ADD  $96, RSP, R3
	VLD1 (R3), [V2.S4]
	ADD  $2640, R1, R3
	VST1 [V2.S4], (R3)
	ADD  $352, RSP, R3
	VLD1 (R3), [V3.S4]
	FADD(0, 3, 3)
	ADD  $2772, R1, R3
	VST1 [V3.S4], (R3)
	ADD  $224, RSP, R3
	VLD1 (R3), [V4.S4]
	ADD  $240, RSP, R3
	VLD1 (R3), [V5.S4]
	FADD(5, 4, 4)
	ADD  $2904, R1, R3
	VST1 [V4.S4], (R3)
	ADD  $368, RSP, R3
	VLD1 (R3), [V6.S4]
	FADD(0, 6, 6)
	ADD  $3036, R1, R3
	VST1 [V6.S4], (R3)
	ADD  $496, RSP, R3
	VLD1 (R3), [V0.S4]
	ADD  $512, RSP, R3
	VLD1 (R3), [V1.S4]
	FADD(1, 0, 0)
	ADD  $112, RSP, R3
	VLD1 (R3), [V2.S4]
	ADD  $3168, R1, R3
	VST1 [V2.S4], (R3)
	ADD  $368, RSP, R3
	VLD1 (R3), [V3.S4]
	FADD(0, 3, 3)
	ADD  $3300, R1, R3
	VST1 [V3.S4], (R3)
	ADD  $240, RSP, R3
	VLD1 (R3), [V4.S4]
	ADD  $256, RSP, R3
	VLD1 (R3), [V5.S4]
	FADD(5, 4, 4)
	ADD  $3432, R1, R3
	VST1 [V4.S4], (R3)
	ADD  $384, RSP, R3
	VLD1 (R3), [V6.S4]
	FADD(0, 6, 6)
	ADD  $3564, R1, R3
	VST1 [V6.S4], (R3)
	ADD  $128, RSP, R3
	VLD1 (R3), [V0.S4]
	ADD  $3696, R1, R3
	VST1 [V0.S4], (R3)
	ADD  $384, RSP, R3
	VLD1 (R3), [V1.S4]
	ADD  $512, RSP, R3
	VLD1 (R3), [V2.S4]
	FADD(2, 1, 1)
	ADD  $3828, R1, R3
	VST1 [V1.S4], (R3)
	ADD  $256, RSP, R3
	VLD1 (R3), [V3.S4]
	ADD  $3960, R1, R3
	VST1 [V3.S4], (R3)
	ADD  $512, RSP, R3
	VLD1 (R3), [V4.S4]
	ADD  $4092, R1, R3
	VST1 [V4.S4], (R3)
	RET

// func windowSlots(lo, hi *[17*64 + 1]float32, up, down *[33]float32, w, v *[16]float32)
//
// Each step of the sums loads the history of four time slots once and
// weighs it for both of them. V0 to V3 hold w, V4 to V7 hold v.
TEXT ·windowSlots(SB), NOSPLIT, $0-48
	MOVD lo+0(FP), R0
	MOVD hi+8(FP), R1
	MOVD up+16(FP), R2
	MOVD down+24(FP), R3
	MOVD w+32(FP), R4
	MOVD v+40(FP), R5
	VLD1 (R4), [V0.S4, V1.S4, V2.S4, V3.S4]
	VLD1 (R5), [V4.S4, V5.S4, V6.S4, V7.S4]
	MOVD $5, R6

block:
	ADD  $60, R2, R7
	VLD1 (R7), [V16.S4]
	FMULE(0, 0, 16, 8)
	FMULE(4, 0, 16, 9)
	ADD  $56, R3, R7
	VLD1 (R7), [V16.S4]
	FMLSE(0, 1, 16, 8)
	FMLAE(4, 1, 16, 9)
	ADD  $52, R2, R7
	VLD1 (R7), [V16.S4]
	FMLAE(0, 2, 16, 8)
	FMLAE(4, 2, 16, 9)
	ADD  $48, R3, R7
	VLD1 (R7), [V16.S4]
	FMLSE(0, 3, 16, 8)
	FMLAE(4, 3, 16, 9)
	ADD  $44, R2, R7
	VLD1 (R7), [V16.S4]
	FMLAE(1, 0, 16, 8)
	FMLAE(5, 0, 16, 9)
	ADD  $40, R3, R7
	VLD1 (R7), [V16.S4]
	FMLSE(1, 1, 16, 8)
	FMLAE(5, 1, 16, 9)
	ADD  $36, R2, R7
	VLD1 (R7), [V16.S4]
	FMLAE(1, 2, 16, 8)
	FMLAE(5, 2, 16, 9)
	ADD  $32, R3, R7
	VLD1 (R7), [V16.S4]
	FMLSE(1, 3, 16, 8)
	FMLAE(5, 3, 16, 9)
	ADD  $28, R2, R7
	VLD1 (R7), [V16.S4]
	FMLAE(2, 0, 16, 8)
	FMLAE(6, 0, 16, 9)
	ADD  $24, R3, R7
	VLD1 (R7), [V16.S4]
	FMLSE(2, 1, 16, 8)
	FMLAE(6, 1, 16, 9)
	ADD  $20, R2, R7
	VLD1 (R7), [V16.S4]
	FMLAE(2, 2, 16, 8)
	FMLAE(6, 2, 16, 9)
	ADD  $16, R3, R7
	VLD1 (R7), [V16.S4]
	FMLSE(2, 3, 16, 8)
	FMLAE(6, 3, 16, 9)
	ADD  $12, R2, R7
	VLD1 (R7), [V16.S4]
	FMLAE(3, 0, 16, 8)
	FMLAE(7, 0, 16, 9)
	ADD  $8, R3, R7
	VLD1 (R7), [V16.S4]
	FMLSE(3, 1, 16, 8)
	FMLAE(7, 1, 16, 9)
	ADD  $4, R2, R7
	VLD1 (R7), [V16.S4]
	FMLAE(3, 2, 16, 8)
	FMLAE(7, 2, 16, 9)
	ADD  $0, R3, R7
	VLD1 (R7), [V16.S4]
	FMLSE(3, 3, 16, 8)
	FMLAE(7, 3, 16, 9)
	FNEG(9, 9)
	FMOVS F8, (R0)
	VMOV  V8.S[1], R7
	MOVW  R7, 256(R0)
	VMOV  V8.S[2], R7
	MOVW  R7, 512(R0)
	VMOV  V8.S[3], R7
	MOVW  R7, 768(R0)
	FMOVS F9, (R1)
	VMOV  V9.S[1], R7
	MOVW  R7, 256(R1)
	VMOV  V9.S[2], R7
	MOVW  R7, 512(R1)
	VMOV  V9.S[3], R7
	MOVW  R7, 768(R1)

	// The time slots 0, 4, 8 and 12, then 14: two of them again.
	SUB  $1, R6
	CBZ  R6, done
	CMP  $1, R6
	BEQ  last
	ADD  $16, R2
	ADD  $16, R3
	ADD  $1024, R0
	ADD  $1024, R1
	B    block

last:
	ADD $8, R2
	ADD $8, R3
	ADD $512, R0
	ADD $512, R1
	B   block

done:
	RET
