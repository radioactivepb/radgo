package serial

import "testing"

// The DCB says what the lines are now, not what they were at Open, so that
// SetOptions leaves SetDTR and SetRTS alone.
func TestLineFlags(t *testing.T) {
	const atOpen = dcbBinary | dcbDtrEnable | dcbRtsEnable // the driver still has them on
	for _, c := range []struct {
		name      string
		f         uint32
		o         Options
		dtr, rts  bool
		dtrc, rtc uint32
	}{
		{"both on", atOpen, Options{}, true, true, dcbDtrEnable, dcbRtsEnable},
		{"RTS cleared since", atOpen, Options{}, true, false, dcbDtrEnable, 0},
		{"DTR cleared since", atOpen, Options{}, false, true, 0, dcbRtsEnable},
		{"both set since", dcbBinary, Options{}, true, true, dcbDtrEnable, dcbRtsEnable},
		{"flow control", atOpen, Options{HardwareFlowControl: true}, true, false, dcbDtrEnable, dcbRtsHandshake},
		{"leaving flow control", dcbBinary | dcbRtsHandshake | dcbOutxCtsFlow, Options{}, false, true, 0, dcbRtsEnable},
	} {
		f := lineFlags(c.f, c.o, c.dtr, c.rts)
		if f&dcbDtrControlMask != c.dtrc || f&dcbRtsControlMask != c.rtc {
			t.Errorf("%s: DTR control %#x, RTS control %#x, want %#x and %#x", c.name, f&dcbDtrControlMask, f&dcbRtsControlMask, c.dtrc, c.rtc)
		}
		if (f&dcbOutxCtsFlow != 0) != c.o.HardwareFlowControl {
			t.Errorf("%s: CTS flow control is wrong in %#x", c.name, f)
		}
	}
}
