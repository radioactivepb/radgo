package hpack_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/net/hpack"
)

func Example() {
	enc := hpack.NewEncoder()
	var block []byte
	for _, f := range []hpack.HeaderField{
		{Name: ":method", Value: "GET"},
		{Name: ":path", Value: "/index.html"},
		{Name: "user-agent", Value: "radlib"},
	} {
		block = enc.AppendField(block, f, false)
	}
	fmt.Println(len(block))

	dec := hpack.NewDecoder(4096)
	fields, err := dec.Decode(block)
	fmt.Println(fields, err)
	// Output:
	// 10
	// [{:method GET} {:path /index.html} {user-agent radlib}] <nil>
}
