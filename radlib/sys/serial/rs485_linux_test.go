//go:build linux && (386 || amd64 || arm || arm64 || riscv64 || loong64 || s390x)

package serial

import (
	"errors"
	"syscall"
	"testing"
	"unsafe"
)

// rs485Driver stands in for a driver: it has the settings state and takes
// of them what keep lets through.
type rs485Driver struct {
	state serialRS485
	keep  uint32
	err   error
}

func (d *rs485Driver) ioctl(req uintptr, p unsafe.Pointer) error {
	if d.err != nil {
		return d.err
	}
	c := (*serialRS485)(p)
	if req == ioctlSRS485 {
		c.Flags &= d.keep
		d.state = *c
		return nil
	}
	*c = d.state
	return nil
}

func TestSetRS485(t *testing.T) {
	if n := unsafe.Sizeof(serialRS485{}); n != 32 {
		t.Fatalf("struct serial_rs485 is %d bytes, want 32", n)
	}
	const terminate = 1 << 5 // a flag that is not ours
	d := &rs485Driver{state: serialRS485{Flags: terminate | rs485RTSAfterSend, DelayRTSAfterSend: 2}, keep: ^uint32(0)}
	if err := setRS485(d.ioctl, true); err != nil {
		t.Fatal(err)
	}
	if want := uint32(terminate | rs485Enabled | rs485RTSOnSend); d.state.Flags != want || d.state.DelayRTSAfterSend != 2 {
		t.Errorf("on: flags %#x delay %d, want %#x and 2", d.state.Flags, d.state.DelayRTSAfterSend, want)
	}
	if err := setRS485(d.ioctl, false); err != nil || d.state.Flags != terminate {
		t.Errorf("off: flags %#x, %v", d.state.Flags, err)
	}
	for name, d := range map[string]*rs485Driver{
		"no ioctl":    {err: syscall.ENOTTY},
		"refused":     {err: syscall.EINVAL},
		"not taken":   {keep: 0},
		"no RTS send": {keep: rs485Enabled},
	} {
		if err := setRS485(d.ioctl, true); !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%s: %v, want ErrUnsupported", name, err)
		}
	}
	if err := setRS485((&rs485Driver{err: syscall.EIO}).ioctl, true); !errors.Is(err, syscall.EIO) || errors.Is(err, ErrUnsupported) {
		t.Errorf("a failing device: %v", err)
	}
}

// A pseudo-terminal has no RS-485 mode: asking for it says so.
func TestRS485Unsupported(t *testing.T) {
	_, name := openPty(t)
	if p, err := Open(name, &Options{RS485: true}); !errors.Is(err, ErrUnsupported) {
		if p != nil {
			p.Close()
		}
		t.Fatalf("Open: %v, want ErrUnsupported", err)
	}
	p, err := Open(name, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.SetOptions(&Options{RS485: true, BaudRate: 19200}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("SetOptions: %v, want ErrUnsupported", err)
	}
	if o := p.Options(); o.RS485 || o.BaudRate != DefaultBaudRate {
		t.Errorf("options changed by a refusal: %+v", o)
	}
}
