//go:build !amd64 && !arm64

package helper

import (
	"errors"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"
)

func openD3D12(remote.Options, error) (device.Device, error) {
	return nil, errors.New("Direct3D 12 needs a program of 64 bits")
}
