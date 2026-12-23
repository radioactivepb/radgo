#include "textflag.h"

// UIA_DESIGN.md section 10.1. On windows/amd64 a double argument arrives
// in an XMM register only, where a syscall.NewCallback thunk does not
// look. Each trampoline copies the double's bits into the integer
// register of the same position and jumps to its thunk, which then sees
// plain words: (this, x bits, y bits, out) and (this, value bits). AX is
// volatile in the Windows x64 convention, so the jump clobbers nothing
// the callee needs; the stack is untouched, so the thunk returns straight
// to UIA.

// ElementProviderFromPoint(this RCX, x XMM1, y XMM2, out R9).
TEXT trampFromPoint<>(SB),NOSPLIT|NOFRAME,$0
	MOVQ	X1, DX
	MOVQ	X2, R8
	MOVQ	·trampThunks+0(SB), AX
	JMP	AX

// IRangeValueProvider::SetValue(this RCX, value XMM1).
TEXT trampSetValue<>(SB),NOSPLIT|NOFRAME,$0
	MOVQ	X1, DX
	MOVQ	·trampThunks+8(SB), AX
	JMP	AX

// IScrollProvider::SetScrollPercent(this RCX, h XMM1, v XMM2).
TEXT trampScrollPercent<>(SB),NOSPLIT|NOFRAME,$0
	MOVQ	X1, DX
	MOVQ	X2, R8
	MOVQ	·trampThunks+16(SB), AX
	JMP	AX

// func trampAddrs(t *[3]uintptr)
TEXT ·trampAddrs(SB),NOSPLIT,$0-8
	MOVQ	t+0(FP), DI
	LEAQ	trampFromPoint<>(SB), AX
	MOVQ	AX, 0(DI)
	LEAQ	trampSetValue<>(SB), AX
	MOVQ	AX, 8(DI)
	LEAQ	trampScrollPercent<>(SB), AX
	MOVQ	AX, 16(DI)
	RET
