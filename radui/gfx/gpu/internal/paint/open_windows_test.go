package paint

import (
	"errors"
	"os"
	"strings"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	_ "git.radon.win/radon/radgo/radui/gfx/gpu/internal/helper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
)

// remotely has the tests draw through a helper, as apps do.
var remotely = os.Getenv("RADUI_GPU_REMOTE") != ""

// wantD3D12 has them use Direct3D 12, as it does for apps.
var wantD3D12 = os.Getenv("RADUI_GPU") == "d3d12"

// openD3D12 opens the first device whose name fits with Direct3D 12, where
// that is supported.
var openD3D12 func(name string, log func(string)) (device.Device, error)

func openDevice(name string, checked bool, log func(string)) (device.Device, error) {
	if !checked {
		log = nil
	}
	if remotely {
		d, err := remote.Open(remote.Options{Software: true, Name: name, Log: log})
		if err != nil {
			return nil, err // not a nil *remote.Device
		}
		if name := d.Info().Name; wantD3D12 != strings.Contains(name, "Direct3D 12") {
			d.Close()
			return nil, errors.New("the helper took the other Direct3D on " + name)
		}
		return d, nil
	}
	if wantD3D12 {
		if openD3D12 == nil {
			return nil, errNoDevice
		}
		return openD3D12(name, log)
	}
	d, err := d3d11.Open(d3d11.Options{Software: true, Name: name, Log: log})
	if err != nil {
		return nil, err // not a nil *d3d11.Device
	}
	return d, nil
}
