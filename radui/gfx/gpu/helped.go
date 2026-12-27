//go:build windows || (darwin && arm64)

package gpu

import (
	"errors"
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	_ "git.radon.win/radon/radgo/radui/gfx/gpu/internal/helper" // the app is its own helper
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
)

// Tests replace these.
var (
	openRemote   = remote.Open
	driverFailed = remote.Failed // whether a helper has crashed or hung
)

// openHelped opens the card in a helper process, so that a driver that
// crashes or hangs doesn't harm the app. Only if none can be started, which
// says nothing against the driver, does inside open it in the app itself, with
// the reason for [device.Info]; not if the driver has failed in a helper
// before. The environment variable RADUI_GPU_HELPER=off does that too, to
// compare.
func openHelped(o remote.Options, inside func(noHelper error) (device.Device, error)) (device.Device, error) {
	if isOff(os.Getenv("RADUI_GPU_HELPER")) {
		return inside(errHelperOff)
	}
	d, err := openRemote(o)
	if err == nil {
		return d, nil
	}
	if !errors.Is(err, remote.ErrStart) {
		return nil, err // not a nil *remote.Device
	}
	if driverFailed() {
		// It would take the app along. The CPU draws while no helper starts.
		return nil, fmt.Errorf("gpu: the driver has failed before, so it isn't run inside the app: %w", err)
	}
	return inside(err)
}

var errHelperOff = errors.New("gpu: the environment variable RADUI_GPU_HELPER says no")

// remotePassing is passing for the errors of a helper: ok is false if err
// isn't one.
func remotePassing(err error) (passing, ok bool) {
	if e := (*remote.Error)(nil); errors.As(err, &e) {
		return e.Kind == remote.Passing || e.Kind == remote.Away, true
	}
	return true, errors.Is(err, remote.ErrEnded)
}

// remoteAway is away for them.
func remoteAway(err error) (away, ok bool) {
	if e := (*remote.Error)(nil); errors.As(err, &e) {
		return e.Kind == remote.Away, true
	}
	return false, errors.Is(err, remote.ErrEnded)
}
