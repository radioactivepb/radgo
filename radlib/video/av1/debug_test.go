package av1

import (
	"os"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

func init() { codec.DebugPanics = os.Getenv("RADLIB_AV1_PANIC") != "" }
