package hpack_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/net/hpack"
)

// AppendHuffman compresses a string literal with the HPACK Huffman code;
// HuffmanDecode reverses it.
func ExampleAppendHuffman() {
	enc := hpack.AppendHuffman(nil, "www.example.com")
	fmt.Printf("%x %d\n", enc, hpack.HuffmanEncodedLen("www.example.com"))

	s, err := hpack.HuffmanDecode(enc)
	fmt.Println(s, err)
	// Output:
	// f1e3c2e5f23a6ba0ab90f4ff 12
	// www.example.com <nil>
}
