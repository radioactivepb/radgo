package dbus

import (
	"errors"
	"fmt"
)

var errPeerNotUnix = fmt.Errorf("dbus: peer credentials need a Unix socket: %w", errors.ErrUnsupported)

// PeerUID returns the user ID of the process at the other end of the
// connection, as the kernel recorded it when the connection was made
// (SO_PEERCRED): for a bus, the user the bus daemon runs as. Compare it
// with os.Getuid() to make sure a bus named by an environment variable or
// an address file belongs to the current user before trusting it:
//
//	c, err := dbus.DialContext(ctx, network, addr)
//	...
//	if uid, err := c.PeerUID(); err != nil || uid != os.Getuid() {
//		c.Close() // fail closed
//		...
//	}
//
// The answer is about the socket c already uses, so nothing can swap the
// peer between the check and later calls. By the time PeerUID can be
// called the handshake has run: the AUTH EXTERNAL line (which carries the
// caller's uid) and Hello have been sent, and nothing else. Check before
// making any other call. A Client's connection is checked with
// client.Conn().PeerUID().
//
// PeerUID works on Linux. On other systems, and when the connection is
// not a Unix socket, it returns an error wrapping errors.ErrUnsupported;
// after Close it returns an error. On any error the uid is -1; check the
// error, not just the uid, since os.Getuid also returns -1 on Windows.
func (c *Conn) PeerUID() (int, error) { return peerUID(c.conn) }
