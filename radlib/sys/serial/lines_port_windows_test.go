package serial

import (
	"os"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

// lines asks the driver of p for the state of DTR and RTS.
func lines(t *testing.T, p *Port) (dtr, rts bool) {
	t.Helper()
	const getDTRRTS = 0x1B0078 // IOCTL_SERIAL_GET_DTRRTS
	ev, _, err := procCreateEventW.Call(0, 1, 0, 0)
	if ev == 0 {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(syscall.Handle(ev))
	b := &struct { // on the heap while the driver may write to it
		ov      syscall.Overlapped
		mask, n uint32
	}{ov: syscall.Overlapped{HEvent: syscall.Handle(ev)}}
	var pin runtime.Pinner
	pin.Pin(b)
	defer pin.Unpin()
	h := syscall.Handle(p.sys.h)
	if err := syscall.DeviceIoControl(h, getDTRRTS, nil, 0, (*byte)(unsafe.Pointer(&b.mask)), 4, &b.n, &b.ov); err == syscall.ERROR_IO_PENDING {
		if r, _, err := procGetOverlappedResult.Call(uintptr(h), uintptr(unsafe.Pointer(&b.ov)), uintptr(unsafe.Pointer(&b.n)), 1); r == 0 {
			t.Fatal(err)
		}
	} else if err != nil {
		t.Skipf("the driver does not tell its lines: %v", err)
	}
	return b.mask&1 != 0, b.mask&2 != 0
}

// TestSetOptionsKeepsLines changes the speed of a real port with DTR and
// RTS in every state and asks the driver for them. It sends nothing. Set
// RADLIB_SERIAL_PORT to the port, such as COM5.
func TestSetOptionsKeepsLines(t *testing.T) {
	name := os.Getenv("RADLIB_SERIAL_PORT")
	if name == "" {
		t.Skip("set RADLIB_SERIAL_PORT to a port that nothing important is connected to")
	}
	p, err := Open(name, &Options{BaudRate: 9600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for i, want := range [][2]bool{{true, true}, {true, false}, {false, true}, {false, false}, {true, true}} {
		if err := p.SetDTR(want[0]); err != nil {
			t.Fatal(err)
		}
		if err := p.SetRTS(want[1]); err != nil {
			t.Fatal(err)
		}
		d0, r0 := lines(t, p)
		if err := p.SetOptions(&Options{BaudRate: []int{19200, 9600}[i%2]}); err != nil {
			t.Fatal(err)
		}
		d1, r1 := lines(t, p)
		t.Logf("DTR and RTS set to %v: %v %v, after SetOptions %v %v", want, d0, r0, d1, r1)
		if got := [2]bool{d1, r1}; got != want {
			t.Errorf("SetOptions made DTR and RTS %v, want %v", got, want)
		}
	}
}
