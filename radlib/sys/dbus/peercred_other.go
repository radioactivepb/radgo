//go:build !linux

package dbus

import "net"

// peerUID is not implemented outside Linux: the standard library has no
// portable way to read a Unix socket peer's credentials without cgo.
func peerUID(c net.Conn) (int, error) {
	if _, ok := c.(*net.UnixConn); !ok {
		return -1, ErrNotUnixSocket
	}
	return -1, errPeerCredUnsupported
}
