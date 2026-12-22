//go:build radui_nodict

package text

import "git.radon.win/radon/radgo/radlib/unicode/linebreak"

// lbOptions are the line breaking options of every layout. With the
// radui_nodict build tag there is no dictionary, so Thai, Lao, Khmer
// and Myanmar break only at spaces and punctuation.
var lbOptions = linebreak.Options{}
