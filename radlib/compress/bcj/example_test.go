package bcj_test

import (
	"bytes"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/compress/bcj"
)

// A branch filter rewrites relative call targets in machine code as
// absolute ones, so an LZ compressor finds more repeats. Filtering and
// unfiltering give back the original bytes.
func Example() {
	// Two x86 CALL instructions (E8 rel32) to the same function.
	code := []byte{0xE8, 0x10, 0, 0, 0, 0x90, 0x90, 0x90, 0xE8, 0x08, 0, 0, 0, 0x90, 0x90, 0x90}

	var filtered bytes.Buffer
	w, err := bcj.NewWriter(&filtered, bcj.X86, 0)
	if err != nil {
		panic(err)
	}
	w.Write(code)
	w.Close()
	fmt.Printf("% x\n", filtered.Bytes()[:13])

	r, _ := bcj.NewReader(&filtered, bcj.X86, 0)
	back, _ := io.ReadAll(r)
	fmt.Println(bytes.Equal(back, code))
	// Output:
	// e8 15 00 00 00 90 90 90 e8 15 00 00 00
	// true
}
