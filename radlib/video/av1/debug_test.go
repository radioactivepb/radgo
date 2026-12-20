package av1

import "os"

func init() { debugPanics = os.Getenv("RADLIB_AV1_PANIC") != "" }
