//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"errors"
	"fmt"
	"image"
	"slices"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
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

// slotFrames knows which frame is in which slot. H.265, VP9 and AV1 show
// pictures by their slots.
type slotFrames struct {
	next uint64
	in   [maxSlots + 1]uint64 // the frame in each slot, 0 for none
}

// put says that a new frame goes into a slot. The one that was there can't be
// shown any more.
func (s *slotFrames) put(slot int) (frame uint64, gone []event) {
	gone = s.free(nil, slot)
	s.next++
	s.in[slot] = s.next
	return s.next, gone
}

func (s *slotFrames) free(e []event, slot int) []event {
	if old := s.in[slot]; old != 0 {
		e = append(e, event{frame: old, last: true})
		s.in[slot] = 0
	}
	return e
}

func (s *slotFrames) clear() { clear(s.in[:]) }

// after returns the events after a picture of VP9 or AV1: whether the one in a
// slot is shown, with the time of p, and which slots are free then.
func (s *slotFrames) after(slot int, show bool, free []int, p media.Packet) (e []event) {
	if show {
		p.Data = nil
		e = append(e, event{frame: s.in[slot], show: true, at: &p})
	}
	for _, f := range free {
		e = s.free(e, f)
	}
	return e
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
