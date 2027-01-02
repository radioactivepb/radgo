//go:build linux && (amd64 || arm64)

package vaapi

import (
	"errors"
	"fmt"
	"image"
	"unsafe"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic"
)

// This file is the seam between the codecs and VA-API: a codec turns packets into
// steps, and the Decoder carries them out without knowing the codec.

// codec follows a stream. There is one implementation for each of H.264, H.265,
// VP9 and AV1.
type codec interface {
	// stream says what the stream needs, from the track's configuration.
	// certain is false if only the packets tell for sure.
	stream() (s stream, certain bool)
	// next returns what to do for a packet. Steps that come with an error
	// are good. They refer to the packet's data.
	next(p media.Packet) ([]step, error)
	// drain returns what is left at the end. After it, and after reset, the
	// next packet is one that can be decoded without others.
	drain() []step
	reset()
}

// step is a picture to decode with the events after it.
type step = hwpic.Step[picture]

// stream is what a context and its surfaces are made for.
type stream struct {
	profiles [3]uint32   // that decode it, the best first; 0 for none
	bits     int         // 8 or 10
	size     image.Point // the largest coded size; zero if it isn't known
	slots    int         // of the decoded picture buffer
	// grows says that pictures may be of another size than the ones they
	// refer to: VP9 and AV1.
	grows bool
}

// picture is a frame or a field to decode.
type picture struct {
	stream stream
	look   *hwpic.Look

	frame uint64
	// fields is 0 for a frame, else which field it is: 1 the upper one, 2
	// the lower.
	fields uint8
	scan   scan

	slot int
	refs []reference
	// grain says that the driver adds film grain, so what is shown isn't
	// what later pictures refer to.
	grain bool

	// write writes the picture's buffers.
	write func(w *writer)
}

// scan is what video.Frame says of interlaced frames.
type scan struct{ interlaced, topFirst bool }

// reference is a slot that a picture may refer to.
type reference struct {
	slot int
	// optional says that the stream doesn't promise the picture, so it is
	// no error if it isn't there.
	optional bool
}

// newCodec returns the codec of a track.
func newCodec(t media.Track) (codec, error) {
	switch t.Codec {
	case media.CodecH264:
		return newH264(t)
	case media.CodecH265:
		return newH265(t)
	case media.CodecVP9:
		return newVP9(t), nil
	case media.CodecAV1:
		return newAV1(t)
	}
	return nil, fmt.Errorf("%w: the codec %q", ErrUnsupported, t.Codec)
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

// writer collects the buffers of a picture.
type writer struct {
	b *chelper.Batch
	// current is the surface that the picture is decoded to, and shown the
	// one with the film grain, or current again.
	current, shown uint32
	// surface returns the surface in a slot, or invalidID. spare is one for
	// what refers to nothing.
	surface func(slot int) uint32
	spare   func() uint32

	params, slices []buffer
	err            error
}

// buffer is the data of a buffer, which vaCreateBuffer copies.
type buffer struct {
	kind, size int
	data       ptr
}

// maxSlices is more than the slices or tiles of a real picture.
const maxSlices = 2048

// params adds a parameter buffer, which the caller fills.
func param[T any](w *writer, kind int) *T {
	p, v := chelper.New[T](w.b)
	w.params = append(w.params, buffer{kind, int(unsafe.Sizeof(*v)), p})
	return v
}

// slice adds the parameters of a slice, which the caller fills, and its data.
func slice[T any](w *writer, data []byte) *T {
	p, v := chelper.New[T](w.b)
	if len(w.slices) >= 2*maxSlices {
		w.err = fmt.Errorf("%w: a picture of more than %d slices", ErrUnsupported, maxSlices)
		return v
	}
	w.slices = append(w.slices, buffer{bufferSliceParameter, int(unsafe.Sizeof(*v)), p}, buffer{bufferSliceData, len(data), w.b.Bytes(data)})
	return v
}
