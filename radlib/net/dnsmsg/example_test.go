package dnsmsg_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/net/dnsmsg"
)

// Query builds a wire-format question; Parse reads the answer (from DoH,
// see net/doh, or any transport).
func Example() {
	q, err := dnsmsg.Query(0, "example.com", dnsmsg.TypeA)
	if err != nil {
		panic(err)
	}
	fmt.Printf("% x\n", q[12:])

	// A response with one A record, as a server would send it.
	resp := append([]byte{0, 0, 0x81, 0x80, 0, 1, 0, 1, 0, 0, 0, 0}, q[12:]...)
	resp = append(resp, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0x0e, 0x10, 0, 4, 93, 184, 215, 14)
	m, err := dnsmsg.Parse(resp)
	if err != nil {
		panic(err)
	}
	fmt.Println(m.Question, m.Answers[0].TTL, m.Addresses("example.com"))
	// Output:
	// 07 65 78 61 6d 70 6c 65 03 63 6f 6d 00 00 01 00 01
	// example.com 3600 [93.184.215.14]
}
