//go:build !unix

package dbus

import (
	"errors"
	"net"
	"os"
)

type fdQueue struct{}

func (*fdQueue) take(int) []*os.File { return nil }
func (*fdQueue) closeAll()           {}

func newFDReader(c net.Conn, _ *fdQueue) interface{ Read([]byte) (int, error) } { return c }

func canPassFDs(net.Conn) bool { return false }

func writeWithFDs(net.Conn, []byte, []int) error {
	return errors.New("d-bus: file descriptors need a Unix socket")
}
