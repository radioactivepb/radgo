//go:build radui_nodict

package words

import "git.radon.win/radon/radgo/radlib/unicode/segment"

// Options has no dictionary with the radui_nodict build tag, so each Thai,
// Lao, Khmer or Myanmar character is a word.
var Options = segment.Options{}
