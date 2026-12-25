//go:build linux

package netmon

import (
	"bufio"
	"context"
	"net"
	"os"
	"strings"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radlib/sys/portal"
)

func openSource(ctx context.Context) (source, error) {
	// A bus that accepts and never answers is given 2 seconds, so that the
	// fallbacks still get their turn.
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	p, err := portal.Open(cctx)
	cancel()
	if err == nil {
		if _, err := p.NetworkStatus(ctx); err == nil {
			return &portalSource{p: p}, nil
		}
		p.Close()
	}
	if bus, err := dbus.SystemClient(); err == nil {
		s := &nmSource{bus: bus}
		if _, err := s.status(ctx); err == nil {
			return s, nil
		}
		bus.Close()
	}
	return &routeSource{}, nil
}

type portalSource struct{ p *portal.Portal }

func (s *portalSource) status(ctx context.Context) (Status, error) {
	ns, err := s.p.NetworkStatus(ctx)
	if err != nil {
		return Status{}, err
	}
	st := Status{Online: ns.Available, Metered: ns.Metered}
	switch ns.Connectivity {
	case 1:
		st.Connectivity = Local
	case 2:
		st.Connectivity = Limited
	case 3:
		st.Connectivity = Portal
	case 4:
		st.Connectivity = Full
	}
	if !ns.Available {
		st.Connectivity = None
	}
	return st, nil
}

func (s *portalSource) watch(changed func()) (func(), error) { return s.p.WatchNetwork(changed) }
func (s *portalSource) close()                               { s.p.Close() }

const (
	nmName  = "org.freedesktop.NetworkManager"
	nmPath  = "/org/freedesktop/NetworkManager"
	nmIface = "org.freedesktop.NetworkManager"
)

type nmSource struct{ bus *dbus.Client }

func (s *nmSource) status(ctx context.Context) (Status, error) {
	props, err := s.bus.GetAllProperties(ctx, nmName, nmPath, nmIface)
	if err != nil {
		return Status{}, err
	}
	state, _ := props["State"].(uint32)
	conn, _ := props["Connectivity"].(uint32)
	metered, _ := props["Metered"].(uint32)
	st := Status{Online: state >= 60, Metered: metered == 1 || metered == 3}
	switch conn {
	case 1:
		st.Connectivity = None
	case 2:
		st.Connectivity = Portal
	case 3:
		st.Connectivity = Limited
	case 4:
		st.Connectivity = Full
	}
	// State (40 connecting, 50 local, 60 site, 70 global) and
	// Connectivity are NetworkManager's separate answers: with only local
	// connections it calls the connectivity "limited", and for a few
	// seconds after a cable comes out it keeps the state while the
	// connectivity is already "none".
	switch {
	case state < 50:
		st.Connectivity = None
	case state == 50:
		st.Connectivity = Local
	case st.Connectivity == None:
		st.Connectivity = Limited
	}
	return st, nil
}

func (s *nmSource) watch(changed func()) (func(), error) {
	return s.bus.Subscribe(context.Background(), dbus.Match{Sender: nmName, Path: nmPath,
		Iface: "org.freedesktop.DBus.Properties", Member: "PropertiesChanged", Arg0: nmIface}, func(*dbus.Message) { changed() })
}

func (s *nmSource) close() { s.bus.Close() }

// routeSource reads the routing table and watches it with netlink.
type routeSource struct{}

// procRoot is /proc, changed by tests.
var procRoot = "/proc"

func (routeSource) status(context.Context) (Status, error) {
	if hasDefaultRoute(procRoot) {
		return Status{Online: true}, nil
	}
	return Status{Connectivity: None}, nil
}

// linkRunning reports whether the interface has a link: the kernel keeps
// the routes of one whose cable is out or whose peer is gone (marked
// "linkdown", which /proc/net/route does not show). Changed by tests.
var linkRunning = func(name string) bool {
	ifc, err := net.InterfaceByName(name)
	return err != nil || ifc.Flags&net.FlagRunning != 0
}

// hasDefaultRoute looks for an IPv4 or IPv6 default route that is up,
// not on the loopback interface and on one that has a link.
func hasDefaultRoute(proc string) bool {
	if f, err := os.Open(proc + "/net/route"); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			// Iface Destination Gateway Flags ...
			fs := strings.Fields(sc.Text())
			if len(fs) > 3 && fs[1] == "00000000" && fs[0] != "lo" {
				var flags uint64
				for _, c := range fs[3] {
					flags = flags<<4 | uint64(hexVal(c))
				}
				if flags&1 != 0 && linkRunning(fs[0]) { // RTF_UP
					return true
				}
			}
		}
	}
	if f, err := os.Open(proc + "/net/ipv6_route"); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			// dest destlen src srclen nexthop metric refcnt use flags iface
			fs := strings.Fields(sc.Text())
			if len(fs) == 10 && fs[0] == strings.Repeat("0", 32) && fs[1] == "00" && fs[9] != "lo" {
				var flags uint64
				for _, c := range fs[8] {
					flags = flags<<4 | uint64(hexVal(c))
				}
				const rtfUp, rtfReject = 0x1, 0x200
				if flags&rtfUp != 0 && flags&rtfReject == 0 && linkRunning(fs[9]) {
					return true
				}
			}
		}
	}
	return false
}

func hexVal(c rune) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return 0
}

func (routeSource) watch(changed func()) (func(), error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC|syscall.SOCK_NONBLOCK, syscall.NETLINK_ROUTE)
	if err != nil {
		return func() {}, nil // no netlink: the monitor still polls
	}
	const (
		rtmgrpLink       = 0x1
		rtmgrpIPv4Ifaddr = 0x10
		rtmgrpIPv4Route  = 0x40
		rtmgrpIPv6Ifaddr = 0x100
		rtmgrpIPv6Route  = 0x400
	)
	groups := uint32(rtmgrpLink | rtmgrpIPv4Ifaddr | rtmgrpIPv4Route | rtmgrpIPv6Ifaddr | rtmgrpIPv6Route)
	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK, Groups: groups}); err != nil {
		syscall.Close(fd)
		return func() {}, nil
	}
	return readEvents(os.NewFile(uintptr(fd), "netlink"), changed), nil
}

func (routeSource) close() {}
