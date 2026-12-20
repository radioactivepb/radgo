package service

import (
	"errors"
	"net"
	"os"
	"sync"
)

// Socket is a socket the service manager opened for this process.
type Socket struct {
	// Name is the socket's FileDescriptorName (Listen.Name), or "unknown"
	// when the manager gave none.
	Name string
	// File is the socket, close-on-exec.
	File *os.File
}

// InheritedSockets returns the sockets passed by systemd socket activation
// (LISTEN_FDS, checked against LISTEN_PID), in order, and removes the
// LISTEN_* variables from the environment so child processes do not see
// them. Call it once: later calls return nil. It returns nil and no error
// when there are none, and on systems other than Linux.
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
