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
