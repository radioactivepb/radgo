//go:build unix

package netmon

import (
	"errors"
	"io"
	"syscall"
)

// readEvents calls changed for every message read from f (a netlink or
// routing socket) until the returned function closes it.
func readEvents(f io.ReadCloser, changed func()) func() {
	go func() {
		buf := make([]byte, 16<<10)
		for {
			if _, err := f.Read(buf); err != nil {
				// ENOBUFS: the socket's receive buffer overflowed in a
				// burst of changes and messages were dropped (netlink(7)).
				// Something changed; keep reading.
				if errors.Is(err, syscall.ENOBUFS) {
					changed()
					continue
				}
				return
			}
			changed()
		}
	}()
	return func() { f.Close() }
}
