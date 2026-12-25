//go:build arm64

package helper

import (
	"errors"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/metal"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
)

// Metal's own checks need no Log: they are turned on by the environment
// variable MTL_DEBUG_LAYER=1 and end the helper at a mistake.
var system = remote.System{
	Open: func(o remote.Options) (device.Device, error) {
		d, err := metal.Open(metal.Options{Name: o.Name})
		if err != nil {
			return nil, err // not a nil *metal.Device
		}
		return d, nil
	},
	Kind: func(err error) remote.Kind {
		if errors.Is(err, metal.ErrMemory) {
			return remote.Away
		}
		return remote.Plain
	},
	Order: remote.OrderShared,
}
