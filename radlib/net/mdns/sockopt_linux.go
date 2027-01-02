package mdns

import (
	"net"
	"net/netip"
	"syscall"
)

func reuseControl(network, address string, c syscall.RawConn) error {
	var serr error
	err := c.Control(func(fd uintptr) {
		serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
		if serr == nil {
			// SO_REUSEPORT (15) lets other mDNS stacks bind 5353 too.
			syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, 15, 1)
		}
	})
	if err != nil {
		return err
	}
	return serr
}

func joinGroup(c *net.UDPConn, ifi *net.Interface, group netip.Addr, v6 bool) error {
	rc, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var serr error
	err = rc.Control(func(fd uintptr) {
		if v6 {
			mreq := &syscall.IPv6Mreq{Multiaddr: group.As16(), Interface: uint32(ifi.Index)}
			serr = syscall.SetsockoptIPv6Mreq(int(fd), syscall.IPPROTO_IPV6, syscall.IPV6_JOIN_GROUP, mreq)
			return
		}
		mreq := &syscall.IPMreqn{Multiaddr: group.As4(), Ifindex: int32(ifi.Index)}
		serr = syscall.SetsockoptIPMreqn(int(fd), syscall.IPPROTO_IP, syscall.IP_ADD_MEMBERSHIP, mreq)
	})
	if err != nil {
		return err
	}
	return serr
}

// setMulticastInterface makes c send its multicast through ifi.
func setMulticastInterface(c *net.UDPConn, ifi *net.Interface, v6 bool) error {
	rc, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var serr error
	err = rc.Control(func(fd uintptr) {
		if v6 {
			serr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IPV6, syscall.IPV6_MULTICAST_IF, ifi.Index)
			return
		}
		serr = syscall.SetsockoptIPMreqn(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, &syscall.IPMreqn{Ifindex: int32(ifi.Index)})
	})
	if err != nil {
		return err
	}
	return serr
}

// setHopLimits sets the unicast and multicast TTL (hop limit) of c to
// 255, as RFC 6762 11 asks, so receivers that check it see an on-link
// sender. Errors are ignored: the default works on the link too.
func setHopLimits(c *net.UDPConn, v6 bool) {
	rc, err := c.SyscallConn()
	if err != nil {
		return
	}
	rc.Control(func(fd uintptr) {
		if v6 {
			syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IPV6, syscall.IPV6_UNICAST_HOPS, 255)
			syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IPV6, syscall.IPV6_MULTICAST_HOPS, 255)
			return
		}
		syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_TTL, 255)
		syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_TTL, 255)
	})
}

// tooLong reports whether a read failed because of a datagram longer than
// the buffer: here such reads succeed.
func tooLong(err error) bool { return false }
