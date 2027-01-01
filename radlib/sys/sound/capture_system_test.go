//go:build windows || darwin

package sound

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// capture starts one, or skips where the system has no such thing. macOS
// asks the user for permission, so there it takes RADLIB_CAPTURE_LIVE=1.
func capture(t *testing.T, pid int) *Capture {
	t.Helper()
	if runtime.GOOS == "darwin" && os.Getenv("RADLIB_CAPTURE_LIVE") != "1" {
		t.Skip("RADLIB_CAPTURE_LIVE is not set")
	}
	// On macOS this waits for the user's answer.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := CaptureProgram(ctx, pid, &CaptureOptions{Name: "radgo test"})
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// helper runs this test binary as a program that plays.
func helper(t *testing.T) (*exec.Cmd, io.Reader) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "-test.run=^TestCaptureHelper$")
	cmd.Env = append(os.Environ(), "RADLIB_CAPTURE_HELPER=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	return cmd, out
}

// level is a source of one value for ever.
type level float32

func (level) Format() audio.Format { return audio.Format{SampleRate: 48000, Channels: 2} }

func (v level) ReadFloat32(p []float32) (int, error) {
	for i := range p {
		p[i] = float32(v)
	}
	return len(p) / 2 * 2, nil
}

// TestCaptureHelper is the captured program.
func TestCaptureHelper(t *testing.T) {
	if os.Getenv("RADLIB_CAPTURE_HELPER") == "" {
		t.Skip("run by the capture tests")
	}
	p, err := Play(context.Background(), level(0.05), nil)
	if err != nil {
		os.Stdout.WriteString("silent\n")
		time.Sleep(time.Minute)
		return
	}
	defer p.Close()
	os.Stdout.WriteString("plays!\n")
	time.Sleep(time.Minute)
}

func TestCaptureStartAndClose(t *testing.T) {
	cmd, _ := helper(t)
	c := capture(t, cmd.Process.Pid)
	if want := runtime.GOOS == "windows"; c.Heard() != want {
		t.Errorf("Heard is %v", !want)
	}
	done := make(chan error, 1)
	go func() {
		buf := make([]float32, 960)
		for {
			if _, err := c.ReadFloat32(buf); err != nil {
				done <- err
				return
			}
		}
	}()
	time.Sleep(500 * time.Millisecond)
	if err := c.Close(); err != nil {
		t.Error(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read goes on")
	}
}

func TestCaptureMissingProcess(t *testing.T) {
	_, err := CaptureProgram(context.Background(), 0x7FFFFFF0, nil)
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the error is %v", err)
	}
}

// TestCapturePlaying needs an output device.
func TestCapturePlaying(t *testing.T) {
	cmd, out := helper(t)
	line := make([]byte, 7)
	if _, err := io.ReadFull(out, line); err != nil || string(line) != "plays!\n" {
		t.Skipf("no output device here (%q, %v)", line, err)
	}
	c := capture(t, cmd.Process.Pid)
	timer := time.AfterFunc(10*time.Second, func() { c.Close() })
	defer timer.Stop()
	buf := make([]float32, 960)
	for good := 0; good < 9600; {
		n, err := c.ReadFloat32(buf)
		if err != nil {
			t.Fatalf("after %d good samples: %v", good, err)
		}
		for _, v := range buf[:n] {
			if math.Abs(float64(v)-0.05) < 5e-3 {
				good++
			} else {
				good = 0
			}
		}
	}
}
