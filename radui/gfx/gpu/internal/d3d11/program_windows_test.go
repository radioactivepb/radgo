//go:build windows

package d3d11

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device/devicetest"
)

func TestPrograms(t *testing.T) {
	devicetest.Programs(t, func(t testing.TB) device.Device { return open(t) })
}

func TestRations(t *testing.T) {
	devicetest.Rations(t, func(t testing.TB) device.Device { return open(t) })
}

// The driver says what is wrong with a program that it can't make.
func TestWrongProgram(t *testing.T) {
	d := open(t)
	p, err := d.NewProgram([]byte("this is no program"), device.BGRA8)
	if err != nil {
		t.Skip(err)
	}
	<-p.Done()
	if p.Err() == nil {
		t.Error("no error")
	} else {
		t.Log(p.Err())
	}
	p.Free()
	if err := d.Err(); err != nil {
		t.Error(err)
	}
}
