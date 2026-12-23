//go:build !radui_nodict

package text

import (
	"git.radon.win/radon/radgo/radlib/unicode/linebreak"
	"git.radon.win/radon/radgo/radlib/unicode/linebreak/dict"
)

// lbOptions are the line breaking options of every layout: Thai, Lao,
// Khmer and Myanmar break at the word boundaries of linebreak/dict
// (Experimental). Build with the radui_nodict tag to leave the word
// lists out (see the package doc).
var lbOptions = linebreak.Options{Dictionary: dict.Default()}
