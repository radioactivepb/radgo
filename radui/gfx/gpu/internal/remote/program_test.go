//go:build linux || windows || (darwin && arm64)

package remote

import (
	"bytes"
	"errors"
	"image"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/internal/shade"
)

func newProgram(t *testing.T, d *Device, code string) device.Program {
	t.Helper()
	p, err := d.NewProgram([]byte(code), device.BGRA8)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func made(t *testing.T, p device.Program) error {
	t.Helper()
	select {
	case <-p.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("nobody says what became of the program")
	}
	return p.Err()
}

func TestProgram(t *testing.T) {
	d := openFake(t, "wrong program 2")
	p := newProgram(t, d, "\x07")
	if err := made(t, p); err != nil {
		t.Fatal(err)
	}
	if err := made(t, newProgram(t, d, "x")); err == nil || !strings.Contains(err.Error(), "wrong") {
		t.Errorf("the second program: %v", err)
	}
	x := texture8(t, d, 5, 3)
	for range 3 { // the times come with a later frame
		f, err := d.NewFrame()
		if err != nil {
			t.Fatal(err)
		}
		f.Run(device.Run{Program: p, Target: x, Ration: 99, Block: f.Block(make([]uint32, 4)), Size: 16})
		k, err := d.Submit(f)
		if err != nil {
			t.Fatal(err)
		}
		if !k.Wait(10 * time.Second) {
			t.Fatal("not drawn")
		}
	}
	got := make([]byte, 5*3*4)
	if err := d.Read(x, image.Rect(0, 0, 5, 3), got, 20); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, bytes.Repeat([]byte{7}, len(got))) {
		t.Errorf("the program has drawn %v", got)
	}
	took := p.Took()
	if want := (shade.Took{Time: 3 * time.Millisecond, Pixels: 15, Ration: 99, Short: 5, Count: took.Count}); took != want || took.Count == 0 {
		t.Errorf("%+v, want %+v", took, want)
	}
	p.Free()
	f, err := d.NewFrame()
	if err != nil {
		t.Fatal(err)
	}
	f.Run(device.Run{Program: p, Target: x, Block: f.Block(make([]uint32, 4)), Size: 16})
	if _, err := d.Submit(f); err == nil {
		t.Error("a freed program is taken")
	}
	if err := d.Err(); err != nil {
		t.Error(err)
	}
}

// A driver that hangs over a program doesn't keep the others from drawing.
func TestProgramHangs(t *testing.T) {
	d := openFake(t, "hang program 1")
	d.mu.Lock()
	d.lim.program = 300 * time.Millisecond
	d.mu.Unlock()
	p := newProgram(t, d, "x")
	x := texture8(t, d, 5, 3)
	if _, err := paint(d, x, 1); err != nil {
		t.Fatal(err)
	}
	if err := made(t, p); !errors.Is(err, errHangs) {
		t.Errorf("the program that hangs: %v", err)
	}
	if err := made(t, newProgram(t, d, "x")); err != nil {
		t.Errorf("the one after it: %v", err)
	}
	if err := d.Err(); err != nil {
		t.Error(err)
	}
}

func TestProgramCrashes(t *testing.T) {
	d := openFake(t, "crash program 1")
	p := newProgram(t, d, "x")
	if err := made(t, p); err == nil {
		t.Error("no error")
	}
	if !errors.Is(d.Err(), ErrEnded) {
		t.Errorf("the device: %v", d.Err())
	}
	p.Free()
	if _, err := d.NewProgram([]byte("x"), device.BGRA8); err == nil {
		t.Error("a lost device takes programs")
	}
}
