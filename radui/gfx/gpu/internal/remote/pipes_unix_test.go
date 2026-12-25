//go:build linux || (darwin && arm64)

package remote

import (
	"errors"
	"image"
	"syscall"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// The app never waits for a pipe that is full because the helper stands
// still.
func TestFullPipe(t *testing.T) {
	quickly(t)
	d := openFake(t, "")
	x := texture8(t, d, 10, 10)
	if err := syscall.Kill(d.proc.cmd.Process.Pid, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	for range maxFlying {
		f, err := d.NewFrame()
		if errors.Is(err, ErrEnded) { // a slow machine
			break
		} else if err != nil {
			t.Fatal(err)
		}
		f.Texels.Append(400)
		for range 5000 { // more orders than a pipe holds
			f.Ops = append(f.Ops, device.Op{Upload: device.Upload{Texture: x, Rect: image.Rect(0, 0, 10, 10)}})
		}
		if _, err := d.Submit(f); err != nil && !errors.Is(err, ErrEnded) {
			t.Fatal(err)
		}
	}
	if took := time.Since(begin); took > 3*time.Second {
		t.Errorf("Submit waits: %v", took)
	}
	select {
	case <-d.Lost():
	case <-time.After(10 * time.Second):
		t.Fatal("nobody noticed")
	}
}
