//go:build unix

package dlna

import (
	"net"
	"net/netip"
	"syscall"
)

// sendFrom makes c send its multicast through the interface of local: left to
// itself, the system picks one, which may be the one of a virtual machine.
func sendFrom(c *net.UDPConn, local netip.Addr) {
	if rc, err := c.SyscallConn(); err == nil {
		rc.Control(func(fd uintptr) {
			syscall.SetsockoptInet4Addr(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, local.As4())
		})
	}
}
