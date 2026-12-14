//go:build linux

package dbus

import (
	"fmt"
	"net"
	"syscall"
)

// peerUID reads SO_PEERCRED from c, which must be a Unix socket.
func peerUID(c net.Conn) (int, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return -1, ErrNotUnixSocket
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return -1, fmt.Errorf("dbus: peer credentials: %w", err)
	}
	var cred *syscall.Ucred
	var serr error
	if err := raw.Control(func(fd uintptr) {
		cred, serr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return -1, fmt.Errorf("dbus: peer credentials: %w", err)
	}
	if serr != nil {
		return -1, fmt.Errorf("dbus: peer credentials: %w", serr)
	}
	return int(cred.Uid), nil
}
