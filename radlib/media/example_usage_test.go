package media_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/media"
)

// Kind names a track's type in logs and error messages.
func ExampleKind_String() {
	for _, k := range []media.Kind{media.KindVideo, media.KindAudio, media.KindSubtitle, media.KindUnknown} {
		fmt.Printf("%v: %s\n", k, k)
	}
	// Output:
	// video: video
	// audio: audio
	// subtitle: subtitle
	// unknown: unknown
}
