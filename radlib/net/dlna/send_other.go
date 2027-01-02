//go:build !unix && !windows

package dlna

import (
	"net"
	"net/netip"
)

func sendFrom(*net.UDPConn, netip.Addr) {}
