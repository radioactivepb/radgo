//go:build !purego

#include "textflag.h"

// Go's assembler lacks these, so they are written as their words.
#define UMULL(vm, vn, vd) WORD $(0x2e60c000 | vm<<16 | vn<<5 | vd)
#define UMULL2(vm, vn, vd) WORD $(0x6e60c000 | vm<<16 | vn<<5 | vd)
#define UMLAL(vm, vn, vd) WORD $(0x2e608000 | vm<<16 | vn<<5 | vd)
#define UMLAL2(vm, vn, vd) WORD $(0x6e608000 | vm<<16 | vn<<5 | vd)
#define RSHRN16(vn, vd) WORD $(0x0f108c00 | vn<<5 | vd)
#define RSHRN16_2(vn, vd) WORD $(0x4f108c00 | vn<<5 | vd)
#define UQXTN(vn, vd) WORD $(0x2e214800 | vn<<5 | vd)
#define UQXTN2(vn, vd) WORD $(0x6e214800 | vn<<5 | vd)

// func mixRows(dst []byte, a, b []uint64, w0, w1 uint64)
TEXT ·mixRows(SB), NOSPLIT, $0-88
	MOVD dst_base+0(FP), R0
	MOVD a_base+24(FP), R1
	MOVD a_len+32(FP), R2
	MOVD b_base+48(FP), R3
	MOVD w0+72(FP), R4
	MOVD w1+80(FP), R5
	VDUP R4, V16.H8
	VDUP R5, V17.H8

loop:
	CMP    $4, R2
	BLT    done
	VLD1.P 32(R1), [V0.H8, V1.H8]
	VLD1.P 32(R3), [V2.H8, V3.H8]

	// Two pixels: V4 and V5 hold their sums, V18 them rounded to words.
	UMULL(16, 0, 4)
	UMULL2(16, 0, 5)
	UMLAL(17, 2, 4)
	UMLAL2(17, 2, 5)
	RSHRN16(4, 18)
	RSHRN16_2(5, 18)

	// And the other two, to V19.
	UMULL(16, 1, 6)
	UMULL2(16, 1, 7)
	UMLAL(17, 3, 6)
	UMLAL2(17, 3, 7)
	RSHRN16(6, 19)
	RSHRN16_2(7, 19)

	UQXTN(18, 20)
	UQXTN2(19, 20)
	VST1.P [V20.B16], 16(R0)
	SUB    $4, R2
	B      loop

done:
	RET
