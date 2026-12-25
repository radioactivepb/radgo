package socks

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// Server is a SOCKS5 server (RFC 1928) for CONNECT requests without
// authentication, which connects each request with Dial. With Dial set
// to an SSH client's Dial (net/ssh), it is a dynamic forward like
// "ssh -D":
//
//	srv := &socks.Server{Dial: sshClient.Dial}
//	ln, _ := net.Listen("tcp", "127.0.0.1:1080")
//	go srv.Serve(ln)
//
// Target names are passed to Dial unresolved (as socks5h asks). Only
// SOCKS5 is served: no SOCKS4, no BIND, no UDP ASSOCIATE and no
// authentication, so listen on a loopback address unless every host
// that can reach the listener may use the server.
//
// Experimental: Serve and ServeConn may take a context, as there is now no
// way to stop the server.
type Server struct {
	// Dial connects to the target ("host:port", network "tcp"). Required.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)

	// HandshakeTimeout bounds the client's greeting and request and the
	// Dial together: Dial's ctx ends when it is up, and the client then
	// still gets the failure reply. Zero or negative means 30 seconds.
	HandshakeTimeout time.Duration
}

// Serve accepts connections on ln and serves each in its own goroutine.
// It returns the error from ln.Accept that stops it (net.ErrClosed after
// ln is closed); connections already set up go on until either end
// closes. After a temporary Accept error (such as running out of file
// descriptors) it waits, from 5 ms doubling up to 1 s, and tries again.
func (s *Server) Serve(ln net.Listener) error {
	if s.Dial == nil {
		return errors.New("socks: Server.Dial is nil")
	}
	var delay time.Duration
	for {
		c, err := ln.Accept()
		if err != nil {
			// As net/http does: Temporary is deprecated, but it is
			// what marks EMFILE and the like.
			var ne interface {
				Timeout() bool
				Temporary() bool
			}
			if errors.As(err, &ne) && (ne.Timeout() || ne.Temporary()) {
				if delay == 0 {
					delay = 5 * time.Millisecond
				} else {
					delay = min(2*delay, time.Second)
				}
				time.Sleep(delay)
				continue
			}
			return err
		}
		delay = 0
		go s.ServeConn(c)
	}
}

// SOCKS5 reply codes.
const (
	repSucceeded          = 0
	repGeneralFailure     = 1
	repNetworkUnreachable = 3
	repHostUnreachable    = 4
	repConnectionRefused  = 5
	repCommandUnsupported = 7
	repAddressUnsupported = 8
)

// ServeConn serves one client connection: it reads the greeting and the
// CONNECT request, dials the target, replies and then copies data both
// ways until both directions end. It closes c and returns the handshake
// or dial error (the latter wrapped), or nil once the copy ends.
func (s *Server) ServeConn(c net.Conn) error {
	defer c.Close()
	if s.Dial == nil {
		return errors.New("socks: Server.Dial is nil")
	}
	timeout := s.HandshakeTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	deadline := time.Now().Add(timeout)
	c.SetDeadline(deadline)
	addr, err := readRequest(c)
	if err != nil {
		if !errors.Is(err, ErrHandshake) {
			err = clientErr(err)
		}
		return err
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	t, err := s.Dial(ctx, "tcp", addr)
	cancel()
	// Dial may have used all the time there was; the reply gets its own.
	c.SetWriteDeadline(time.Now().Add(timeout))
	if err != nil {
		writeReply(c, dialReplyCode(err), nil)
		return fmt.Errorf("socks: dial %q: %w", addr, err)
	}
	defer t.Close()
	if err := writeReply(c, repSucceeded, t.LocalAddr()); err != nil {
		return clientErr(err)
	}
	c.SetDeadline(time.Time{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); relay(t, c) }()
	go func() { defer wg.Done(); relay(c, t) }()
	wg.Wait()
	return nil
}

// clientErr wraps a failure of the client's connection.
func clientErr(err error) error { return fmt.Errorf("socks: client: %w", err) }

// relay copies src to dst. On a clean EOF from src it half-closes dst
// (or closes it when it cannot half-close) so the far end sees EOF; on
// an error either way it closes both, so the other direction ends too.
func relay(dst, src net.Conn) {
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		src.Close()
		return
	}
	if cw, ok := dst.(interface{ CloseWrite() error }); ok {
		if cw.CloseWrite() == nil {
			return
		}
	}
	dst.Close()
	src.Close()
}

// readRequest reads the greeting and a CONNECT request, answering the
// greeting, and returns the target as "host:port". On a request it
// cannot serve it sends the error reply.
func readRequest(c net.Conn) (string, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil {
		return "", err
	}
	if hdr[0] != 5 {
		return "", handshakeErr("version %d client, only SOCKS5 is served", hdr[0])
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return "", err
	}
	noAuth := false
	for _, m := range methods {
		noAuth = noAuth || m == 0
	}
	if !noAuth {
		c.Write([]byte{5, 0xff})
		return "", authErr("client offers no method without authentication")
	}
	if _, err := c.Write([]byte{5, 0}); err != nil {
		return "", err
	}
	var req [4]byte
	if _, err := io.ReadFull(c, req[:]); err != nil {
		return "", err
	}
	if req[0] != 5 {
		return "", handshakeErr("bad request version %d", req[0])
	}
	var host string
	switch req[3] {
	case 1, 4:
		b := make([]byte, 4)
		if req[3] == 4 {
			b = make([]byte, 16)
		}
		if _, err := io.ReadFull(c, b); err != nil {
			return "", err
		}
		host = net.IP(b).String()
	case 3:
		var l [1]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return "", err
		}
		b := make([]byte, l[0])
		if _, err := io.ReadFull(c, b); err != nil {
			return "", err
		}
		host = string(b)
	default:
		writeReply(c, repAddressUnsupported, nil)
		return "", handshakeErr("address type %d not supported", req[3])
	}
	var port [2]byte
	if _, err := io.ReadFull(c, port[:]); err != nil {
		return "", err
	}
	// Only now that the request is read: closing with some of it unread
	// would reset the connection, which can lose the reply.
	if req[1] != 1 {
		writeReply(c, repCommandUnsupported, nil)
		return "", handshakeErr("command %d not supported", req[1])
	}
	if host == "" {
		writeReply(c, repGeneralFailure, nil)
		return "", handshakeErr("empty host name")
	}
	return net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(port[:])))), nil
}

// writeReply sends a reply with the bound address bound (zero when it is
// not a TCP address).
func writeReply(c net.Conn, code byte, bound net.Addr) error {
	b := []byte{5, code, 0}
	ip, port := net.IPv4zero.To4(), 0
	if ta, ok := bound.(*net.TCPAddr); ok {
		port = ta.Port
		if ip4 := ta.IP.To4(); ip4 != nil {
			ip = ip4
		} else if len(ta.IP) == net.IPv6len {
			ip = ta.IP
		}
	}
	if len(ip) == 4 {
		b = append(b, 1)
	} else {
		b = append(b, 4)
	}
	b = append(b, ip...)
	b = binary.BigEndian.AppendUint16(b, uint16(port))
	_, err := c.Write(b)
	return err
}

// dialReplyCode maps a dial error to a SOCKS5 reply code.
func dialReplyCode(err error) byte {
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return repConnectionRefused
	case errors.Is(err, syscall.ENETUNREACH):
		return repNetworkUnreachable
	case errors.Is(err, syscall.EHOSTUNREACH):
		return repHostUnreachable
	}
	var de *net.DNSError
	if errors.As(err, &de) {
		return repHostUnreachable
	}
	return repGeneralFailure
}
