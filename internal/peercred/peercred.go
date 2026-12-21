// Package peercred reads the user id of the process at the other end of
// a local (unix) socket, so a client can refuse a server run by another
// user before it sends anything secret: an X authorization cookie, or
// the keys typed into a text field.
//
//	uid, err := peercred.UID(conn) // conn is a *net.UnixConn
//	if err != nil || uid != uint32(os.Getuid()) {
//		conn.Close()
//	}
//
// Only Linux (SO_PEERCRED) is supported. Elsewhere UID returns an error
// wrapping errors.ErrUnsupported.
package peercred

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// ErrNotUser is returned (wrapped) by Check when the peer runs as
// another user.
var ErrNotUser = errors.New("peercred: peer runs as another user")

// UID returns the effective user id of the peer of c, as the kernel
// recorded it when the connection was made.
func UID(c syscall.Conn) (uint32, error) {
	rc, err := c.SyscallConn()
	if err != nil {
		return 0, fmt.Errorf("peercred: %w", err)
	}
	return uid(rc)
}

// Check returns nil when the peer of c runs as this process's user, or
// as root when allowRoot is set. Any other peer, or a peer whose user
// can't be read, gives an error: callers fail closed.
func Check(c syscall.Conn, allowRoot bool) error {
	return check(UID, c, allowRoot)
}

func check(read func(syscall.Conn) (uint32, error), c syscall.Conn, allowRoot bool) error {
	u, err := read(c)
	if err != nil {
		return err
	}
	self := uint32(os.Getuid())
	if u == self || allowRoot && u == 0 {
		return nil
	}
	return fmt.Errorf("%w: uid %d, this process runs as uid %d", ErrNotUser, u, self)
}
