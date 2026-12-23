//go:build !unix

package x11

import "errors"

func (c *Conn) sendFD(op, data byte, body []byte, fd int) (uint64, error) {
	return 0, errors.New("x11: file descriptors are not supported on this platform")
}
