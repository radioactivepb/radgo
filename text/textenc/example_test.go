package textenc_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/text/textenc"
)

// Decoding bytes from the web or a file: a byte order mark wins over the
// fallback encoding.
func Example() {
	s, enc := textenc.Decode([]byte("caf\xe9"), textenc.Windows1252)
	fmt.Println(s, enc)
	s, enc = textenc.Decode([]byte("\xFF\xFEh\x00i\x00"), textenc.Windows1252)
	fmt.Println(s, enc)
	// Output:
	// café windows-1252
	// hi UTF-16LE
}

// Writing a UTF-16 text file with a byte order mark. Encode would give
// UTF-8 here, as the Encoding Standard requires for web content.
func ExampleEncoding_EncodeFile() {
	b, err := textenc.UTF16LE.EncodeFile([]byte{0xFF, 0xFE}, "hi", textenc.Fatal)
	fmt.Printf("% x %v\n", b, err)
	// Output: ff fe 68 00 69 00 <nil>
}
