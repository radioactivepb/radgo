package decode

import (
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
)

func TestReorder(t *testing.T) {
	// Times in decoding order: two groups with a key frame first, each
	// with frames that are shown two places later than they are decoded,
	// the second one open: frames after its key frame are shown before it.
	in := []int{0, 4, 2, 1, 3, 8, 6, 5, 7, 12, 10, 9, 11, 16, 14, 13, 15}
	var released int
	for _, depth := range []int{2, 3, 16} {
		r := reorder{depth: depth}
		var out []*video.Frame
		for i, at := range in {
			r.add(&video.Frame{Time: time.Duration(at)})
			before := len(out)
			out = r.ready(out)
			if len(r.held) > depth || i < depth && len(out) != before {
				t.Fatalf("depth %d, frame %d: %d held, %d out", depth, i, len(r.held), len(out))
			}
		}
		out = r.drain(out)
		var got []int
		for _, f := range out {
			got = append(got, int(f.Time))
		}
		want := slices.Sorted(slices.Values(in))
		if !slices.Equal(got, want) {
			t.Errorf("depth %d: %v", depth, got)
		}
		// Again after drain.
		r.add(&video.Frame{Time: 1, OnRelease: func(*video.Frame) { released++ }})
		r.reset()
		if got := r.drain(nil); len(got) != 0 {
			t.Errorf("%d frames after reset", len(got))
		}
	}
	if released != 3 {
		t.Errorf("reset released %d frames", released)
	}
}

// Depth 0 gives each frame at once, also with times that go back.
func TestReorderNone(t *testing.T) {
	var r reorder
	for _, at := range []time.Duration{5, 6, 1, 1, 2} {
		r.add(&video.Frame{Time: at})
		if out := r.ready(nil); len(out) != 1 || out[0].Time != at {
			t.Fatalf("%v: %d frames", at, len(out))
		}
	}
}

func TestReorderDepth(t *testing.T) {
	for _, c := range []struct {
		track media.Track
		want  int
	}{
		{media.Track{Codec: media.CodecVP9}, 0},
		{media.Track{Codec: media.CodecAV1}, 0},
		{media.Track{Codec: media.CodecH264}, 16},
		{media.Track{Codec: media.CodecH265, CodecPrivate: []byte{1, 2, 3}}, 16},
	} {
		if got := reorderDepth(c.track); got != c.want {
			t.Errorf("%s: %d, want %d", c.track.Codec, got, c.want)
		}
	}
}
