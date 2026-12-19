package mdns

import (
	"net"
	"net/netip"
	"sync"
	"time"
)

// linkPrefixer is implemented by an Options.PacketConn that knows the
// prefixes of its link (the package's tests).
type linkPrefixer interface {
	linkPrefixes() []netip.Prefix
}

// linkRefresh is how long the interface prefixes are cached: a flood of
// queries must not turn into a flood of interface look-ups.
const linkRefresh = 5 * time.Second

// linkCheck decides whether a query's source is on a local link, which
// a unicast reply needs (RFC 6762 11): a loopback or link-local address,
// or one inside a prefix of the responder's interfaces. The datagram's
// receiving interface is not known (the sockets read no per-packet
// information), so any of the responder's interfaces counts.
type linkCheck struct {
	// prefixes returns the link prefixes; nil means none is known.
	prefixes func() []netip.Prefix

	mu     sync.Mutex
	cached []netip.Prefix
	at     time.Time
}

// newLinkCheck returns the check for a responder on ifs (nil: every
// interface), or on pc when the caller gave Options.PacketConn: then
// the prefix of pc's local address, when it is one of the host's
// addresses, is the only one.
func newLinkCheck(ifs []net.Interface, pc net.PacketConn) *linkCheck {
	if pc == nil {
		return &linkCheck{prefixes: func() []netip.Prefix { return interfacePrefixes(ifs) }}
	}
	if lp, ok := pc.(linkPrefixer); ok {
		return &linkCheck{prefixes: lp.linkPrefixes}
	}
	var local netip.Addr
	if ua, ok := pc.LocalAddr().(*net.UDPAddr); ok {
		local = ua.AddrPort().Addr().Unmap().WithZone("")
	}
	return &linkCheck{prefixes: func() []netip.Prefix {
		if !local.IsValid() || local.IsUnspecified() {
			return nil
		}
		for _, p := range interfacePrefixes(nil) {
			if p.Addr() == local {
				return []netip.Prefix{p}
			}
		}
		return nil
	}}
}

// onLink reports whether a may get a unicast reply.
func (l *linkCheck) onLink(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	if !a.IsValid() {
		return false
	}
	if a.IsLoopback() || a.IsLinkLocalUnicast() {
		return true
	}
	l.mu.Lock()
	if l.at.IsZero() || time.Since(l.at) > linkRefresh {
		l.cached, l.at = l.prefixes(), time.Now()
	}
	ps := l.cached
	l.mu.Unlock()
	for _, p := range ps {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// interfacePrefixes returns the address prefixes of ifs (nil: every
// interface) that are up, read afresh.
func interfacePrefixes(ifs []net.Interface) []netip.Prefix {
	if ifs == nil {
		ifs, _ = net.Interfaces()
	}
	var out []netip.Prefix
	for i := range ifs {
		ifi, err := net.InterfaceByIndex(ifs[i].Index)
		if err != nil || ifi.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := ifi.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipn.IP)
			if !ok {
				continue
			}
			ones, _ := ipn.Mask.Size()
			ip = ip.Unmap()
			if ip.Is4() && ones > 32 {
				ones -= 96
			}
			if p, err := ip.Prefix(ones); err == nil {
				out = append(out, netip.PrefixFrom(ip, p.Bits()))
			}
		}
	}
	return out
}
