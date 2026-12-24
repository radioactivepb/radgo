package paint

import (
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

func openDevice(name string, checked bool, log func(string)) (device.Device, error) {
	o := d3d11.Options{Software: true, Name: name}
	if checked {
		o.Log = log
	}
	d, err := d3d11.Open(o)
	if err != nil {
		return nil, err // not a nil *d3d11.Device
	}
	return d, nil
}
