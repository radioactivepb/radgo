//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd

package mdns

import (
	"errors"
	"net"
	"net/netip"
	"syscall"
)

func reuseControl(network, address string, c syscall.RawConn) error { return nil }

func joinGroup(c *net.UDPConn, ifi *net.Interface, group netip.Addr, v6 bool) error {
	return errors.New("mdns: multicast membership not supported on this platform")
}

func setMulticastInterface(c *net.UDPConn, ifi *net.Interface, v6 bool) error { return nil }

func setHopLimits(c *net.UDPConn, v6 bool) {}
