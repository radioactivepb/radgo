// Package netmon tells a program whether the network is up, whether the
// connection is metered (a phone hotspot, a capped plan), and when that
// changes, so it can pause syncing offline, avoid large downloads on
// metered links, and reconnect as soon as the network returns.
//
//	m, err := netmon.New(ctx)
//	st := m.Status()
//	if !st.Online { showOfflineBanner() }
//	for st := range m.Changes() {
//		if st.Online { reconnect() }
//	}
//
// On Linux the state comes from the XDG desktop portal's NetworkMonitor
// or NetworkManager, which also know about captive portals and metered
// connections; where NetworkManager runs beside another program that
// sets up the network, they report what NetworkManager makes of it, as
// GNOME's programs see it too. Without them it comes from the routing
// table (a default route on an interface with a link), watched through a
// netlink socket. On macOS and the BSDs it comes from the interfaces'
// addresses, watched through a routing socket. On Windows it comes from
// the Network List Manager (connectivity, and the connection's cost for
// Metered), checked again whenever an IP interface changes
// (NotifyIpInterfaceChange) and every 30 seconds, which catches cost
// changes; without the Network List Manager, from the interfaces every 30
// seconds. Windows reports a local network with no internet as Local and
// online, and never reports Portal.
//
// # Status
//
// Experimental: the Linux backend was tried against NetworkManager 1.46.0
// and xdg-desktop-portal 1.18.4 on virtual Ethernet links in a network
// namespace (connect and disconnect, captive portal, limited, metered,
// cable out), and its routing-table fallback on the same links; not on
// Wi-Fi, a phone hotspot, a VPN or IPv6. The macOS and BSD routing-socket
// backend reported an online Mac and got the kernel's routing messages
// (macOS 27, before 0.7.0); going offline has not been tried there, and
// nothing has run on a BSD. The Windows backend is new in 0.3; its tests
// run on GitHub's Windows machines, and going offline and back was tried
// by hand on Windows 11.
package netmon

import (
	"context"
	"net"
	"sync"
	"time"
)

// Connectivity is how far the network reaches.
type Connectivity int

const (
	// Unknown: the source can't tell beyond Online.
	Unknown Connectivity = iota
	// None: no network.
	None
	// Local: a network without a route to the internet.
	Local
	// Limited: some hosts are reachable, the internet isn't.
	Limited
	// Portal: a captive portal (hotel or airport sign-in) is in the way.
	Portal
	// Full: the internet is reachable.
	Full
)

// String returns the Connectivity as readable text.
func (c Connectivity) String() string {
	return [...]string{"unknown", "none", "local", "limited", "portal", "full"}[c]
}

// Status is the network's state.
type Status struct {
	// Online is true when there is a usable route off the machine.
	Online       bool
	Connectivity Connectivity
	// Metered is true when the connection is (or is guessed to be)
	// billed by use.
	Metered bool
}

// source is a way of learning the network's state.
type source interface {
	status(ctx context.Context) (Status, error)
	// watch calls changed (without arguments) when the state may have
	// changed, until stop is called.
	watch(changed func()) (stop func(), err error)
	close()
}

// Monitor watches the network.
type Monitor struct {
	src     source
	mu      sync.Mutex
	cur     Status
	changes chan Status
	kick    chan struct{}
	stop    func()
	done    chan struct{}
	once    sync.Once
}

// New starts watching. ctx bounds only the setup.
func New(ctx context.Context) (*Monitor, error) {
	src, err := openSource(ctx)
	if err != nil {
		return nil, err
	}
	m := &Monitor{src: src, changes: make(chan Status, 8), kick: make(chan struct{}, 1), done: make(chan struct{})}
	m.cur, _ = src.status(ctx)
	m.stop, err = src.watch(func() {
		select {
		case m.kick <- struct{}{}:
		default:
		}
	})
	if err != nil {
		src.close()
		return nil, err
	}
	go m.loop()
	return m, nil
}

func (m *Monitor) loop() {
	defer close(m.changes)
	// Re-check now and then too: some changes (a captive portal signed
	// into) produce no event from the routing sources.
	poll := time.NewTicker(30 * time.Second)
	defer poll.Stop()
	for {
		select {
		case <-m.done:
			return
		case <-m.kick:
			// Changes come in bursts; let them settle.
			select {
			case <-time.After(250 * time.Millisecond):
			case <-m.done:
				return
			}
		case <-poll.C:
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		st, err := m.src.status(ctx)
		cancel()
		if err != nil {
			continue
		}
		m.mu.Lock()
		changed := st != m.cur
		m.cur = st
		m.mu.Unlock()
		if changed {
			select {
			case m.changes <- st:
			default:
				// The program isn't reading; drop the oldest.
				select {
				case <-m.changes:
				default:
				}
				m.changes <- st
			}
		}
	}
}

// Status returns the latest state.
func (m *Monitor) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cur
}

// Changes delivers each new state. It is closed by Close.
func (m *Monitor) Changes() <-chan Status { return m.changes }

// Close stops watching.
func (m *Monitor) Close() error {
	m.once.Do(func() {
		close(m.done)
		m.stop()
		m.src.close()
	})
	return nil
}

// Check returns the network's state once.
func Check(ctx context.Context) (Status, error) {
	src, err := openSource(ctx)
	if err != nil {
		return Status{}, err
	}
	st, err := src.status(ctx)
	if ctx.Err() != nil {
		// A status call that ctx gave up on may still run, and close
		// waits for it: do not make the caller wait too.
		go src.close()
	} else {
		src.close()
	}
	return st, err
}

// ifaceStatus guesses from the interfaces: online when an interface
// that is up, not loopback, has a global unicast address.
func ifaceStatus() Status {
	ifs, err := net.Interfaces()
	if err != nil {
		return Status{}
	}
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.IsGlobalUnicast() {
				return Status{Online: true}
			}
		}
	}
	return Status{Connectivity: None}
}
