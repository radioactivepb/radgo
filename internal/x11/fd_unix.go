//go:build unix

package x11

import (
	"errors"
	"fmt"
	"syscall"
)

// sendFD sends a request that carries a file descriptor.
func (c *Conn) sendFD(op, data byte, body []byte, fd int) (uint64, error) {
	if c.uc == nil {
		return 0, errors.New("x11: file descriptors need a unix socket")
	}
	if err := c.Flush(); err != nil {
		return 0, err
	}
	req, ok := frame(op, data, body, c.maxUnits, c.big)
	if !ok {
		return 0, errors.New("x11: request too long")
	}
	if _, _, err := c.uc.WriteMsgUnix(req, syscall.UnixRights(fd), nil); err != nil {
		return 0, c.fail(fmt.Errorf("x11: write: %w", err))
	}
	c.seq++
	return c.seq, nil
}
