//go:build amd64 || arm64

package paint

import (
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d12"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

func init() {
	openD3D12 = func(name string, log func(string)) (device.Device, error) {
		d, err := d3d12.Open(d3d12.Options{Software: true, Name: name, Log: log})
		if err != nil {
			return nil, err // not a nil *d3d12.Device
		}
		return d, nil
	}
}
