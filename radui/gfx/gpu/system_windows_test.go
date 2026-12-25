package gpu

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// errCrash is what opening a card returns when its driver fails, errAway
// while the driver is updated.
var errCrash, errAway = d3d11.ErrDriver, d3d11.ErrNoCard

// remotely has the tests draw through a helper, as apps do.
var remotely = os.Getenv("RADUI_GPU_REMOTE") != ""

func openTest(name string, log func(string)) (device.Device, error) {
	if remotely {
		d, err := remote.Open(remote.Options{Software: true, Name: name, Log: log})
		if err != nil {
			return nil, err // not a nil *remote.Device
		}
		d3d11.HadCard()
		return d, nil
	}
	d, err := d3d11.Open(d3d11.Options{Software: true, Name: name, Log: log})
	if err != nil {
		return nil, err // not a nil *d3d11.Device
	}
	return d, nil
}

func left(*testing.T) int { return 0 }

var handleCount = syscall.NewLazyDLL("kernel32.dll").NewProc("GetProcessHandleCount")

func held(t *testing.T) int {
	var n uint32
	if r, _, err := handleCount.Call(^uintptr(0), uintptr(unsafe.Pointer(&n))); r == 0 {
		t.Fatal(err)
	}
	return int(n)
}

func lose(_ *testing.T, d device.Device) {
	switch d := d.(type) {
	case *remote.Device:
		d.Kill()
	case *d3d11.Device:
		d.Lose(errors.New("a test took it away"))
	}
}

func TestDisplayOff(t *testing.T) {
	for _, s := range []string{"off", "OFF", "0", "false", "no"} {
		t.Setenv("RADUI_GPU", s)
		d := New(nil).WindowRenderer().Windows(func() {})
		for range 2 {
			w, err := d.NewWindow(0, render.WindowOptions{})
			if w != nil || !errors.Is(err, render.ErrUnsupported) || !strings.Contains(err.Error(), "turned off by RADUI_GPU") {
				t.Errorf("NewWindow = %v, %v", w, err)
			}
		}
		d.Close()
	}
}
