package paint

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device/devicetest"
)

// TestPrograms is here because this package's tests open the devices of all
// systems, in a helper and without.
func TestPrograms(t *testing.T) {
	devicetest.Programs(t, func(t testing.TB) device.Device { return open(t).(*noRead).Device })
}

func TestRations(t *testing.T) {
	devicetest.Rations(t, func(t testing.TB) device.Device { return open(t).(*noRead).Device })
}
