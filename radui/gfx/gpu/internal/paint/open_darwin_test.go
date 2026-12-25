//go:build arm64

package paint

import (
	"os"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	_ "git.radon.win/radon/radgo/radui/gfx/gpu/internal/helper"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/metal"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
)

// remotely has the tests draw through a helper, as windows do.
var remotely = os.Getenv("RADUI_GPU_REMOTE") != ""

// openDevice has no use for log: with the environment variable
// MTL_DEBUG_LAYER=1 Metal checks what it is told, and ends the test at a
// mistake.
func openDevice(name string, _ bool, _ func(string)) (device.Device, error) {
	if remotely {
		d, err := remote.Open(remote.Options{Name: name})
		if err != nil {
			return nil, err // not a nil *remote.Device
		}
		return d, nil
	}
	d, err := metal.Open(metal.Options{Name: name})
	if err != nil {
		return nil, err // not a nil *metal.Device
	}
	return d, nil
}
