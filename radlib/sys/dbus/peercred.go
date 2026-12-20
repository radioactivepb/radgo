package dbus

import (
	"errors"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// ErrNotUnixSocket is returned by Conn.PeerUID, on every system, when the
// connection is not a Unix socket (for example a tcp: bus address). It
// does not match errors.ErrUnsupported: such a peer can be anyone, so a
// caller that lets errors.ErrUnsupported through (to keep working on
// systems without peer credentials) still refuses it.
var ErrNotUnixSocket = errors.New("dbus: peer credentials need a Unix socket")

// errPeerCredUnsupported is PeerUID's error on a Unix socket outside Linux.
var errPeerCredUnsupported = errs.Unsupported("dbus: peer credentials are not supported on this system")

// PeerUID returns the user ID of the process at the other end of the
// connection, as the kernel recorded it when the connection was made
// (SO_PEERCRED): for a bus, the user the bus daemon runs as. Compare it
// with os.Getuid() (not with a constant: on 32-bit systems both wrap uids
// of 2^31 and above the same way) to make sure a bus named by an
// environment variable or an address file belongs to the current user
// before trusting it.
//
// Check the raw connection before making a Client from it, and close it on
// any doubt (fail closed):
//
//	c, err := dbus.DialContext(ctx, network, addr)
//	if err != nil {
//		return err
//	}
//	if uid, err := c.PeerUID(); err != nil || uid != os.Getuid() {
//		c.Close()
//		return errForeignBus
//	}
//	bus := dbus.NewClient(c) // only now
//
// The answer is about the socket c already uses, so nothing can swap the
// peer between the check and later calls. By the time PeerUID can be
// called the handshake has run: the AUTH EXTERNAL line (which carries the
// caller's uid) and Hello have been sent, and nothing else. Check before
// NewClient, which starts answering the peer's Ping, GetMachineId and
// Introspect calls at once, and before any other call. client.Conn().PeerUID()
// also works on an existing Client, but only after that window.
// SessionClient and SystemClient dial addresses from the environment and
// a fixed system path, which the process already trusts.
//
// Errors (on any error the uid is -1; check the error, not just the uid,
// since os.Getuid also returns -1 on Windows):
//   - ErrNotUnixSocket: the connection is not a Unix socket, on any system.
//   - an error matching errors.ErrUnsupported: a Unix socket on a system
//     other than Linux, where peer credentials cannot be read.
//   - an error matching net.ErrClosed: the connection was closed.
//   - any other error from the getsockopt call, prefixed "dbus: peer credentials:".
//
// A caller that tolerates errors.ErrUnsupported (to keep working outside
// Linux) still refuses ErrNotUnixSocket and every other error.
func (c *Conn) PeerUID() (int, error) { return peerUID(c.conn) }
