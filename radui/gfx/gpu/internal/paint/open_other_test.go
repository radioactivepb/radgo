//go:build !windows && !(linux && (amd64 || arm64)) && !(darwin && arm64)

package paint

import "git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"

func openDevice(string, bool, func(string)) (device.Device, error) {
	return nil, errNoDevice
}
