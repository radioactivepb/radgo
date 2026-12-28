package decode

import (
	"slices"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/decode/internal/stream"
)

// reorder takes frames in decoding order and gives them out in the order of
// their times, for decoders that don't. depth is the most frames that come
// before another one in decoding order and are shown after it: with one more
// than that held, the earliest of them is next.
type reorder struct {
	depth int
	held  []*video.Frame // by Time
}

// add takes a frame.
func (r *reorder) add(f *video.Frame) {
	i := len(r.held)
	for i > 0 && r.held[i-1].Time > f.Time {
		i--
	}
	r.held = slices.Insert(r.held, i, f)
}

// ready appends to out the frames that no later one can come before.
func (r *reorder) ready(out []*video.Frame) []*video.Frame {
	n := max(len(r.held)-max(r.depth, 0), 0)
	out = append(out, r.held[:n]...)
	r.held = slices.Delete(r.held, 0, n)
	return out
}

// drain appends to out all frames that are held, for the end of a stream.
func (r *reorder) drain(out []*video.Frame) []*video.Frame {
	out = append(out, r.held...)
	r.held = nil
	return out
}

// reset releases the frames that are held.
func (r *reorder) reset() {
	for _, f := range r.held {
		f.Release()
	}
	r.held = nil
}

// reorderDepth returns how many frames of a track can come before one in
// decoding order and be shown after it, as far as CodecPrivate says. VP9 and
// AV1 have their frames in order.
func reorderDepth(t media.Track) int {
	if t.Codec != media.CodecH264 && t.Codec != media.CodecH265 {
		return 0
	}
	n, err := stream.NewNAL(t.Codec == media.CodecH265, t.CodecPrivate)
	if err != nil || n.Sets() == nil {
		return 16 // the most there is
	}
	return n.Info().Reorder
}
