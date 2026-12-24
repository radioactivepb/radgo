package service

import (
	"errors"
	"net"
	"os"
	"sync"
)

// Socket is a socket the service manager opened for this process.
type Socket struct {
	// Name is the socket's name (Listen.Name, or the service's when that
	// is empty), or "unknown" when systemd gave none.
	Name string
	// File is the socket, close-on-exec.
	File *os.File
}

// InheritedSockets returns the sockets the service manager opened for this
// process and removes the variables that describe them from the
// environment, so child processes do not see them. Call it once: later
// calls return nil. It returns nil and no error when there are none, and
// on Windows and other systems without socket activation.
//
// On Linux these are systemd's (LISTEN_FDS, checked against LISTEN_PID),
// in order. On macOS they are those of the launchd job that Install wrote
// for Config.Listen (launch_activate_socket); a program that launchd did
// not start gets none. There an address without a host, on "tcp" or
// "udp", gives two sockets of the same name, one for IPv4 and one for
// IPv6, so serve every socket returned.
func InheritedSockets() ([]Socket, error) {
	inherited.Lock()
	defer inherited.Unlock()
	if inherited.done {
		return nil, nil
	}
	inherited.done = true
	return inheritSockets()
}

var inherited struct {
	sync.Mutex
	done bool
}

var errNoFile = errors.New("service: Socket has no File")

// Listener returns a net.Listener for a stream socket and closes s.File
// (the listener holds its own copy).
func (s Socket) Listener() (net.Listener, error) {
	if s.File == nil {
		return nil, errNoFile
	}
	defer s.File.Close()
	return net.FileListener(s.File)
}

// PacketConn returns a net.PacketConn for a datagram socket and closes
// s.File (the connection holds its own copy).
func (s Socket) PacketConn() (net.PacketConn, error) {
	if s.File == nil {
		return nil, errNoFile
	}
	defer s.File.Close()
	return net.FilePacketConn(s.File)
}
