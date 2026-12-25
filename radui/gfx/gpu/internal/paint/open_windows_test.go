package paint

import (
	"os"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	_ "git.radon.win/radon/radgo/radui/gfx/gpu/internal/helper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
)

// remotely has the tests draw through a helper, as apps do.
var remotely = os.Getenv("RADUI_GPU_REMOTE") != ""

func openDevice(name string, checked bool, log func(string)) (device.Device, error) {
	if !checked {
		log = nil
	}
	if remotely {
		d, err := remote.Open(remote.Options{Software: true, Name: name, Log: log})
		if err != nil {
			return nil, err // not a nil *remote.Device
		}
		return d, nil
	}
	d, err := d3d11.Open(d3d11.Options{Software: true, Name: name, Log: log})
	if err != nil {
		return nil, err // not a nil *d3d11.Device
	}
	return d, nil
}
