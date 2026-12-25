package helper

import (
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
)

var system = remote.System{
	Open: func(o remote.Options) (device.Device, error) {
		if o.Had {
			d3d11.HadCard()
		}
		d, err := d3d11.Open(d3d11.Options{Software: o.Software, Name: o.Name, Log: o.Log})
		if err != nil {
			return nil, err // not a nil *d3d11.Device
		}
		return d, nil
	},
	Kind: func(err error) remote.Kind {
		switch {
		case d3d11.Away(err):
			return remote.Away
		case d3d11.Passing(err):
			return remote.Passing
		}
		return remote.Plain
	},
	Order: remote.Chains{}.Order,
}
