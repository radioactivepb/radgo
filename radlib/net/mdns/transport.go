package mdns

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
)

// Options configures NewResponder, Resolve, Browse and ResolveService. The zero value (or nil) uses IPv4 and IPv6 on every
// interface that is up and multicast-capable.
type Options struct {
	// Interfaces limits multicast to these interfaces: the sockets join
	// the mDNS group only on them, and multicast is sent through each of
	// them. Nil means every interface that is up and multicast-capable.
	Interfaces []net.Interface

	// Network is "udp4" for IPv4 only, "udp6" for IPv6 only, or "" for
	// both. On Windows, one of the first two also makes Browse and
	// ResolveService use sockets instead of the system's mDNS service.
	Network string

	// PacketConn, when set, is used for all sending and receiving instead
	// of sockets on port 5353, and Interfaces is ignored. Multicast is
	// written to it with WriteTo(GroupIPv4) (or GroupIPv6 when Network is
	// "udp6"), and replies come from ReadFrom, whose addresses must be
	// *net.UDPAddr. The package closes it when the Responder is closed or
	// the Resolve, Browse or ResolveService call ends. Use it for tests or a custom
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
	// out sends multicast through each interface; nil for an
	// Options.PacketConn, which decides that itself.
	out *fanout
}

func (c conn) sendGroup(b []byte) {
	if c.out != nil {
		c.out.send(b, c.v6)
		return
	}
	c.pc.WriteTo(b, net.UDPAddrFromAddrPort(group(c.v6)))
}

// fanout sends multicast through each of several interfaces: left to
// itself, the system picks one, which may be the one of a virtual machine.
type fanout struct {
	mu  sync.Mutex // the interface is an option of the socket
	c   *net.UDPConn
	ifs []*net.Interface
}

func (f *fanout) send(b []byte, v6 bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	to := group(v6)
	sent := false
	for _, ifi := range f.ifs {
		if setMulticastInterface(f.c, ifi, v6) != nil {
			continue // gone since
		}
		if _, err := f.c.WriteToUDPAddrPort(b, to); err == nil {
			sent = true
		}
	}
	if !sent {
		// Let the system choose, as for a new socket.
		setMulticastInterface(f.c, &net.Interface{}, v6)
		f.c.WriteToUDPAddrPort(b, to)
	}
}

func (c conn) sendTo(b []byte, to netip.AddrPort) {
	c.pc.WriteTo(b, net.UDPAddrFromAddrPort(to))
}

// read reads one datagram. One that is longer than buf is no mDNS message.
func (c conn) read(buf []byte) (int, netip.AddrPort, error) {
	n, from, err := c.pc.ReadFrom(buf)
	for err != nil && tooLong(err) {
		n, from, err = c.pc.ReadFrom(buf)
	}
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

// families returns the address families that o.Network names, true for IPv6.
func (o *Options) families() ([]bool, error) {
	switch o.Network {
	case "":
		return []bool{false, true}, nil
	case "udp4":
		return []bool{false}, nil
	case "udp6":
		return []bool{true}, nil
	}
	return nil, errNetwork
}

// askConns opens the sockets that Resolve asks from: any free port, so that
// the answers come back to it alone. It fails only when none works.
func askConns(opt *Options) ([]conn, error) {
	if opt == nil {
		opt = &Options{}
	}
	families, err := opt.families()
	if err != nil {
		return nil, err
	}
	if opt.PacketConn != nil {
		return []conn{{pc: opt.PacketConn, v6: opt.Network == "udp6"}}, nil
	}
	ifs := multicastInterfaces(opt.Interfaces)
	var conns []conn
	for _, v6 := range families {
		network := "udp4"
		if v6 {
			network = "udp6"
		}
		c, err := net.ListenUDP(network, nil)
		if err != nil {
			continue
		}
		conns = append(conns, conn{pc: c, v6: v6, out: &fanout{c: c, ifs: ifs}})
	}
	if len(conns) == 0 {
		return nil, errors.New("mdns: no usable socket")
	}
	return conns, nil
}

// openConns opens the multicast sockets that opt asks for. It fails only
// when none works.
func openConns(opt *Options) ([]conn, error) {
	if opt == nil {
		opt = &Options{}
	}
	families, err := opt.families()
	if err != nil {
		return nil, err
	}
	if opt.PacketConn != nil {
		return []conn{{pc: opt.PacketConn, v6: opt.Network == "udp6"}}, nil
	}
	var conns []conn
	var firstErr error
	for _, v6 := range families {
		out, err := listenMulticast(v6, opt.Interfaces)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		conns = append(conns, conn{pc: out.c, v6: v6, out: out})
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
// interface) and returns the socket with the interfaces that joined.
func listenMulticast(v6 bool, ifs []net.Interface) (*fanout, error) {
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
	out := &fanout{c: c}
	for _, ifi := range multicastInterfaces(ifs) {
		if joinGroup(c, ifi, grp.Addr(), v6) == nil {
			out.ifs = append(out.ifs, ifi)
		}
	}
	if len(out.ifs) == 0 {
		c.Close()
		return nil, errors.New("mdns: could not join the multicast group on any interface")
	}
	setHopLimits(c, v6)
	return out, nil
}

// multicastInterfaces returns those of ifs (nil: every interface) that are
// up and multicast-capable.
func multicastInterfaces(ifs []net.Interface) []*net.Interface {
	if ifs == nil {
		ifs, _ = net.Interfaces()
	}
	var out []*net.Interface
	for i := range ifs {
		if ifs[i].Flags&net.FlagUp != 0 && ifs[i].Flags&net.FlagMulticast != 0 {
			out = append(out, &ifs[i])
		}
	}
	return out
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
