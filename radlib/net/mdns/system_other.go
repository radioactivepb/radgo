//go:build !windows

package mdns

import "net"

func openSystem(ifs []net.Interface, service string, out chan<- *message) system { return nil }
