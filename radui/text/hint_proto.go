package text

import "os"

// TEMPORARY, for showing the prototype of slight hinting before the
// desktop's setting reaches the Renderer. Drop the commit that adds this
// file: RADUI_PROTO_HINT=1 turns HintingSlight on in every Renderer.
var protoHint = os.Getenv("RADUI_PROTO_HINT") == "1"
