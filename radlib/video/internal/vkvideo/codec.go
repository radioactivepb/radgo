//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"errors"
	"fmt"
	"image"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
)

// newCodec returns the codec of a track.
func newCodec(t media.Track) (codec, uint32, error) {
	switch t.Codec {
	case media.CodecH264:
		c, err := newH264(t)
		return c, opH264, err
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

// aspect returns the size to show a picture at whose pixels have the shape
// sw:sh, or zero for square ones.
func aspect(w, h, sw, sh int) image.Point {
	if sw <= 0 || sh <= 0 || sw == sh {
		return image.Point{}
	}
	if sw > sh {
		return image.Pt(int(min((int64(w)*int64(sw)+int64(sh)/2)/int64(sh), 1<<16)), h)
	}
	return image.Pt(w, int(min((int64(h)*int64(sh)+int64(sw)/2)/int64(sw), 1<<16)))
}

// chromaSite turns the number of H.273 for the place of chroma samples into
// the package's.
func chromaSite(present bool, n uint8) video.ChromaSite {
	if !present || n > 2 {
		return video.ChromaUnknown
	}
	return [...]video.ChromaSite{video.ChromaLeft, video.ChromaCenter, video.ChromaTopLeft}[n]
}

// events are for frames that are shown when they are decoded or by a later
// packet, as long as they are in a slot: those of VP9, AV1 and H.265.
type slotFrames struct {
	next uint64
	in   [maxSlots + 1]uint64 // the frame in each slot, 0 for none
}

// put says that a new frame goes into a slot. The one that was there can't be
// shown any more.
func (s *slotFrames) put(slot int) (frame uint64, gone []event) {
	if old := s.in[slot]; old != 0 {
		gone = []event{{frame: old, last: true}}
	}
	s.next++
	s.in[slot] = s.next
	return s.next, gone
}
