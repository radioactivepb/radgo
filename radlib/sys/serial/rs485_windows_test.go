package serial

import "testing"

func TestLineFlagsRS485(t *testing.T) {
	f := lineFlags(dcbRtsEnable, Options{RS485: true}, true, true)
	if f&dcbRtsControlMask != dcbRtsToggle || f&dcbOutxCtsFlow != 0 {
		t.Errorf("flags %#x: RTS does not toggle", f)
	}
	if f = lineFlags(f, Options{}, true, true); f&dcbRtsControlMask != dcbRtsEnable {
		t.Errorf("flags %#x: RTS is not back on", f)
	}
}
