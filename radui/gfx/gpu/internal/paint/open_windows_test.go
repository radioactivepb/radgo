package paint

import (
	"os"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// openD3D12 opens the first device whose name fits with Direct3D 12, where
// that is supported.
var openD3D12 func(name string, log func(string)) (device.Device, error)

// With RADUI_GPU=d3d12 the tests are for that, as an app is.
func openDevice(name string, checked bool, log func(string)) (device.Device, error) {
	if !checked {
		log = nil
	}
	if os.Getenv("RADUI_GPU") == "d3d12" {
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
