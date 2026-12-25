//go:build amd64 || arm64

package helper

import (
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/vulkan"
)

var system = remote.System{
	Open: func(o remote.Options) (device.Device, error) {
		d, err := vulkan.Open(vulkan.Options{Software: o.Software, Name: o.Name, Log: o.Log})
		if err != nil {
			return nil, err // not a nil *vulkan.Device
		}
		return d, nil
	},
}
