package dlna

import (
	"net"
	"syscall"
)

// hearOwn lets c receive what this computer sends to the group.
// net.ListenMulticastUDP turns IP_MULTICAST_LOOP off, which elsewhere is about
// what a socket sends and on Windows about what it receives.
func hearOwn(c *net.UDPConn) {
	const ipMulticastLoop = 11
	if rc, err := c.SyscallConn(); err == nil {
		rc.Control(func(fd uintptr) {
			syscall.SetsockoptInt(syscall.Handle(fd), syscall.IPPROTO_IP, ipMulticastLoop, 1)
		})
	}
}
