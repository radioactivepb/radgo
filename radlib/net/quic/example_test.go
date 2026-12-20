package quic_test

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"

	"git.radon.win/radon/radgo/radlib/net/quic"
)

// Open a QUIC connection and a bidirectional stream. Most programs use
// net/http3 instead.
func Example() {
	udp, err := net.Dial("udp", "example.org:443")
	if err != nil {
		panic(err)
	}
	ctx := context.Background()
	c, err := quic.Dial(ctx, udp, &tls.Config{ServerName: "example.org", NextProtos: []string{"my-proto"}}, nil)
	if err != nil {
		panic(err)
	}
	defer c.CloseWithError(quic.NoError, "")

	s, err := c.OpenStream(ctx)
	if err != nil {
		panic(err)
	}
	s.Write([]byte("ping"))
	s.Close() // ends our side of the stream
	b, _ := io.ReadAll(s)
	fmt.Println(string(b))
}

// Variable-length integers (RFC 9000 section 16).
func ExampleAppendVarint() {
	b := quic.AppendVarint(nil, 15293)
	v, n, err := quic.ReadVarint(b)
	fmt.Printf("% x %d %d %v\n", b, v, n, err)
	// Output: 7b bd 15293 2 <nil>
}
