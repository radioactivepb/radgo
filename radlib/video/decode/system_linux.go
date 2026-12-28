//go:build linux && (amd64 || arm64)

package decode

import (
	"errors"
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/vkvideo"
)

// vulkanVideo is the backend for Linux.
type vulkanVideo struct {
	d *vkvideo.Decoder
}

func init() {
	vidframe.SharedOf = func(f any) (vidframe.Shared, bool) { return vkvideo.SharedOf(f.(*video.Frame)) }
}

// openSystem opens the system's decoder.
func openSystem(t media.Track, o Options) (backend, error) {
	if o.OnlySoftware {
		return nil, fmt.Errorf("%w: Vulkan Video is no software decoder", ErrUnsupported)
	}
	d, err := vkvideo.Open(t, vkvideo.Options{KeepOnCard: o.KeepOnCard, MaxPixels: o.MaxPixels})
	if err != nil {
		return nil, vulkanError(err)
	}
	return &vulkanVideo{d}, nil
}

func (v *vulkanVideo) info() Info {
	return Info{Name: "Vulkan Video (" + v.d.Name() + ")", Hardware: true}
}

func (v *vulkanVideo) decode(p media.Packet) ([]*video.Frame, error) {
	f, err := v.d.Decode(p)
	return f, vulkanError(err)
}

func (v *vulkanVideo) drain() ([]*video.Frame, error) {
	f, err := v.d.Drain()
	return f, vulkanError(err)
}

func (v *vulkanVideo) reset() error { return vulkanError(v.d.Reset()) }

func (v *vulkanVideo) close() { v.d.Close() }

// vulkanError makes an error of vkvideo one of this package's.
func vulkanError(err error) error {
	for _, e := range [][2]error{{vkvideo.ErrUnsupported, ErrUnsupported}, {vkvideo.ErrData, ErrData}, {vkvideo.ErrTooLarge, ErrTooLarge}, {vkvideo.ErrLost, ErrLost}} {
		if errors.Is(err, e[0]) {
			return fmt.Errorf("%w: %s", e[1], strings.TrimPrefix(err.Error(), e[0].Error()+": "))
		}
	}
	return err
}
