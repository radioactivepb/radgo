//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"errors"
	"fmt"
	"slices"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/media"
)

// newCodec returns the codec of a track.
func newCodec(t media.Track) (codec, uint32, error) {
	switch t.Codec {
	case media.CodecH264:
		c, err := newH264(t)
		return c, opH264, err
	case media.CodecH265:
		c, err := newH265(t)
		return c, opH265, err
	case media.CodecVP9:
		return newVP9(t), opVP9, nil
	case media.CodecAV1:
		c, err := newAV1(t)
		return c, opAV1, err
	}
	return nil, 0, fmt.Errorf("%w: the codec %q", ErrUnsupported, t.Codec)
}

// wrong makes an error of a parser one of this package's.
func wrong(err, unsupported error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unsupported):
		return fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	return fmt.Errorf("%w: %w", ErrData, err)
}

// chromaFlag returns the chroma format of a stream with these shifts, for
// VkVideoProfileInfoKHR.
func chromaFlag(gray bool, x, y uint8) uint32 {
	switch {
	case gray:
		return chroma400
	case x == 1 && y == 1:
		return chroma420
	case x == 1:
		return chroma422
	}
	return chroma444 // or 4:4:0, which nobody has either
}

// namedSlots returns the references of VP9 and AV1, where some names can have
// the same slot. info is asked for that of a name.
func namedSlots(slots []int, info func(name int) func(*chelper.Batch) ptr) (refs []reference) {
	for i, slot := range slots {
		if slot >= 0 && !slices.Contains(slots[:i], slot) {
			refs = append(refs, reference{slot: slot, n: 1, info: info(i)})
		}
	}
	return refs
}
