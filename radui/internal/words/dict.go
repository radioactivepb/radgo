//go:build !radui_nodict

package words

import (
	"git.radon.win/radon/radgo/radlib/unicode/linebreak/dict"
	"git.radon.win/radon/radgo/radlib/unicode/segment"
)

// Options splits Thai, Lao, Khmer and Myanmar into the words of
// linebreak/dict (Experimental). Build with the radui_nodict tag to leave
// the word lists out; each character is then a word, as UAX #29 says.
var Options = segment.Options{Dictionary: dict.Default()}
