package bcj_test

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radgo/radlib/compress/bcj"
)

// The Delta filter stores each byte as the difference from the byte dist
// positions earlier. For 16-bit samples, dist 2 turns a slow ramp into
// mostly small values.
func ExampleNewDelta() {
	samples := []byte{0x00, 0x10, 0x01, 0x10, 0x02, 0x10, 0x03, 0x10}

	enc, err := bcj.NewDelta(2)
	if err != nil {
		panic(err)
	}
	buf := append([]byte(nil), samples...)
	enc.Encode(buf)
	fmt.Printf("% x\n", buf)

	dec, _ := bcj.NewDelta(2)
	dec.Decode(buf)
	fmt.Println(bytes.Equal(buf, samples))
	// Output:
	// 00 10 01 00 01 00 01 00
	// true
}
