package textenc_test

import (
	"encoding/xml"
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/textenc"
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

// Streaming fatal decoding: Err tells malformed input from the end of
// the input.
func ExampleDecoder_Err() {
	d := textenc.UTF8.NewDecoder()
	d.Fatal = true
	var out []byte
	for _, chunk := range []string{"caf\xc3", "\xa9 ok", " \xff bad"} {
		out = d.Decode(out, []byte(chunk), false)
		if err := d.Err(); err != nil {
			fmt.Printf("%q: %v\n", out, err)
			return
		}
	}
	// Output: "café ok ": textenc: malformed input
}

// Reading XML in a legacy encoding: CharsetReader fits
// encoding/xml.Decoder.CharsetReader.
func ExampleCharsetReader() {
	doc := "<?xml version=\"1.0\" encoding=\"windows-1252\"?><title>caf\xe9 \x80</title>"
	dec := xml.NewDecoder(strings.NewReader(doc))
	dec.CharsetReader = textenc.CharsetReader
	var title string
	if err := dec.Decode(&title); err != nil {
		fmt.Println(err)
	}
	fmt.Println(title)
	// Output: café €
}
