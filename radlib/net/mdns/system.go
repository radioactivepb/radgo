package mdns

import (
	"net"
	"strings"
	"sync"
)

// system asks through the operating system's own mDNS service, where there
// is one that programs can use (Windows). Its answers arrive as messages,
// like those of a socket.
type system interface {
	// ask starts asking for q and keeps at it until close, at growing
	// intervals. Asking for the same again does nothing. In place of a
	// question that it can't ask it asks for the service's instances:
	// the answers nearly always tell the rest about them too.
	ask(q question) error
	// can reports whether the system can ask q.
	can(q question) bool
	// renew asks the network again at once.
	renew(q question)
	// drop stops asking for q.
	drop(q question)
	close()
}

// link is what Browse and ResolveService ask through: the system's service
// or this package's sockets.
type link struct {
	sys   system
	conns []conn
	pkts  chan *message
	wg    sync.WaitGroup
	done  chan struct{}
}

// openLink opens the link for a call whose first question is q; service is
// the service type and domain it is about.
func openLink(opt *Options, service string, q question) (*link, error) {
	l := &link{pkts: make(chan *message, 256), done: make(chan struct{})}
	if usesSystem(opt) {
		var ifs []net.Interface
		if opt != nil {
			ifs = opt.Interfaces
		}
		if l.sys = openSystem(ifs, service, l.pkts); l.sys != nil {
			if l.sys.ask(q) == nil {
				return l, nil
			}
			l.sys.close()
			l.sys = nil
		}
	}
	if err := l.addSockets(opt); err != nil {
		return nil, err
	}
	return l, nil
}

// addSockets opens the sockets, once.
func (l *link) addSockets(opt *Options) error {
	if l.conns != nil {
		return nil
	}
	conns, err := openConns(opt)
	if err != nil {
		return err
	}
	l.conns = conns
	startReaders(conns, l.pkts, l.done, &l.wg)
	return nil
}

// usesSystem reports whether opt leaves the way to ask open.
func usesSystem(opt *Options) bool {
	return opt == nil || opt.PacketConn == nil && opt.Network == ""
}

func (l *link) send(b []byte) {
	for _, c := range l.conns {
		c.sendGroup(b)
	}
}

func (l *link) close() {
	close(l.done)
	if l.sys != nil {
		l.sys.close()
	}
	closeConns(l.conns)
	l.wg.Wait()
}

// systemName returns name, as the system writes it, in this package's
// escaped form. The system does not mark a dot inside a label, which only
// the instance names of service ("_name._tcp.local") have.
func systemName(name, service string) string {
	name = strings.TrimSuffix(name, ".")
	if n := len(name) - len(service) - 1; n > 0 && name[n] == '.' && asciiLower(name[n+1:]) == asciiLower(service) {
		return escapeLabel(name[:n]) + name[n:]
	}
	return name
}

// toSystemName is the reverse. ok is false for a name with a dot inside a
// label, which the system would take for the end of the label.
func toSystemName(name string) (s string, ok bool) {
	labels := splitName(name)
	for _, l := range labels {
		if strings.Contains(l, ".") {
			return "", false
		}
	}
	return strings.Join(labels, "."), true
}
