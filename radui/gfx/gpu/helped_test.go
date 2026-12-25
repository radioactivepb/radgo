//go:build windows || (darwin && arm64)

package gpu

import (
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
)

// The reason why the driver runs in the app gets to where the app can ask
// for it.
func TestNoHelper(t *testing.T) {
	t.Setenv("RADUI_GPU_HELPER", "off")
	failed := errors.New("no card here")
	var why error
	_, err := openHelped(remote.Options{}, func(noHelper error) (device.Device, error) {
		why = noHelper
		return nil, failed
	})
	if why != errHelperOff || err != failed {
		t.Errorf("opened in the app because of %v, which returned %v", why, err)
	}
	if testing.Short() {
		return
	}
	d, err := openCard(0)
	if err != nil {
		t.Skip(err)
	}
	defer d.Close()
	if got := d.Info().NoHelper; got != errHelperOff {
		t.Errorf("the card says %v", got)
	}
}

// A driver that has failed in a helper isn't run in the app when the next
// helper can't be started.
func TestFailedDriverStaysOut(t *testing.T) {
	t.Setenv("RADUI_GPU_HELPER", "")
	defer func(open func(remote.Options) (*remote.Device, error), f func() bool) {
		openRemote, driverFailed = open, f
	}(openRemote, driverFailed)
	openRemote = func(remote.Options) (*remote.Device, error) { return nil, remote.ErrStart }
	for _, failed := range []bool{false, true} {
		driverFailed = func() bool { return failed }
		opened := false
		_, err := openHelped(remote.Options{}, func(error) (device.Device, error) {
			opened = true
			return nil, errors.New("no card here")
		})
		if opened == failed || err == nil {
			t.Errorf("failed before: %v, opened in the app: %v, %v", failed, opened, err)
		}
	}
}
