package websocket_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/net/websocket"
)

// AcceptKey computes the Sec-WebSocket-Accept value that a server returns
// for a client's Sec-WebSocket-Key. This is the example from RFC 6455.
func ExampleAcceptKey() {
	fmt.Println(websocket.AcceptKey("dGhlIHNhbXBsZSBub25jZQ=="))
	// Output: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=
}
