package ppmd_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/compress/ppmd"
)

// PPMd variant H (7-Zip's PPMd): the order, memory size and decoded
// size must travel with the data; Encode returns the order and memory
// size as 7-Zip's 5-byte props.
func Example() {
	text := strings.Repeat("prediction by partial matching. ", 40)
	packed, props, err := ppmd.Encode([]byte(text), &ppmd.WriterOptions{Order: 6, MemSize: 16 << 20})
	if err != nil {
		panic(err)
	}
	fmt.Printf("props % x\n", props)

	back, err := ppmd.Decode(packed, 6, 16<<20, int64(len(text)))
	fmt.Println(string(back) == text, err)
	// Output:
	// props 06 00 00 00 01
	// true <nil>
}
