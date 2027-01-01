package media_test

import (
	"errors"
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/aac"
	"git.radon.win/radon/radgo/radlib/media/ac3"
	"git.radon.win/radon/radgo/radlib/media/aiff"
	"git.radon.win/radon/radgo/radlib/media/alac"
	"git.radon.win/radon/radgo/radlib/media/audio/dsp"
	"git.radon.win/radon/radgo/radlib/media/caf"
	"git.radon.win/radon/radgo/radlib/media/flac"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/media/ogg"
	"git.radon.win/radon/radgo/radlib/media/tags"
	"git.radon.win/radon/radgo/radlib/media/wav"
)

// TestErrTooLarge (issue #147): every container's ErrTooLarge, wrapped
// or not, matches media.ErrTooLarge, and the containers' sentinels stay
// distinct from each other.
func TestErrTooLarge(t *testing.T) {
	all := []error{matroska.ErrTooLarge, mp4.ErrTooLarge, ogg.ErrTooLarge, tags.ErrTooLarge, flac.ErrTooLarge, wav.ErrTooLarge, dsp.ErrTooLarge, aiff.ErrTooLarge, aac.ErrTooLarge, ac3.ErrTooLarge, alac.ErrTooLarge, caf.ErrTooLarge}
	for i, e := range all {
		if !errors.Is(e, media.ErrTooLarge) || !errors.Is(fmt.Errorf("x: %w", e), media.ErrTooLarge) {
			t.Errorf("%v does not match media.ErrTooLarge", e)
		}
		for j, f := range all {
			if i != j && errors.Is(e, f) {
				t.Errorf("%v matches %v", e, f)
			}
		}
	}
	if errors.Is(media.ErrTooLarge, mp4.ErrTooLarge) || errors.Is(media.ErrUnsupported, media.ErrTooLarge) {
		t.Error("media.ErrTooLarge matches the wrong way")
	}
}
