//go:build arm64

package paint

import (
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/metal"
)

// openDevice has no use for log: with the environment variable
// MTL_DEBUG_LAYER=1 Metal checks what it is told, and ends the test at a
// mistake.
func openDevice(name string, _ bool, _ func(string)) (device.Device, error) {
	d, err := metal.Open(metal.Options{Name: name})
	if err != nil {
		return nil, err // not a nil *metal.Device
	}
	return d, nil
}
