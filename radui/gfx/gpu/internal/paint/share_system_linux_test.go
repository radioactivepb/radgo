//go:build linux && (amd64 || arm64)

package paint

import (
	"os"
	"syscall"

	"git.radon.win/radon/radgo/internal/vidframe"
)

// TestKeepDraw in radlib/video/internal/vaapi brings a driver of VA-API and a
// device that stands for the card, which is then that of the renderer.
func init() {
	node := os.Getenv("VAAPI_TEST_NODE")
	if node == "" {
		return
	}
	vidframe.VideoNodes = []string{node}
	var st syscall.Stat_t
	if syscall.Stat(node, &st) == nil {
		drawsOn = func(card [32]byte) { vidframe.DrawsOn.Store(&vidframe.DrawingCard{Card: card, Node: uint64(st.Rdev)}) }
	}
}
