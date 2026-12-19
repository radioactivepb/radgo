//go:build windows

package window

import (
	"encoding/binary"
	"math"
	"testing"
	"unsafe"
)

func TestPointerInfoLayout(t *testing.T) {
	// sizeof(POINTER_INFO) and sizeof(POINTER_PEN_INFO) from the
	// Windows SDK: 96 and 120 on 64-bit, 88 and 112 on 32-bit.
	want, wantPen := 96, 120
	if unsafe.Sizeof(uintptr(0)) == 4 {
		want, wantPen = 88, 112
	}
	if piSize != want || penInfoLen != wantPen {
		t.Errorf("POINTER_INFO %d, POINTER_PEN_INFO %d; want %d, %d", piSize, penInfoLen, want, wantPen)
	}
}

func TestDecodePenInfo(t *testing.T) {
	b := make([]byte, penInfoLen)
	le := binary.LittleEndian
	le.PutUint32(b[piType:], ptPen)
	le.PutUint32(b[piFlags:], pointerFlagInContact)
	le.PutUint32(b[piPixel:], neg(5))
	le.PutUint32(b[piPixel+4:], 700)
	le.PutUint32(b[penFlags:], penFlagBarrel|penFlagEraser)
	le.PutUint32(b[penMask:], penMaskPressure|penMaskTiltX|penMaskTiltY)
	le.PutUint32(b[penPress:], 512)
	le.PutUint32(b[penTiltX:], neg(30))
	le.PutUint32(b[penTiltY:], 200) // out of range: clamped
	p := decodePenInfo(b)
	if p.typ != ptPen || p.flags != pointerFlagInContact || p.x != -5 || p.y != 700 ||
		p.pressure != 0.5 || p.tiltX != -30 || p.tiltY != 90 || !p.eraser || !p.barrel {
		t.Errorf("decoded %+v", p)
	}
	le.PutUint32(b[penMask:], 0)
	le.PutUint32(b[penFlags:], 0)
	if p := decodePenInfo(b); p.pressure != -1 || p.tiltX != 0 || p.eraser || p.barrel {
		t.Errorf("no mask: %+v", p)
	}
}

func TestWheelScale(t *testing.T) {
	if s := wheelScale(600); math.Abs(s-2) > 1e-9 {
		t.Errorf("wheelScale(600) = %v", s)
	}
	if s := wheelScale(-600) * wheelScale(600); math.Abs(s-1) > 1e-9 {
		t.Errorf("in and out: %v", s)
	}
}

// neg returns -v as a two's complement uint32, as Win32 stores INT32.
func neg(v int32) uint32 { return uint32(-v) }

// TestSourceMayBeTouchpad pins INPUT_MESSAGE_DEVICE_TYPE: only
// IMDT_TOUCHPAD (0x10) and IMDT_UNAVAILABLE (0) may be a pinch; a mouse
// (2) or a pen (8) never is (#301).
func TestSourceMayBeTouchpad(t *testing.T) {
	for _, c := range []struct {
		found, ok bool
		dev       uint32
		want      bool
	}{
		{false, false, 0, true},
		{true, false, 2, true},
		{true, true, 0, true},
		{true, true, 1, false},
		{true, true, 2, false},
		{true, true, 4, false},
		{true, true, 8, false},
		{true, true, 0x10, true},
	} {
		if got := sourceMayBeTouchpad(c.found, c.ok, c.dev); got != c.want {
			t.Errorf("found %v ok %v device %#x: %v, want %v", c.found, c.ok, c.dev, got, c.want)
		}
	}
}
