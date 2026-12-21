//go:build unix

package x11

import (
	"errors"
	"fmt"
	"io"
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
	if err := c.syncMark(); err != nil {
		return 0, err
	}
	n, _, err := c.uc.WriteMsgUnix(req, syscall.UnixRights(fd), nil)
	if err == nil && n < len(req) {
		// A stream socket may take part of the request; the descriptor
		// went with the first byte, so the rest goes as plain data.
		if n == 0 {
			err = io.ErrShortWrite
		} else {
			_, err = c.uc.Write(req[n:])
		}
	}
	if err != nil {
		// Part of a request may be on the wire: the stream is no longer
		// in step with the server, so the connection is done.
		return 0, c.fail(fmt.Errorf("x11: write: %w", err))
	}
	c.seq++
	return c.seq, nil
}
