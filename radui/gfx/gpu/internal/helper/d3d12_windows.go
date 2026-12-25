//go:build amd64 || arm64

package helper

import (
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d12"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
)

func openD3D12(o remote.Options, noHelper error) (device.Device, error) {
	d, err := d3d12.Open(d3d12.Options{Software: o.Software, Name: o.Name, Log: o.Log, Windows: true, NoHelper: noHelper})
	if err != nil {
		return nil, err // not a nil *d3d12.Device
	}
	return d, nil
}
