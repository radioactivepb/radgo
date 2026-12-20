package websocket

import (
	"errors"
	"net"
	"testing"
)

// TestErrTooLarge: a message over MaxMessageSize gives the exported
// ErrTooLarge, so callers can branch on it (api-review/radlib.md).
func TestErrTooLarge(t *testing.T) {
	url := server(t, "", nil, func(nc net.Conn) {
		nc.Write(frame(opBinary, true, make([]byte, 2000), 0))
		readCloseCode(nc)
	})
	c := dialT(t, &Dialer{MaxMessageSize: 1000}, url)
	if _, _, err := c.ReadMessage(); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v, want ErrTooLarge", err)
	}
	if ErrTooLarge.Error() != "websocket: message too large" {
		t.Fatal(ErrTooLarge)
	}
}
