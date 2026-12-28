//go:build !purego

#include "textflag.h"

// The Go versions in mc.go and cdef.go say what each function computes.
// Strides are in bytes here.

// func cpuid(eax, ecx uint32) (a, b, c, d uint32)
TEXT ·cpuid(SB), NOSPLIT, $0-24
	MOVL eax+0(FP), AX
	MOVL ecx+4(FP), CX
	CPUID
	MOVL AX, a+8(FP)
	MOVL BX, b+12(FP)
	MOVL CX, c+16(FP)
	MOVL DX, d+20(FP)
	RET

// func xgetbv() uint32
TEXT ·xgetbv(SB), NOSPLIT, $0-4
	XORL CX, CX
	XGETBV
	MOVL AX, ret+0(FP)
	RET

// Words 0 to 3 and 4 to 7 of each lane, interleaved.
DATA interleave<>+0(SB)/8, $0x0b0a030209080100
DATA interleave<>+8(SB)/8, $0x0f0e07060d0c0504
DATA interleave<>+16(SB)/8, $0x0b0a030209080100
DATA interleave<>+24(SB)/8, $0x0f0e07060d0c0504
GLOBL interleave<>(SB), RODATA|NOPTR, $32

// SPREADD and SPREADW put AX into every double word or word of Y.
#define SPREADD(X, Y) \
	VMOVD AX, X \
	VPBROADCASTD X, Y

#define SPREADW(X, Y) \
	VMOVD AX, X \
	VPBROADCASTW X, Y

// The arguments of the two filters, and their constants: the taps in pairs
// in Y8 to Y11, rnd in Y12, shift in X13, lo and hi in Y14 and Y15.
#define FILTER_ARGS \
	MOVQ dst+0(FP), DI \
	MOVQ ds+8(FP), R8 \
	MOVQ src+16(FP), SI \
	MOVQ ss+24(FP), R9 \
	MOVQ w+32(FP), R10 \
	MOVQ h+40(FP), R11 \
	MOVQ f+48(FP), AX \
	VPBROADCASTD 0(AX), Y8 \
	VPBROADCASTD 4(AX), Y9 \
	VPBROADCASTD 8(AX), Y10 \
	VPBROADCASTD 12(AX), Y11 \
	MOVL rnd+56(FP), AX \
	SPREADD(X12, Y12) \
	MOVL shift+60(FP), AX \
	VMOVD AX, X13 \
	MOVL lo+64(FP), AX \
	SPREADW(X14, Y14) \
	MOVL hi+68(FP), AX \
	SPREADW(X15, Y15)

// FILTER_H computes the samples at CX in the row, 16 in Y registers or 8 in
// X registers: those with even numbers in A0, the others in B0, and then all
// in A0.
#define FILTER_H(A0, A1, A2, A3, B0, B1, F0, F1, F2, F3, RND, LO, HI) \
	VPMADDWD 0(SI)(CX*1), F0, A0 \
	VPMADDWD 4(SI)(CX*1), F1, A1 \
	VPMADDWD 8(SI)(CX*1), F2, A2 \
	VPMADDWD 12(SI)(CX*1), F3, A3 \
	VPADDD A1, A0, A0 \
	VPADDD A3, A2, A2 \
	VPADDD A2, A0, A0 \
	VPMADDWD 2(SI)(CX*1), F0, B0 \
	VPMADDWD 6(SI)(CX*1), F1, B1 \
	VPMADDWD 10(SI)(CX*1), F2, A2 \
	VPMADDWD 14(SI)(CX*1), F3, A3 \
	VPADDD B1, B0, B0 \
	VPADDD A3, A2, A2 \
	VPADDD A2, B0, B0 \
	VPADDD RND, A0, A0 \
	VPADDD RND, B0, B0 \
	VPSRAD X13, A0, A0 \
	VPSRAD X13, B0, B0 \
	VPACKSSDW B0, A0, A0 \
	VPSHUFB interleave<>(SB), A0, A0 \
	VPMAXSW LO, A0, A0 \
	VPMINSW HI, A0, A0

// func filterHAVX2(dst *uint16, ds int, src *uint16, ss, w, h int, f *[8]int16, rnd, shift, lo, hi int32)
TEXT ·filterHAVX2(SB), NOSPLIT, $0-72
	FILTER_ARGS
	XORQ CX, CX
	CMPQ R10, $8
	JLT  h4
	JEQ  h8
	SHLQ $1, R10
h16:
	FILTER_H(Y0, Y1, Y2, Y3, Y4, Y5, Y8, Y9, Y10, Y11, Y12, Y14, Y15)
	VMOVDQU Y0, (DI)(CX*1)
	ADDQ $32, CX
	CMPQ CX, R10
	JLT  h16
	XORQ CX, CX
	ADDQ R9, SI
	ADDQ R8, DI
	DECQ R11
	JNZ  h16
	VZEROUPPER
	RET
h8:
	FILTER_H(X0, X1, X2, X3, X4, X5, X8, X9, X10, X11, X12, X14, X15)
	VMOVDQU X0, (DI)
	ADDQ R9, SI
	ADDQ R8, DI
	DECQ R11
	JNZ  h8
	VZEROUPPER
	RET
h4:
	FILTER_H(X0, X1, X2, X3, X4, X5, X8, X9, X10, X11, X12, X14, X15)
	VMOVQ X0, (DI)
	ADDQ R9, SI
	ADDQ R8, DI
	DECQ R11
	JNZ  h4
	VZEROUPPER
	RET

// FILTER_V computes the 16 or 8 samples below SI. AX is SI plus 4 rows,
// BX the size of 3 rows.
#define FILTER_V(A0, A1, A2, A3, L, H, F0, F1, F2, F3, RND, LO, HI) \
	VMOVDQU (SI), A0 \
	VMOVDQU (SI)(R9*1), A1 \
	VPUNPCKLWD A1, A0, L \
	VPUNPCKHWD A1, A0, H \
	VPMADDWD F0, L, L \
	VPMADDWD F0, H, H \
	VMOVDQU (SI)(R9*2), A0 \
	VMOVDQU (SI)(BX*1), A1 \
	VPUNPCKLWD A1, A0, A2 \
	VPUNPCKHWD A1, A0, A3 \
	VPMADDWD F1, A2, A2 \
	VPMADDWD F1, A3, A3 \
	VPADDD A2, L, L \
	VPADDD A3, H, H \
	VMOVDQU (AX), A0 \
	VMOVDQU (AX)(R9*1), A1 \
	VPUNPCKLWD A1, A0, A2 \
	VPUNPCKHWD A1, A0, A3 \
	VPMADDWD F2, A2, A2 \
	VPMADDWD F2, A3, A3 \
	VPADDD A2, L, L \
	VPADDD A3, H, H \
	VMOVDQU (AX)(R9*2), A0 \
	VMOVDQU (AX)(BX*1), A1 \
	VPUNPCKLWD A1, A0, A2 \
	VPUNPCKHWD A1, A0, A3 \
	VPMADDWD F3, A2, A2 \
	VPMADDWD F3, A3, A3 \
	VPADDD A2, L, L \
	VPADDD A3, H, H \
	VPADDD RND, L, L \
	VPADDD RND, H, H \
	VPSRAD X13, L, L \
	VPSRAD X13, H, H \
	VPACKSSDW H, L, L \
	VPMAXSW LO, L, L \
	VPMINSW HI, L, L

// func filterVAVX2(dst *uint16, ds int, src *uint16, ss, w, h int, f *[8]int16, rnd, shift, lo, hi int32)
TEXT ·filterVAVX2(SB), NOSPLIT, $0-72
	FILTER_ARGS
	LEAQ (R9)(R9*2), BX
	LEAQ (SI)(R9*4), AX
	CMPQ R10, $8
	JLT  v4
	JEQ  v8
	// In columns of 16 samples.
v16:
	MOVQ R11, CX
	MOVQ SI, R12
	MOVQ DI, R13
v16row:
	FILTER_V(Y0, Y1, Y2, Y3, Y4, Y5, Y8, Y9, Y10, Y11, Y12, Y14, Y15)
	VMOVDQU Y4, (DI)
	ADDQ R9, SI
	ADDQ R9, AX
	ADDQ R8, DI
	DECQ CX
	JNZ  v16row
	LEAQ 32(R12), SI
	LEAQ 32(R13), DI
	LEAQ (SI)(R9*4), AX
	SUBQ $16, R10
	JNZ  v16
	VZEROUPPER
	RET
v8:
	FILTER_V(X0, X1, X2, X3, X4, X5, X8, X9, X10, X11, X12, X14, X15)
	VMOVDQU X4, (DI)
	ADDQ R9, SI
	ADDQ R9, AX
	ADDQ R8, DI
	DECQ R11
	JNZ  v8
	VZEROUPPER
	RET
v4:
	FILTER_V(X0, X1, X2, X3, X4, X5, X8, X9, X10, X11, X12, X14, X15)
	VMOVQ X4, (DI)
	ADDQ R9, SI
	ADDQ R9, AX
	ADDQ R8, DI
	DECQ R11
	JNZ  v4
	VZEROUPPER
	RET

#define WEIGH(A, B, L, H, W, RND, HI, ZERO) \
	VPUNPCKLWD B, A, L \
	VPUNPCKHWD B, A, H \
	VPMADDWD W, L, L \
	VPMADDWD W, H, H \
	VPADDD RND, L, L \
	VPADDD RND, H, H \
	VPSRAD X13, L, L \
	VPSRAD X13, H, H \
	VPACKSSDW H, L, L \
	VPMAXSW ZERO, L, L \
	VPMINSW HI, L, L

// func weighAVX2(dst *uint16, ds int, a *uint16, as int, b *uint16, bs, w, h int, w01 uint32, rnd, shift, hi int32)
TEXT ·weighAVX2(SB), NOSPLIT, $0-80
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), R8
	MOVQ a+16(FP), SI
	MOVQ as+24(FP), R9
	MOVQ b+32(FP), DX
	MOVQ bs+40(FP), R12
	MOVQ w+48(FP), R10
	MOVQ h+56(FP), R11
	MOVL w01+64(FP), AX
	SPREADD(X8, Y8)
	MOVL rnd+68(FP), AX
	SPREADD(X12, Y12)
	MOVL shift+72(FP), AX
	VMOVD AX, X13
	MOVL hi+76(FP), AX
	SPREADW(X15, Y15)
	VPXOR Y14, Y14, Y14
	XORQ CX, CX
	CMPQ R10, $8
	JLT  w4
	JEQ  w8
	SHLQ $1, R10
w16:
	VMOVDQU (SI)(CX*1), Y0
	VMOVDQU (DX)(CX*1), Y1
	WEIGH(Y0, Y1, Y2, Y3, Y8, Y12, Y15, Y14)
	VMOVDQU Y2, (DI)(CX*1)
	ADDQ $32, CX
	CMPQ CX, R10
	JLT  w16
	XORQ CX, CX
	ADDQ R9, SI
	ADDQ R12, DX
	ADDQ R8, DI
	DECQ R11
	JNZ  w16
	VZEROUPPER
	RET
w8:
	VMOVDQU (SI), X0
	VMOVDQU (DX), X1
	WEIGH(X0, X1, X2, X3, X8, X12, X15, X14)
	VMOVDQU X2, (DI)
	ADDQ R9, SI
	ADDQ R12, DX
	ADDQ R8, DI
	DECQ R11
	JNZ  w8
	VZEROUPPER
	RET
w4:
	VMOVQ (SI), X0
	VMOVQ (DX), X1
	WEIGH(X0, X1, X2, X3, X8, X12, X15, X14)
	VMOVQ X2, (DI)
	ADDQ R9, SI
	ADDQ R12, DX
	ADDQ R8, DI
	DECQ R11
	JNZ  w4
	VZEROUPPER
	RET

// BLEND blends A and B by the mask M; C64 is 64 in every word.
#define BLEND(A, B, M, L, H, T, RND, HI, ZERO, C64) \
	VPUNPCKLWD B, A, L \
	VPUNPCKHWD B, A, H \
	VPSUBW M, C64, T \
	VPUNPCKLWD T, M, A \
	VPUNPCKHWD T, M, B \
	VPMADDWD A, L, L \
	VPMADDWD B, H, H \
	VPADDD RND, L, L \
	VPADDD RND, H, H \
	VPSRAD X13, L, L \
	VPSRAD X13, H, H \
	VPACKSSDW H, L, L \
	VPMAXSW ZERO, L, L \
	VPMINSW HI, L, L

#define BLEND_NEXT \
	ADDQ R9, SI \
	ADDQ R12, DX \
	ADDQ R13, BX \
	ADDQ R8, DI \
	DECQ R11

// func blendAVX2(dst *uint16, ds int, a *uint16, as int, b *uint16, bs int, m *uint16, ms, w, h int, rnd, shift, hi int32)
TEXT ·blendAVX2(SB), NOSPLIT, $0-92
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), R8
	MOVQ a+16(FP), SI
	MOVQ as+24(FP), R9
	MOVQ b+32(FP), DX
	MOVQ bs+40(FP), R12
	MOVQ m+48(FP), BX
	MOVQ ms+56(FP), R13
	MOVQ w+64(FP), R10
	MOVQ h+72(FP), R11
	MOVL rnd+80(FP), AX
	SPREADD(X12, Y12)
	MOVL shift+84(FP), AX
	VMOVD AX, X13
	MOVL hi+88(FP), AX
	SPREADW(X15, Y15)
	VPXOR Y14, Y14, Y14
	MOVL $64, AX
	SPREADW(X8, Y8)
	XORQ CX, CX
	CMPQ R10, $8
	JLT  b4
	JEQ  b8
	SHLQ $1, R10
b16:
	VMOVDQU (SI)(CX*1), Y0
	VMOVDQU (DX)(CX*1), Y1
	VMOVDQU (BX)(CX*1), Y2
	BLEND(Y0, Y1, Y2, Y3, Y4, Y5, Y12, Y15, Y14, Y8)
	VMOVDQU Y3, (DI)(CX*1)
	ADDQ $32, CX
	CMPQ CX, R10
	JLT  b16
	XORQ CX, CX
	BLEND_NEXT
	JNZ  b16
	VZEROUPPER
	RET
b8:
	VMOVDQU (SI), X0
	VMOVDQU (DX), X1
	VMOVDQU (BX), X2
	BLEND(X0, X1, X2, X3, X4, X5, X12, X15, X14, X8)
	VMOVDQU X3, (DI)
	BLEND_NEXT
	JNZ  b8
	VZEROUPPER
	RET
b4:
	VMOVQ (SI), X0
	VMOVQ (DX), X1
	VMOVQ (BX), X2
	BLEND(X0, X1, X2, X3, X4, X5, X12, X15, X14, X8)
	VMOVQ X3, (DI)
	BLEND_NEXT
	JNZ  b4
	VZEROUPPER
	RET

// CDEF_TAP adds to Y7 the constrained differences to the samples at OFF
// from the two rows at SI and BX. Y0 holds the samples, Y1 the largest and Y2 the
// smallest so far. A sample outside the frame, 0x8000, differs too much to
// count.
#define CDEF_TAP(OFF, STR, SHIFT) \
	VMOVDQU (SI)(OFF*1), X4 \
	VINSERTI128 $1, (BX)(OFF*1), Y4, Y4 \
	VPMAXSW Y4, Y1, Y1 \
	VPMINUW Y4, Y2, Y2 \
	VPSUBW Y0, Y4, Y4 \
	VPABSW Y4, Y5 \
	VPSRLW SHIFT, Y5, Y6 \
	VPSUBUSW Y6, STR, Y6 \
	VPMINUW Y5, Y6, Y6 \
	VPSIGNW Y4, Y6, Y6 \
	VPADDW Y6, Y7, Y7

#define CDEF_PAIR(OFF, STR, SHIFT) \
	CDEF_TAP(OFF, STR, SHIFT) \
	NEGQ OFF \
	CDEF_TAP(OFF, STR, SHIFT) \
	NEGQ OFF

#define CDEF_OFFSET(I, R) \
	MOVLQSX (12+4*I)(R15), R \
	ADDQ R, R

// func cdefAVX2(dst *uint16, ds int, src *uint16, ss, w, h int, p *CdefParams)
TEXT ·cdefAVX2(SB), NOSPLIT, $0-56
	MOVQ dst+0(FP), DI
	MOVQ ds+8(FP), DX
	MOVQ src+16(FP), SI
	MOVQ ss+24(FP), AX
	MOVQ h+40(FP), CX
	MOVQ p+48(FP), R15
	VPBROADCASTW 0(R15), Y8 // pri
	VPBROADCASTW 2(R15), Y10 // sec
	MOVWLZX 4(R15), R8
	VMOVD R8, X9
	MOVWLZX 6(R15), R8
	VMOVD R8, X11
	VPBROADCASTW 8(R15), Y12
	VPBROADCASTW 10(R15), Y13
	MOVL $8, R8
	VMOVD R8, X14
	VPBROADCASTW X14, Y14
	CDEF_OFFSET(0, R8)
	CDEF_OFFSET(1, R9)
	CDEF_OFFSET(2, R10)
	CDEF_OFFSET(3, R11)
	CDEF_OFFSET(4, R12)
	CDEF_OFFSET(5, R13)
	LEAQ (SI)(AX*1), BX
rows:
	VMOVDQU (SI), X0
	VINSERTI128 $1, (BX), Y0, Y0
	VMOVDQA Y0, Y1
	VMOVDQA Y0, Y2
	VPXOR Y3, Y3, Y3
	CMPW 0(R15), $0
	JEQ  second
	VPXOR Y7, Y7, Y7
	CDEF_PAIR(R8, Y8, X9)
	VPMULLW Y12, Y7, Y3
	VPXOR Y7, Y7, Y7
	CDEF_PAIR(R9, Y8, X9)
	VPMULLW Y13, Y7, Y7
	VPADDW Y7, Y3, Y3
second:
	CMPW 2(R15), $0
	JEQ  finish
	VPXOR Y7, Y7, Y7
	CDEF_PAIR(R10, Y10, X11)
	CDEF_PAIR(R12, Y10, X11)
	VPADDW Y7, Y7, Y7
	CDEF_PAIR(R11, Y10, X11)
	CDEF_PAIR(R13, Y10, X11)
	VPADDW Y7, Y3, Y3
finish:
	VPSRAW $15, Y3, Y4
	VPADDW Y4, Y3, Y3
	VPADDW Y14, Y3, Y3
	VPSRAW $4, Y3, Y3
	VPADDW Y3, Y0, Y0
	VPMAXSW Y2, Y0, Y0
	VPMINSW Y1, Y0, Y0
	VEXTRACTI128 $1, Y0, X1
	CMPQ w+32(FP), $4
	JEQ  narrow
	VMOVDQU X0, (DI)
	VMOVDQU X1, (DI)(DX*1)
	JMP  next
narrow:
	VMOVQ X0, (DI)
	VMOVQ X1, (DI)(DX*1)
next:
	LEAQ (SI)(AX*2), SI
	LEAQ (BX)(AX*2), BX
	LEAQ (DI)(DX*2), DI
	SUBQ $2, CX
	JNZ  rows
	VZEROUPPER
	RET

// func packBytesAVX2(dst *byte, src *uint16, n int)
TEXT ·packBytesAVX2(SB), NOSPLIT, $0-24
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ n+16(FP), CX
p32:
	VMOVDQU (SI), Y0
	VPACKUSWB 32(SI), Y0, Y0
	VPERMQ $0xd8, Y0, Y0
	VMOVDQU Y0, (DI)
	ADDQ $64, SI
	ADDQ $32, DI
	SUBQ $32, CX
	JNZ  p32
	VZEROUPPER
	RET
