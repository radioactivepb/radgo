package websocket

import (
	"errors"
	"net"
	"testing"
)

// ErrClosed matches net.ErrClosed, keeps its message and identity, and is
// what writes and reads return after the connection is closed locally.
func TestErrClosedMatchesNet(t *testing.T) {
	if !errors.Is(ErrClosed, net.ErrClosed) {
		t.Error("ErrClosed does not match net.ErrClosed")
	}
	if ErrClosed.Error() != "websocket: connection closed" {
		t.Errorf("message %q", ErrClosed)
	}
	if errors.Is(net.ErrClosed, ErrClosed) {
		t.Error("net.ErrClosed matches ErrClosed")
	}

	url := server(t, "", echo, nil)
	c := dialT(t, &Dialer{}, url)
	if err := c.Close(StatusNormal, ""); err != nil {
		t.Fatal(err)
	}
	err := c.WriteMessage(Text, []byte("late"))
	if err != ErrClosed || !errors.Is(err, net.ErrClosed) {
		t.Errorf("write after Close: %v", err)
	}

	c = dialT(t, &Dialer{}, url)
	c.CloseNow()
	if err := c.WriteMessage(Text, []byte("late")); !errors.Is(err, net.ErrClosed) {
		t.Errorf("write after CloseNow: %v", err)
	}
	if _, _, err := c.ReadMessage(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("read after CloseNow: %v", err)
	}
}
