//go:build linux && (amd64 || arm64)

package decode

import (
	"errors"
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/vaapi"
	"git.radon.win/radon/radgo/radlib/video/internal/vkvideo"
)

// cardDecoder is the backend for Linux, over Vulkan Video or VA-API.
type cardDecoder struct {
	d interface {
		Name() string
		Decode(media.Packet) ([]*video.Frame, error)
		Drain() ([]*video.Frame, error)
		Reset() error
		Close()
	}
	api string
}

func init() {
	vidframe.SharedOf = func(f any) (vidframe.Shared, bool) {
		if s, ok := vkvideo.SharedOf(f.(*video.Frame)); ok {
			return s, true
		}
		return vaapi.SharedOf(f.(*video.Frame))
	}
}

// openSystem opens the system's decoder: Vulkan Video, or VA-API for cards and
// drivers from before it.
func openSystem(t media.Track, o Options) (backend, error) {
	if o.OnlySoftware {
		return nil, fmt.Errorf("%w: Linux has no software decoder", ErrUnsupported)
	}
	vk, err := vkvideo.Open(t, vkvideo.Options{KeepOnCard: o.KeepOnCard, MaxPixels: o.MaxPixels})
	if err == nil {
		return &cardDecoder{vk, "Vulkan Video"}, nil
	}
	first := cardError(err)
	if errors.Is(first, ErrTooLarge) {
		return nil, first
	}
	va, err := vaapi.Open(t, vaapi.Options{KeepOnCard: o.KeepOnCard, MaxPixels: o.MaxPixels})
	if err != nil {
		second := cardError(err)
		if errors.Is(first, ErrUnsupported) && errors.Is(second, ErrUnsupported) {
			short := func(err error) string { return strings.TrimPrefix(err.Error(), ErrUnsupported.Error()+": ") }
			return nil, fmt.Errorf("%w: Vulkan Video: %s; VA-API: %s", ErrUnsupported, short(first), short(second))
		}
		return nil, fmt.Errorf("Vulkan Video: %w; VA-API: %w", first, second)
	}
	return &cardDecoder{va, "VA-API"}, nil
}

func (v *cardDecoder) info() Info {
	return Info{Name: v.api + " (" + v.d.Name() + ")", Hardware: true}
}

func (v *cardDecoder) decode(p media.Packet) ([]*video.Frame, error) {
	f, err := v.d.Decode(p)
	return f, cardError(err)
}

func (v *cardDecoder) drain() ([]*video.Frame, error) {
	f, err := v.d.Drain()
	return f, cardError(err)
}

func (v *cardDecoder) reset() error { return cardError(v.d.Reset()) }

func (v *cardDecoder) close() { v.d.Close() }

// cardError makes an error of vkvideo or vaapi one of this package's.
func cardError(err error) error {
	for _, e := range [][2]error{
		{vkvideo.ErrUnsupported, ErrUnsupported}, {vkvideo.ErrData, ErrData}, {vkvideo.ErrTooLarge, ErrTooLarge}, {vkvideo.ErrLost, ErrLost},
		{vaapi.ErrUnsupported, ErrUnsupported}, {vaapi.ErrData, ErrData}, {vaapi.ErrTooLarge, ErrTooLarge}, {vaapi.ErrLost, ErrLost},
	} {
		if errors.Is(err, e[0]) {
			return fmt.Errorf("%w: %s", e[1], strings.TrimPrefix(err.Error(), e[0].Error()+": "))
		}
	}
	return err
}
