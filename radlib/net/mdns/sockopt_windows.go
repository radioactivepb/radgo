package mdns

import (
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"syscall"
	"unsafe"
)

// Winsock option names (ws2ipdef.h) that package syscall lacks or has only
// for IPv4.
const (
	ipTTL             = 4
	ipMulticastIF     = 9
	ipMulticastTTL    = 10
	ipAddMembership   = 12
	ipv6UnicastHops   = 4
	ipv6MulticastIF   = 9
	ipv6MulticastHops = 10
	ipv6JoinGroup     = 12
)

// reuseControl shares port 5353 with Windows' own mDNS service (the DNS
// Client) and other programs, which set SO_REUSEADDR too.
func reuseControl(network, address string, c syscall.RawConn) error {
	var serr error
	err := c.Control(func(fd uintptr) {
		serr = syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
	})
	if err != nil {
		return err
	}
	return serr
}

// setsockopt sets one option of c.
func setsockopt(c *net.UDPConn, level, name int32, v []byte) error {
	rc, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var serr error
	err = rc.Control(func(fd uintptr) {
		serr = syscall.Setsockopt(syscall.Handle(fd), level, name, (*byte)(unsafe.Pointer(&v[0])), int32(len(v)))
	})
	if err != nil {
		return err
	}
	return serr
}

// ifIndex4 names an interface by its index where Winsock takes an IPv4
// address: 0.x.x.x is an index in network byte order.
func ifIndex4(ifi *net.Interface) []byte {
	return binary.BigEndian.AppendUint32(nil, uint32(ifi.Index))
}

func ifIndex6(ifi *net.Interface) []byte {
	return binary.NativeEndian.AppendUint32(nil, uint32(ifi.Index))
}

func joinGroup(c *net.UDPConn, ifi *net.Interface, group netip.Addr, v6 bool) error {
	if v6 {
		return setsockopt(c, syscall.IPPROTO_IPV6, ipv6JoinGroup, append(group.AsSlice(), ifIndex6(ifi)...))
	}
	return setsockopt(c, syscall.IPPROTO_IP, ipAddMembership, append(group.AsSlice(), ifIndex4(ifi)...))
}

// setMulticastInterface makes c send its multicast through ifi.
func setMulticastInterface(c *net.UDPConn, ifi *net.Interface, v6 bool) error {
	if v6 {
		return setsockopt(c, syscall.IPPROTO_IPV6, ipv6MulticastIF, ifIndex6(ifi))
	}
	return setsockopt(c, syscall.IPPROTO_IP, ipMulticastIF, ifIndex4(ifi))
}

// setHopLimits sets the unicast and multicast TTL (hop limit) of c to
// 255, as RFC 6762 11 asks, so receivers that check it see an on-link
// sender. Errors are ignored: the default works on the link too.
func setHopLimits(c *net.UDPConn, v6 bool) {
	ttl := binary.NativeEndian.AppendUint32(nil, 255)
	if v6 {
		setsockopt(c, syscall.IPPROTO_IPV6, ipv6UnicastHops, ttl)
		setsockopt(c, syscall.IPPROTO_IPV6, ipv6MulticastHops, ttl)
		return
	}
	setsockopt(c, syscall.IPPROTO_IP, ipTTL, ttl)
	setsockopt(c, syscall.IPPROTO_IP, ipMulticastTTL, ttl)
}

// tooLong reports whether a read failed because of a datagram longer than
// the buffer (WSAEMSGSIZE). It must not end the reading: anyone can send one.
func tooLong(err error) bool { return errors.Is(err, syscall.Errno(10040)) }
