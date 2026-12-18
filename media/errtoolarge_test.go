package media_test

import (
	"errors"
	"fmt"
	"testing"

	"git.radon.win/radon/radlib-go/v2/media"
	"git.radon.win/radon/radlib-go/v2/media/matroska"
	"git.radon.win/radon/radlib-go/v2/media/mp4"
	"git.radon.win/radon/radlib-go/v2/media/ogg"
	"git.radon.win/radon/radlib-go/v2/media/tags"
)

// TestErrTooLarge (issue #147): every container's ErrTooLarge, wrapped
// or not, matches media.ErrTooLarge, and the containers' sentinels stay
// distinct from each other.
func TestErrTooLarge(t *testing.T) {
	all := []error{matroska.ErrTooLarge, mp4.ErrTooLarge, ogg.ErrTooLarge, tags.ErrTooLarge}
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
