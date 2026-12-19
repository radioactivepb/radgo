package mdns

import (
	"context"
	"errors"
	"net"
	"net/netip"
)

// Options configures a Responder made by NewResponderWith, Browse and
// ResolveService. The zero value (or nil) uses IPv4 and IPv6 on every
// interface that is up and multicast-capable.
type Options struct {
	// Interfaces limits multicast to these interfaces: the sockets join
	// the mDNS group only on them, and when there is exactly one, the
	// package also sends its multicast through it. With several, sent
	// multicast leaves through the interface the operating system picks
	// for the group. Nil means every interface that is up and
	// multicast-capable.
	Interfaces []net.Interface

	// Network is "udp4" for IPv4 only, "udp6" for IPv6 only, or "" for
	// both.
	Network string

	// PacketConn, when set, is used for all sending and receiving instead
	// of sockets on port 5353, and Interfaces is ignored. Multicast is
	// written to it with WriteTo(GroupIPv4) (or GroupIPv6 when Network is
	// "udp6"), and replies come from ReadFrom, whose addresses must be
	// *net.UDPAddr. The package closes it when the Responder is closed or
	// the Browse or ResolveService call ends. Use it for tests or a custom
	// transport. A Responder on it sends unicast replies only to
	// loopback and link-local sources, and to the subnet of the conn's
	// local address when that is one of the host's addresses; other QU
	// queries are answered by multicast, other legacy queries dropped.
	PacketConn net.PacketConn
}

// conn is one socket and the multicast group it sends to.
type conn struct {
	pc net.PacketConn
	v6 bool
}

func (c conn) sendGroup(b []byte) {
	c.pc.WriteTo(b, net.UDPAddrFromAddrPort(group(c.v6)))
}

func (c conn) sendTo(b []byte, to netip.AddrPort) {
	c.pc.WriteTo(b, net.UDPAddrFromAddrPort(to))
}

// read reads one datagram.
func (c conn) read(buf []byte) (int, netip.AddrPort, error) {
	n, from, err := c.pc.ReadFrom(buf)
	if err != nil {
		return 0, netip.AddrPort{}, err
	}
	var ap netip.AddrPort
	if ua, ok := from.(*net.UDPAddr); ok {
		ap = ua.AddrPort()
	}
	return n, ap, nil
}

func group(v6 bool) netip.AddrPort {
	if v6 {
		return GroupIPv6
	}
	return GroupIPv4
}

var errNetwork = errors.New(`mdns: Options.Network must be "", "udp4" or "udp6"`)

// openConns opens the multicast sockets that opt asks for. It fails only
// when none works.
func openConns(opt *Options) ([]conn, error) {
	if opt == nil {
		opt = &Options{}
	}
	var families []bool
	switch opt.Network {
	case "":
		families = []bool{false, true}
	case "udp4":
		families = []bool{false}
	case "udp6":
		families = []bool{true}
	default:
		return nil, errNetwork
	}
	if opt.PacketConn != nil {
		return []conn{{pc: opt.PacketConn, v6: opt.Network == "udp6"}}, nil
	}
	var conns []conn
	var firstErr error
	for _, v6 := range families {
		c, err := listenMulticast(v6, opt.Interfaces)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		conns = append(conns, conn{pc: c, v6: v6})
	}
	if len(conns) == 0 {
		return nil, firstErr
	}
	return conns, nil
}

func closeConns(conns []conn) {
	for _, c := range conns {
		c.pc.Close()
	}
}

// listenMulticast joins the mDNS group on ifs (nil: every multicast-capable
// interface) and returns the socket.
func listenMulticast(v6 bool, ifs []net.Interface) (*net.UDPConn, error) {
	network, grp := "udp4", GroupIPv4
	if v6 {
		network, grp = "udp6", GroupIPv6
	}
	lc := net.ListenConfig{Control: reuseControl}
	pc, err := lc.ListenPacket(context.Background(), network, net.JoinHostPort(anyAddr(v6), "5353"))
	if err != nil {
		return nil, err
	}
	c := pc.(*net.UDPConn)
	if ifs == nil {
		ifs, _ = net.Interfaces()
	}
	joined := 0
	var last *net.Interface
	for i := range ifs {
		ifi := &ifs[i]
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 {
			continue
		}
		if joinGroup(c, ifi, grp.Addr(), v6) == nil {
			joined++
			last = ifi
		}
	}
	if joined == 0 {
		c.Close()
		return nil, errors.New("mdns: could not join the multicast group on any interface")
	}
	if len(ifs) == 1 {
		setMulticastInterface(c, last, v6)
	}
	setHopLimits(c, v6)
	return c, nil
}

func anyAddr(v6 bool) string {
	if v6 {
		return "::"
	}
	return "0.0.0.0"
}

// interfaceAddrs returns the unicast addresses of ifs (nil: every
// interface that is up), loopback left out.
func interfaceAddrs(ifs []net.Interface) []netip.Addr {
	if ifs == nil {
		ifs, _ = net.Interfaces()
	}
	var out []netip.Addr
	for i := range ifs {
		if ifs[i].Flags&net.FlagUp == 0 || ifs[i].Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifs[i].Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			if ip, ok := netip.AddrFromSlice(ipn.IP); ok && !ip.IsLoopback() && len(out) < maxAddrs {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out
}
