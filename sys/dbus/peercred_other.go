//go:build !linux

package dbus

import (
	"errors"
	"fmt"
	"net"
)

// peerUID is not implemented outside Linux: the standard library has no
// portable way to read a Unix socket peer's credentials without cgo.
func peerUID(c net.Conn) (int, error) {
	if _, ok := c.(*net.UnixConn); !ok {
		return -1, errPeerNotUnix
	}
	return -1, fmt.Errorf("dbus: peer credentials: %w", errors.ErrUnsupported)
}
