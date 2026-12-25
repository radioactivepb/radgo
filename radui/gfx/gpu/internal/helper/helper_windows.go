package helper

import (
	"os"
	"strings"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/d3d11"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
)

// Open opens the card in this process. With RADUI_GPU=d3d12 that is with
// Direct3D 12, if it can, and otherwise with Direct3D 11. In the app noHelper
// says why it isn't open in a helper.
func Open(o remote.Options, noHelper error) (device.Device, error) {
	if o.Had {
		d3d11.HadCard()
	}
	if strings.EqualFold(os.Getenv("RADUI_GPU"), "d3d12") {
		if d, err := openD3D12(o, noHelper); err == nil {
			return d, nil
		}
		// If the card is gone, Direct3D 11 fails too, and its errors say
		// whether trying again helps.
	}
	d, err := d3d11.Open(d3d11.Options{Software: o.Software, Name: o.Name, Log: o.Log, NoHelper: noHelper})
	if err != nil {
		return nil, err // not a nil *d3d11.Device
	}
	return d, nil
}

var system = remote.System{
	Open: func(o remote.Options) (device.Device, error) { return Open(o, nil) },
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
