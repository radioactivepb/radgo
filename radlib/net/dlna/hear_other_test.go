//go:build !windows

package dlna

import "net"

func hearOwn(*net.UDPConn) {}
