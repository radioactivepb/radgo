//go:build !purego

#include "textflag.h"

// See draw_vector.go and draw.go for what each function computes.

// func scaleRow(dst *uint32, src *byte, p *pick, blocks int, words bool, round, shift uint32)
TEXT ·scaleRow(SB), NOSPLIT, $0-44
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ p+16(FP), BX
	MOVQ blocks+24(FP), CX
	MOVL round+36(FP), R8
	VPXOR Y5, Y5, Y5
	CMPB words+32(FP), $0
	JEQ  ready
	// The products are of signed words: 1<<15 is taken from each sample, and
	// as the weights are 256 together, that is added again 256 times.
	VPCMPEQW Y5, Y5, Y5
	VPSLLW $15, Y5, Y5
	ADDL $0x800000, R8
ready:
	VMOVD R8, X6
	VPBROADCASTD X6, Y6
	MOVL shift+40(FP), AX
	VMOVD AX, X7
loop:
	MOVL 0(BX), AX
	MOVL 4(BX), DX
	VMOVDQU (SI)(AX*1), X0
	VINSERTI128 $1, (SI)(DX*1), Y0, Y0
	VPSHUFB 8(BX), Y0, Y0
	VPXOR Y5, Y0, Y0
	VPMADDWD 40(BX), Y0, Y0
	VPADDD Y6, Y0, Y0
	VPSRLD X7, Y0, Y0
	VMOVDQU Y0, (DI)
	ADDQ $72, BX
	ADDQ $32, DI
	DECQ CX
	JNZ  loop
	VZEROUPPER
	RET

// func widenBytes(dst *uint32, src *byte, blocks int, shift uint32)
TEXT ·widenBytes(SB), NOSPLIT, $0-28
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ blocks+16(FP), CX
	MOVL shift+24(FP), AX
	VMOVD AX, X1
loop:
	VPMOVZXBD (SI), Y0
	VPSLLD X1, Y0, Y0
	VMOVDQU Y0, (DI)
	ADDQ $8, SI
	ADDQ $32, DI
	DECQ CX
	JNZ  loop
	VZEROUPPER
	RET

// func widenWords(dst *uint32, src *uint16, blocks int, shift uint32)
TEXT ·widenWords(SB), NOSPLIT, $0-28
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ blocks+16(FP), CX
	MOVL shift+24(FP), AX
	VMOVD AX, X1
loop:
	VPMOVZXWD (SI), Y0
	VPSLLD X1, Y0, Y0
	VMOVDQU Y0, (DI)
	ADDQ $16, SI
	ADDQ $32, DI
	DECQ CX
	JNZ  loop
	VZEROUPPER
	RET

// MIX leaves a*256 + (b-a)*v in Y1.
#define MIX \
	VMOVDQU (SI)(AX*1), Y0 \
	VMOVDQU (BX)(AX*1), Y1 \
	VPSUBD Y0, Y1, Y1 \
	VPMULLD Y7, Y1, Y1 \
	VPSLLD $8, Y0, Y0 \
	VPADDD Y0, Y1, Y1

// func mixRow(dst, a, b *uint32, blocks int, v uint32)
TEXT ·mixRow(SB), NOSPLIT, $0-36
	MOVQ dst+0(FP), DI
	MOVQ a+8(FP), SI
	MOVQ b+16(FP), BX
	MOVQ blocks+24(FP), CX
	MOVL v+32(FP), AX
	VMOVD AX, X7
	VPBROADCASTD X7, Y7
	XORQ AX, AX
loop:
	MIX
	VMOVDQU Y1, (DI)(AX*1)
	ADDQ $32, AX
	DECQ CX
	JNZ  loop
	VZEROUPPER
	RET

// func addMixedRow(dst, a, b *uint32, blocks int, v uint32)
TEXT ·addMixedRow(SB), NOSPLIT, $0-36
	MOVQ dst+0(FP), DI
	MOVQ a+8(FP), SI
	MOVQ b+16(FP), BX
	MOVQ blocks+24(FP), CX
	MOVL v+32(FP), AX
	VMOVD AX, X7
	VPBROADCASTD X7, Y7
	XORQ AX, AX
loop:
	MIX
	VPADDD (DI)(AX*1), Y1, Y1
	VMOVDQU Y1, (DI)(AX*1)
	ADDQ $32, AX
	DECQ CX
	JNZ  loop
	VZEROUPPER
	RET

// The bytes B B B B R R R R G G G G A A A A as B G R A four times.
DATA pixels<>+0(SB)/8, $0x0d0509010c040800
DATA pixels<>+8(SB)/8, $0x0f070b030e060a02
DATA pixels<>+16(SB)/8, $0x0d0509010c040800
DATA pixels<>+24(SB)/8, $0x0f070b030e060a02
GLOBL pixels<>(SB), RODATA|NOPTR, $32

// HIGH leaves the upper halves of the sums in E (even) and O (odd elements),
// shifted by 8 more, in E.
#define HIGH(E, O) \
	VPSRLQ $32, E, E \
	VPBLENDD $0xaa, O, E, E \
	VPSRAD $8, E, E

// func showRow(dst *byte, y, cb, cr *uint32, blocks int, c *Colours)
TEXT ·showRow(SB), NOSPLIT, $0-48
	MOVQ dst+0(FP), DI
	MOVQ y+8(FP), SI
	MOVQ cb+16(FP), R8
	MOVQ cr+24(FP), R9
	MOVQ blocks+32(FP), CX
	MOVQ c+40(FP), BX
	VMOVDQU 256(BX), Y15 // flip
	VMOVDQU 0(BX), Y14   // luma
	VMOVDQU 32(BX), Y13  // redCr
	VMOVDQU 160(BX), Y12 // red
	VMOVDQU pixels<>(SB), Y11
	VPCMPEQD Y10, Y10, Y10
	VPSRLD $24, Y10, Y10 // 255
	XORQ AX, AX
loop:
	VPXOR (SI)(AX*1), Y15, Y0
	VPXOR (R8)(AX*1), Y15, Y2
	VPXOR (R9)(AX*1), Y15, Y4
	VPSRLQ $32, Y0, Y1
	VPSRLQ $32, Y2, Y3
	VPSRLQ $32, Y4, Y5
	VPMULDQ Y14, Y0, Y0
	VPMULDQ Y14, Y1, Y1

	VPMULDQ Y13, Y4, Y6
	VPMULDQ Y13, Y5, Y7
	VPADDQ Y12, Y6, Y6
	VPADDQ Y12, Y7, Y7
	VPADDQ Y0, Y6, Y6
	VPADDQ Y1, Y7, Y7
	HIGH(Y6, Y7)

	VPMULDQ 96(BX), Y4, Y4
	VPMULDQ 96(BX), Y5, Y5
	VPMULDQ 64(BX), Y2, Y8
	VPMULDQ 64(BX), Y3, Y9
	VPADDQ Y8, Y4, Y4
	VPADDQ Y9, Y5, Y5
	VPADDQ 192(BX), Y4, Y4
	VPADDQ 192(BX), Y5, Y5
	VPADDQ Y0, Y4, Y4
	VPADDQ Y1, Y5, Y5
	HIGH(Y4, Y5)

	VPMULDQ 128(BX), Y2, Y2
	VPMULDQ 128(BX), Y3, Y3
	VPADDQ 224(BX), Y2, Y2
	VPADDQ 224(BX), Y3, Y3
	VPADDQ Y0, Y2, Y2
	VPADDQ Y1, Y3, Y3
	HIGH(Y2, Y3)

	VPACKSSDW Y6, Y2, Y2  // blue, red
	VPACKSSDW Y10, Y4, Y4 // green, 255
	VPACKUSWB Y4, Y2, Y2
	VPSHUFB Y11, Y2, Y2
	VMOVDQU Y2, (DI)(AX*1)
	ADDQ $32, AX
	DECQ CX
	JNZ  loop
	VZEROUPPER
	RET

// FLOATS makes the sums at P, which use all 32 bits, floats in Y: the halves
// are exact, so the result is rounded once.
#define FLOATS(P, Y, T) \
	VMOVDQU (P)(CX*1), T \
	VPSRLD $16, T, Y \
	VPAND 800(BX), T, T \
	VCVTDQ2PS Y, Y \
	VCVTDQ2PS T, T \
	VMULPS 768(BX), Y, Y \
	VADDPS T, Y, Y

// CODED leaves a coded value in Y, with the row of c.m at OFF, of Y0 to Y2.
#define CODED(OFF, Y) \
	VMULPS OFF+0(BX), Y0, Y \
	VMULPS OFF+32(BX), Y1, Y7 \
	VMULPS OFF+64(BX), Y2, Y8 \
	VADDPS Y7, Y, Y \
	VADDPS Y8, Y, Y \
	VADDPS OFF+96(BX), Y, Y

// LOOK reads the table at T for each element of Y. An entry and its step are
// loaded at once; gathering them is slower on many processors. Y is held from 0
// to 1023 first, so that nothing outside of the table is read.
#define LOOK(Y, T) \
	VMAXPS Y15, Y, Y \
	VMINPS Y14, Y, Y \
	VCVTTPS2DQ Y, Y10 \
	VCVTDQ2PS Y10, Y9 \
	VSUBPS Y9, Y, Y \
	VEXTRACTI128 $1, Y10, X9 \
	VMOVQ X10, AX \
	VPEXTRQ $1, X10, DX \
	MOVL AX, R12 \
	SHRQ $32, AX \
	VMOVSD (T)(R12*8), X7 \
	VMOVHPS (T)(AX*8), X7, X7 \
	MOVL DX, R12 \
	SHRQ $32, DX \
	VMOVSD (T)(R12*8), X8 \
	VMOVHPS (T)(DX*8), X8, X8 \
	VMOVQ X9, AX \
	VPEXTRQ $1, X9, DX \
	MOVL AX, R12 \
	SHRQ $32, AX \
	VMOVSD (T)(R12*8), X9 \
	VMOVHPS (T)(AX*8), X9, X9 \
	MOVL DX, R12 \
	SHRQ $32, DX \
	VMOVSD (T)(R12*8), X10 \
	VMOVHPS (T)(DX*8), X10, X10 \
	VINSERTF128 $1, X9, Y7, Y7 \
	VINSERTF128 $1, X10, Y8, Y8 \
	VSHUFPS $0x88, Y8, Y7, Y9 \
	VSHUFPS $0xdd, Y8, Y7, Y10 \
	VMULPS Y, Y10, Y10 \
	VADDPS Y10, Y9, Y

// SCREEN leaves the screen's value in Y, with the row of c.gamut at OFF, of the
// light in Y3 to Y5.
#define SCREEN(OFF, Y) \
	VMULPS OFF+0(BX), Y3, Y \
	VMULPS OFF+32(BX), Y4, Y7 \
	VMULPS OFF+64(BX), Y5, Y8 \
	VADDPS Y7, Y, Y \
	VADDPS Y8, Y, Y \
	VMAXPS Y15, Y, Y \
	VMINPS 704(BX), Y, Y \
	VSQRTPS Y, Y \
	VMULPS Y14, Y, Y \
	LOOK(Y, R11) \
	VADDPS 736(BX), Y, Y \
	VCVTTPS2DQ Y, Y

// func toneRow(dst *byte, y, cb, cr *uint32, blocks int, c *Tones)
TEXT ·toneRow(SB), NOSPLIT, $0-48
	MOVQ dst+0(FP), DI
	MOVQ y+8(FP), SI
	MOVQ cb+16(FP), R8
	MOVQ cr+24(FP), R9
	MOVQ blocks+32(FP), R13
	MOVQ c+40(FP), BX
	MOVQ 832(BX), R10 // light
	VXORPS Y15, Y15, Y15
	VMOVUPS 672(BX), Y14 // 1023
	VMOVDQU pixels<>(SB), Y13
	VPCMPEQD Y12, Y12, Y12
	VPSRLD $24, Y12, Y12 // 255
	XORQ CX, CX
loop:
	FLOATS(SI, Y0, Y7)
	FLOATS(R8, Y1, Y7)
	FLOATS(R9, Y2, Y7)
	CODED(0, Y3)
	CODED(128, Y4)
	CODED(256, Y5)
	VMAXPS Y3, Y4, Y6
	VMAXPS Y5, Y6, Y6
	MOVQ 840(BX), R11 // gain
	LOOK(Y6, R11)
	MOVQ 848(BX), R11 // shown
	LOOK(Y3, R10)
	LOOK(Y4, R10)
	LOOK(Y5, R10)
	VMULPS Y6, Y3, Y3
	VMULPS Y6, Y4, Y4
	VMULPS Y6, Y5, Y5
	SCREEN(384, Y0)
	SCREEN(480, Y1)
	SCREEN(576, Y2)
	VPACKSSDW Y0, Y2, Y2  // blue, red
	VPACKSSDW Y12, Y1, Y1 // green, 255
	VPACKUSWB Y1, Y2, Y2
	VPSHUFB Y13, Y2, Y2
	VMOVDQU Y2, (DI)(CX*1)
	ADDQ $32, CX
	DECQ R13
	JNZ  loop
	VZEROUPPER
	RET

// ROWS takes the pointers to the seven rows at AX.
#define ROWS \
	MOVQ 0(AX), R8 \
	MOVQ 8(AX), R9 \
	MOVQ 16(AX), R10 \
	MOVQ 24(AX), R11 \
	MOVQ 32(AX), R12 \
	MOVQ 40(AX), R13 \
	MOVQ 48(AX), SI \
	XORQ AX, AX

// func fillBytes(dst *uint16, rows *[7]*byte, blocks int)
TEXT ·fillBytes(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ blocks+16(FP), CX
	MOVQ rows+8(FP), AX
	ROWS
	VPXOR Y7, Y7, Y7
	VPCMPEQW Y6, Y6, Y6
	VPSRLW $8, Y6, Y6
	VPSLLW $4, Y6, Y6 // 255<<4
loop:
	VPMOVZXBW (R8)(AX*1), Y0
	VPMOVZXBW (R9)(AX*1), Y1
	VPADDW Y1, Y0, Y0
	VPSLLW $3, Y0, Y1
	VPADDW Y1, Y0, Y0
	VPMOVZXBW (R10)(AX*1), Y1
	VPMOVZXBW (R11)(AX*1), Y2
	VPSUBW Y1, Y0, Y0
	VPSUBW Y2, Y0, Y0
	VPMOVZXBW (R12)(AX*1), Y1
	VPMOVZXBW (R13)(AX*1), Y2
	VPMOVZXBW (SI)(AX*1), Y3
	VPADDW Y1, Y1, Y1
	VPSUBW Y2, Y1, Y1
	VPSUBW Y3, Y1, Y1
	VPADDW Y1, Y1, Y1
	VPADDW Y1, Y0, Y0
	VPMAXSW Y7, Y0, Y0
	VPMINSW Y6, Y0, Y0
	VMOVDQU Y0, (DI)(AX*2)
	ADDQ $16, AX
	DECQ CX
	JNZ  loop
	VZEROUPPER
	RET

// Weights of the rows in pairs: 9 9, -1 -1, 4 -2, 0 -2.
DATA weights<>+0(SB)/8, $0xffffffff00090009
DATA weights<>+8(SB)/8, $0xfffe0000fffe0004
GLOBL weights<>(SB), RODATA|NOPTR, $16

// func fillWords(dst *uint16, rows *[7]*byte, blocks int, down uint32)
TEXT ·fillWords(SB), NOSPLIT, $0-28
	MOVQ dst+0(FP), DI
	MOVQ blocks+16(FP), CX
	MOVQ rows+8(FP), AX
	ROWS
	VPBROADCASTD weights<>+0(SB), Y15
	VPBROADCASTD weights<>+4(SB), Y14
	VPBROADCASTD weights<>+8(SB), Y13
	VPBROADCASTD weights<>+12(SB), Y12
	VPCMPEQW Y11, Y11, Y11
	VPSLLW $15, Y11, Y11 // 1<<15, which is taken from each sample
	MOVL $0x80000, DX    // and added again 16 times
	VMOVD DX, X10
	VPBROADCASTD X10, Y10
	MOVL down+24(FP), DX
	VMOVD DX, X9
loop:
	VPXOR (R8)(AX*1), Y11, Y0
	VPXOR (R9)(AX*1), Y11, Y1
	VPUNPCKLWD Y1, Y0, Y2
	VPUNPCKHWD Y1, Y0, Y3
	VPMADDWD Y15, Y2, Y4
	VPMADDWD Y15, Y3, Y5
	VPXOR (R10)(AX*1), Y11, Y0
	VPXOR (R11)(AX*1), Y11, Y1
	VPUNPCKLWD Y1, Y0, Y2
	VPUNPCKHWD Y1, Y0, Y3
	VPMADDWD Y14, Y2, Y2
	VPMADDWD Y14, Y3, Y3
	VPADDD Y2, Y4, Y4
	VPADDD Y3, Y5, Y5
	VPXOR (R12)(AX*1), Y11, Y0
	VPXOR (R13)(AX*1), Y11, Y1
	VPUNPCKLWD Y1, Y0, Y2
	VPUNPCKHWD Y1, Y0, Y3
	VPMADDWD Y13, Y2, Y2
	VPMADDWD Y13, Y3, Y3
	VPADDD Y2, Y4, Y4
	VPADDD Y3, Y5, Y5
	VPXOR (SI)(AX*1), Y11, Y1
	VPUNPCKLWD Y1, Y1, Y2
	VPUNPCKHWD Y1, Y1, Y3
	VPMADDWD Y12, Y2, Y2
	VPMADDWD Y12, Y3, Y3
	VPADDD Y2, Y4, Y4
	VPADDD Y3, Y5, Y5
	VPADDD Y10, Y4, Y4
	VPADDD Y10, Y5, Y5
	VPSRAD X9, Y4, Y4
	VPSRAD X9, Y5, Y5
	VPACKUSDW Y5, Y4, Y4
	VMOVDQU Y4, (DI)(AX*1)
	ADDQ $32, AX
	DECQ CX
	JNZ  loop
	VZEROUPPER
	RET
