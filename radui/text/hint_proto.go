package text

import "os"

// TEMPORARY, for showing the prototypes before the desktop's settings
// reach the Renderer. Remove this file: RADUI_PROTO_HINT=1 turns
// HintingSlight on in every Renderer, and RADUI_PROTO_LCD=rgb or bgr
// subpixel antialiasing.
var protoHint = os.Getenv("RADUI_PROTO_HINT") == "1"

var protoSubpixel = map[string]Subpixel{"rgb": SubpixelRGB, "bgr": SubpixelBGR}[os.Getenv("RADUI_PROTO_LCD")]
