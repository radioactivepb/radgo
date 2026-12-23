#include "textflag.h"

// UIA_DESIGN.md section 10.1. On windows/arm64 a double argument, and a
// UiaPoint (two doubles, a homogeneous floating-point aggregate), arrive
// in D registers only, numbered separately from the X registers, where a
// syscall.NewCallback thunk does not look. Each trampoline moves the
// doubles' bits into the X registers the thunk reads, in the order the
// Go callback declares its words, and branches to its thunk: (this, x
// bits, y bits, out) and (this, value bits). R16 (IP0) is the
// intra-procedure-call scratch register, so the branch clobbers nothing
// the callee needs; LR and the stack are untouched, so the thunk returns
// straight to UIA. The thunk's address is loaded in two steps through
// R16: a plain MOVD sym(SB), R16 makes the assembler build the address
// in R27 (REGTMP), which is callee-saved in the Windows ARM64 convention
// and must not be clobbered by a function UIA calls. Checked with go
// tool objdump: these trampolines touch only R1, R2, R3 and R16.

// ElementProviderFromPoint(this X0, x D0, y D1, out X1).
TEXT trampFromPoint<>(SB),NOSPLIT|NOFRAME,$0
	MOVD	R1, R3
	FMOVD	F0, R1
	FMOVD	F1, R2
	MOVD	$·trampThunks+0(SB), R16
	MOVD	(R16), R16
	JMP	(R16)

// IRangeValueProvider::SetValue(this X0, value D0).
TEXT trampSetValue<>(SB),NOSPLIT|NOFRAME,$0
	FMOVD	F0, R1
	MOVD	$·trampThunks+8(SB), R16
	MOVD	(R16), R16
	JMP	(R16)

// ITextProvider::RangeFromPoint(this X0, UiaPoint in D0 and D1, out X1).
TEXT trampRangeFromPoint<>(SB),NOSPLIT|NOFRAME,$0
	MOVD	R1, R3
	FMOVD	F0, R1
	FMOVD	F1, R2
	MOVD	$·trampThunks+16(SB), R16
	MOVD	(R16), R16
	JMP	(R16)

// IScrollProvider::SetScrollPercent(this X0, h D0, v D1).
TEXT trampScrollPercent<>(SB),NOSPLIT|NOFRAME,$0
	FMOVD	F0, R1
	FMOVD	F1, R2
	MOVD	$·trampThunks+24(SB), R16
	MOVD	(R16), R16
	JMP	(R16)

// func trampAddrs(t *[4]uintptr)
TEXT ·trampAddrs(SB),NOSPLIT,$0-8
	MOVD	t+0(FP), R0
	MOVD	$trampFromPoint<>(SB), R1
	MOVD	R1, 0(R0)
	MOVD	$trampSetValue<>(SB), R1
	MOVD	R1, 8(R0)
	MOVD	$trampRangeFromPoint<>(SB), R1
	MOVD	R1, 16(R0)
	MOVD	$trampScrollPercent<>(SB), R1
	MOVD	R1, 24(R0)
	RET
