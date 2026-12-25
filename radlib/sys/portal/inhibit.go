//go:build unix

package portal

import (
	"context"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// InhibitFlags says what Inhibit keeps from happening: a combination of
// the Inhibit constants, joined with |.
type InhibitFlags uint32

// Inhibit flags: what to keep from happening.
const (
	InhibitLogout     InhibitFlags = 1
	InhibitUserSwitch InhibitFlags = 2
	InhibitSuspend    InhibitFlags = 4
	InhibitIdle       InhibitFlags = 8 // the session going idle: screen blanking, locking
)

// Inhibit keeps the session from logging out, switching user,
// suspending or going idle (a combination of the Inhibit flags) until
// release is called. reason is shown to the user.
func (p *Portal) Inhibit(ctx context.Context, parent string, flags InhibitFlags, reason string) (release func(), err error) {
	token := p.newToken()
	handle := p.prefix + token
	opts := map[string]any{"handle_token": token}
	if reason != "" {
		opts["reason"] = reason
	}
	v, err := p.call1(ctx, busName, objPath, "org.freedesktop.portal.Inhibit", "Inhibit", "sua{sv}", parent, uint32(flags), opts)
	if err != nil {
		if ctx.Err() != nil {
			// The inhibition may exist already; end it.
			p.bus.CallNoReply(busName, handle, ifRequest, "Close", "")
		}
		return nil, err
	}
	if got, _ := v.(string); got != "" {
		handle = got
	}
	// The inhibition lasts as long as the request object.
	return func() { p.bus.CallNoReply(busName, handle, ifRequest, "Close", "") }, nil
}

const ifPowerProfile = "org.freedesktop.portal.PowerProfileMonitor"

// PowerSaver reports whether the system's power saver (low power) mode
// is on.
func (p *Portal) PowerSaver(ctx context.Context) (bool, error) {
	v, err := p.property(ctx, ifPowerProfile, "power-saver-enabled")
	if err != nil {
		return false, err
	}
	b, _ := v.(bool)
	return b, nil
}

const ifNetworkMonitor = "org.freedesktop.portal.NetworkMonitor"

// NetworkStatus is the NetworkMonitor portal's view of the network.
type NetworkStatus struct {
	Available bool
	Metered   bool
	// Connectivity: 1 local only, 2 limited, 3 behind a captive portal,
	// 4 full.
	Connectivity uint32
}

// NetworkStatus returns the network's state.
func (p *Portal) NetworkStatus(ctx context.Context) (NetworkStatus, error) {
	v, err := p.call1(ctx, busName, objPath, ifNetworkMonitor, "GetStatus", "")
	if err != nil {
		return NetworkStatus{}, err
	}
	m, _ := v.(map[string]any)
	var s NetworkStatus
	s.Available, _ = m["available"].(bool)
	s.Metered, _ = m["metered"].(bool)
	s.Connectivity, _ = m["connectivity"].(uint32)
	return s, nil
}

// CanReach reports whether host:port looks reachable without making a
// connection.
func (p *Portal) CanReach(ctx context.Context, host string, port uint32) (bool, error) {
	v, err := p.call1(ctx, busName, objPath, ifNetworkMonitor, "CanReach", "su", host, port)
	if err != nil {
		return false, err
	}
	b, _ := v.(bool)
	return b, nil
}

// WatchNetwork calls f whenever the network changes; the returned
// function stops watching.
func (p *Portal) WatchNetwork(f func()) (stop func(), err error) {
	return p.watch(dbus.Match{Sender: busName, Iface: ifNetworkMonitor, Member: "changed"}, func(*dbus.Message) { f() })
}

// WatchPowerSaver calls f with the new state whenever power saver mode
// turns on or off.
func (p *Portal) WatchPowerSaver(f func(on bool)) (stop func(), err error) {
	return p.watch(dbus.Match{Sender: busName, Path: objPath,
		Iface: "org.freedesktop.DBus.Properties", Member: "PropertiesChanged", Arg0: ifPowerProfile}, func(m *dbus.Message) {
		vs, err := m.Values()
		if err != nil || len(vs) < 2 {
			return
		}
		if ch, ok := vs[1].(map[string]any); ok {
			if b, ok := ch["power-saver-enabled"].(bool); ok {
				f(b)
			}
		}
	})
}
