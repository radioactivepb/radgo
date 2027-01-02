//go:build linux && (amd64 || arm64)

package decode

import (
	"os"

	"git.radon.win/radon/radgo/internal/vidframe"
)

// The tests of radlib/video/internal/vaapi run those of this package over their
// driver, with a device that stands for the card.
func init() {
	if n := os.Getenv("VAAPI_TEST_NODE"); n != "" {
		vidframe.VideoNodes = []string{n}
	}
}
