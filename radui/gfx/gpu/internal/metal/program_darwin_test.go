//go:build arm64

package metal

import (
	"testing"
	"time"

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

// However many programs there are to be timed, the queue has room for the
// command buffers of later frames.
func TestManyTimed(t *testing.T) {
	d := open(t)
	const text = `#include <metal_stdlib>
using namespace metal;
fragment float4 effect() { return float4(1.0); }`
	f := newFrame(t, d)
	x := texture2(t, d, device.BGRA8, 8, 8, true)
	words := make([]uint32, 4)
	for range maxBefore/2 + 4 {
		p, err := d.NewProgram([]byte(text), device.BGRA8)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Free()
		<-p.Done()
		if err := p.Err(); err != nil {
			t.Fatal(err)
		}
		f.Run(device.Run{Program: p, Target: x, Block: f.Block(words), Size: 16})
	}
	k := submit(t, d, f)
	if n := len(k.(*ticket).before); n == 0 || n > maxBefore {
		t.Errorf("%d command buffers before the last one, want at most %d", n, maxBefore)
	}
	if !k.Wait(10 * time.Second) {
		t.Error("the frame isn't drawn")
	}
}
