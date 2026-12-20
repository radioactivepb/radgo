package ppmd_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/compress/ppmd"
)

// PPMd variant I is the method of ZIP entries (method 98). EncodeI and
// DecodeI take the same order, memory size and restore method on both
// sides.
func ExampleEncodeI() {
	text := strings.Repeat("zip method 98 ", 50)
	opt := &ppmd.WriterIOptions{Order: 6, MemSize: 1 << 20, Restore: ppmd.RestoreCutOff}
	packed, err := ppmd.EncodeI([]byte(text), opt)
	if err != nil {
		panic(err)
	}

	back, err := ppmd.DecodeI(packed, 6, 1<<20, ppmd.RestoreCutOff, int64(len(text)))
	fmt.Println(string(back) == text, err)
	// Output: true <nil>
}
