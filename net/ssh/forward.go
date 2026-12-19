package ssh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"sync"
	"time"
)

// Dial opens a connection to addr from the server, as "ssh -L" does
// (RFC 4254 7.2 "direct-tcpip"). network is "tcp", "tcp4" or "tcp6"
// (the server picks the address family; addr's host is resolved by the
// server), or "unix" for a socket path on the server
// ("direct-streamlocal@openssh.com", OpenSSH 6.7 and later). ctx bounds
// the wait for the server's answer; it does not apply to the connection
// afterwards.
//
// The returned net.Conn carries the data over the SSH connection. Its
// deadlines work as for a TCP connection, CloseWrite sends EOF, and it
// fails when the Client does. Closing it does not close the Client.
func (c *Client) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	var typ string
	var extra buf
	switch network {
	case "tcp", "tcp4", "tcp6":
		host, port, err := splitHostPort(network, addr)
		if err != nil {
			return nil, err
		}
		// The originator is not meaningful for a client-side open.
		typ, extra = "direct-tcpip", buf(nil).str(host).u32(port).str("127.0.0.1").u32(0)
	case "unix":
		typ, extra = "direct-streamlocal@openssh.com", buf(nil).str(addr).str("").u32(0)
	default:
		return nil, &net.OpError{Op: "dial", Net: network, Err: net.UnknownNetworkError(network)}
	}
	ch, err := c.openChannel(ctx, typ, extra)
	if err != nil {
		return nil, &net.OpError{Op: "dial", Net: network, Addr: forwardAddr{network, addr}, Err: err}
	}
	local := forwardAddr{"ssh", ""}
	if ra := c.t.conn.RemoteAddr(); ra != nil {
		local.addr = ra.String()
	}
	return newChanConn(ch, local, forwardAddr{network, addr}), nil
}

func splitHostPort(network, addr string) (string, uint32, error) {
	host, p, err := net.SplitHostPort(addr)
	if err != nil {
		return "", 0, err
	}
	port, err := net.LookupPort(network, p)
	if err != nil {
		return "", 0, err
	}
	return host, uint32(port), nil
}

// DialClient connects to the SSH server at addr ("host:port") through c,
// as "ssh -J" (ProxyJump) does, and runs the handshake and authentication
// with cfg over that connection; addr is the host name for host key
// checking. ctx bounds the dial, the handshake and the authentication.
// Closing the returned Client does not close c, and the returned Client
// fails when c does.
func (c *Client) DialClient(ctx context.Context, addr string, cfg *ClientConfig) (*Client, error) {
	if err := checkConfig(cfg); err != nil {
		return nil, err
	}
	conn, err := c.Dial(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	nc, err := NewClientContext(ctx, conn, addr, cfg)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return nc, nil
}

// forwardAddr is the net.Addr of either end of a forwarded connection.
type forwardAddr struct{ net, addr string }

func (a forwardAddr) Network() string { return a.net }
func (a forwardAddr) String() string  { return a.addr }

// chanConn is a net.Conn over a Channel.
type chanConn struct {
	ch            *Channel
	local, remote net.Addr
	rd, wd        deadline
}

func newChanConn(ch *Channel, local, remote net.Addr) *chanConn {
	return &chanConn{ch: ch, local: local, remote: remote, rd: newDeadline(), wd: newDeadline()}
}

func (c *chanConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	n, err := c.ch.read(c.rd.context(), p, false)
	return n, c.opErr("read", err)
}

func (c *chanConn) Write(p []byte) (int, error) {
	n, err := c.ch.WriteContext(c.wd.context(), p)
	return n, c.opErr("write", err)
}

func (c *chanConn) opErr(op string, err error) error {
	if err == nil || err == io.EOF {
		return err
	}
	return &net.OpError{Op: op, Net: c.remote.Network(), Source: c.local, Addr: c.remote, Err: err}
}

// Close closes the channel; a second Close returns nil.
func (c *chanConn) Close() error { return c.ch.Close() }

// CloseWrite sends EOF: the far end reads io.EOF, and data can still
// arrive from it.
func (c *chanConn) CloseWrite() error { return c.ch.CloseWrite() }

func (c *chanConn) LocalAddr() net.Addr  { return c.local }
func (c *chanConn) RemoteAddr() net.Addr { return c.remote }

func (c *chanConn) SetDeadline(t time.Time) error {
	c.rd.set(t)
	c.wd.set(t)
	return nil
}
func (c *chanConn) SetReadDeadline(t time.Time) error  { c.rd.set(t); return nil }
func (c *chanConn) SetWriteDeadline(t time.Time) error { c.wd.set(t); return nil }

// deadline is a resettable deadline whose context ends when it passes,
// waking a blocked Read or Write as net.Conn requires.
type deadline struct{ s *deadlineState }

type deadlineState struct {
	mu    sync.Mutex
	timer *time.Timer
	done  chan struct{} // closed when the deadline passes
}

func newDeadline() deadline { return deadline{&deadlineState{done: make(chan struct{})}} }

func (d deadline) set(t time.Time) {
	s := d.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	select {
	case <-s.done:
		s.done = make(chan struct{})
	default:
	}
	if t.IsZero() {
		return
	}
	done := s.done
	if dur := time.Until(t); dur <= 0 {
		close(done)
	} else {
		s.timer = time.AfterFunc(dur, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.done == done {
				select {
				case <-done:
				default:
					close(done)
				}
			}
		})
	}
}

func (d deadline) context() context.Context {
	d.s.mu.Lock()
	defer d.s.mu.Unlock()
	return deadlineCtx{d.s.done}
}

// deadlineCtx is a context that ends with os.ErrDeadlineExceeded when
// done is closed.
type deadlineCtx struct{ done chan struct{} }

func (deadlineCtx) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c deadlineCtx) Done() <-chan struct{}     { return c.done }
func (deadlineCtx) Value(any) any               { return nil }
func (c deadlineCtx) Err() error {
	select {
	case <-c.done:
		return os.ErrDeadlineExceeded
	default:
		return nil
	}
}

// globalRequest sends a global request and, with wantReply, waits for
// the answer. If ctx ends first it returns ctx.Err(); the answer is then
// passed to late when it comes (late may be nil).
//
// A request without a reply does not take globalMu: no answer can be
// confused with it, and so cancel-tcpip-forward (Listener.Close) never
// waits behind a request whose caller gave up on the answer.
func (c *Client) globalRequest(ctx context.Context, name string, wantReply bool, payload []byte, late func(ok bool, resp []byte)) (bool, []byte, error) {
	msg := append(buf{msgGlobalRequest}.str(name).bool(wantReply), payload...)
	if !wantReply {
		if err := c.t.write(msg); err != nil {
			return false, nil, err
		}
		return true, nil, nil
	}
	c.globalMu.Lock()
	if err := c.t.write(msg); err != nil {
		c.globalMu.Unlock()
		return false, nil, err
	}
	select {
	case p := <-c.globalCh:
		c.globalMu.Unlock()
		return p[0] == msgRequestSuccess, p[1:], nil
	case <-c.done:
		c.globalMu.Unlock()
		return false, nil, c.connErr()
	case <-ctx.Done():
		// Keep the lock until the answer comes, so it is not taken for
		// the answer to the next request.
		go func() {
			defer c.globalMu.Unlock()
			select {
			case p := <-c.globalCh:
				if late != nil {
					late(p[0] == msgRequestSuccess, p[1:])
				}
			case <-c.done:
			}
		}()
		return false, nil, ctx.Err()
	}
}

func (c *Client) connErr() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return c.err
	}
	return net.ErrClosed
}

// maxPendingAccepts bounds the connections a Listener holds before
// Accept takes them; more are refused.
const maxPendingAccepts = 64

// pendingWindow is the window of a forwarded connection until Accept
// takes it: 64 of them hold at most 4 MiB.
const pendingWindow = 64 << 10

// openWindow grows the window of a forwarded connection that Accept
// hands out from pendingWindow to chanWindow.
func (ch *Channel) openWindow() {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if ch.closed {
		return
	}
	ch.lwin += chanWindow - pendingWindow
	ch.c.t.write(buf{msgChannelWindowAdjust}.u32(ch.remote).u32(chanWindow - pendingWindow))
}

// Listen asks the server to listen on addr ("host:port") and forward the
// connections it accepts, as "ssh -R" does (RFC 4254 7.1
// "tcpip-forward"). network must be "tcp", "tcp4" or "tcp6"; the server
// decides which addresses it binds, and its GatewayPorts setting may
// limit a non-loopback host. Port 0 lets the server pick a port, which
// Addr then reports. ctx bounds the wait for the server's answer.
//
// Accept returns the forwarded connections; its RemoteAddr is the
// originator the server reports. Close cancels the forward and closes the
// connections not yet accepted. Up to 64 connections wait for Accept,
// each taking at most 64 KiB of data from the server until then; the
// server is told to refuse more.
func (c *Client) Listen(ctx context.Context, network, addr string) (net.Listener, error) {
	switch network {
	case "tcp", "tcp4", "tcp6":
	default:
		return nil, &net.OpError{Op: "listen", Net: network, Err: net.UnknownNetworkError(network)}
	}
	host, port, err := splitHostPort(network, addr)
	if err != nil {
		return nil, err
	}
	key := func(port uint32) string { return net.JoinHostPort(host, strconv.Itoa(int(port))) }
	if port != 0 {
		// Check before asking, so the server forward of the Listener
		// that has this address is left alone.
		c.mu.Lock()
		_, dup := c.listeners[key(port)]
		c.mu.Unlock()
		if dup {
			return nil, fmt.Errorf("ssh: already listening on %s", key(port))
		}
	}
	askedPort := port
	payload := buf(nil).str(host).u32(port)
	cancel := func(port uint32) {
		c.globalRequest(context.Background(), "cancel-tcpip-forward", false, buf(nil).str(host).u32(port), nil)
	}
	ok, resp, err := c.globalRequest(ctx, "tcpip-forward", true, payload, func(ok bool, resp []byte) {
		if ok {
			p := port
			if p == 0 {
				r := &rd{b: resp}
				p = r.u32()
			}
			go cancel(p)
		}
	})
	if err != nil {
		return nil, &net.OpError{Op: "listen", Net: network, Addr: forwardAddr{network, addr}, Err: err}
	}
	if !ok {
		return nil, &net.OpError{Op: "listen", Net: network, Addr: forwardAddr{network, addr}, Err: errors.New("ssh: tcpip-forward request refused")}
	}
	if port == 0 {
		r := &rd{b: resp}
		port = r.u32()
		if r.err != nil || port == 0 || port > 65535 {
			cancel(port)
			return nil, errors.New("ssh: malformed tcpip-forward reply")
		}
	}
	l := &forwardListener{c: c, host: host, port: port, network: network,
		conns: make(chan *chanConn, maxPendingAccepts), done: make(chan struct{})}
	c.mu.Lock()
	if c.listeners == nil {
		c.listeners = map[string]*forwardListener{}
	}
	if _, dup := c.listeners[key(port)]; dup {
		c.mu.Unlock()
		// A server-picked port is a forward of its own: cancel it. A
		// fixed port lost a race with another Listen for the same
		// address, whose forward a cancel would remove.
		if askedPort == 0 {
			cancel(port)
		}
		return nil, fmt.Errorf("ssh: already listening on %s", key(port))
	}
	c.listeners[key(port)] = l
	c.mu.Unlock()
	return l, nil
}

// forwardListener is a net.Listener for a remote forward.
type forwardListener struct {
	c       *Client
	host    string
	port    uint32
	network string
	conns   chan *chanConn
	done    chan struct{}
	once    sync.Once
}

func (l *forwardListener) Accept() (net.Conn, error) {
	select {
	case cn := <-l.conns:
		cn.ch.openWindow()
		return cn, nil
	case <-l.done:
		return nil, &net.OpError{Op: "accept", Net: l.network, Addr: l.Addr(), Err: net.ErrClosed}
	case <-l.c.done:
		return nil, &net.OpError{Op: "accept", Net: l.network, Addr: l.Addr(), Err: l.c.connErr()}
	}
}

func (l *forwardListener) Close() error {
	l.once.Do(func() {
		l.c.mu.Lock()
		delete(l.c.listeners, net.JoinHostPort(l.host, strconv.Itoa(int(l.port))))
		close(l.done)
		l.c.mu.Unlock()
	drain:
		for {
			select {
			case cn := <-l.conns:
				cn.Close()
			default:
				break drain
			}
		}
		l.c.globalRequest(context.Background(), "cancel-tcpip-forward", false, buf(nil).str(l.host).u32(l.port), nil)
	})
	return nil
}

// Addr returns the address the server listens on, as requested, with the
// port it picked.
func (l *forwardListener) Addr() net.Addr {
	return forwardAddr{l.network, net.JoinHostPort(l.host, strconv.Itoa(int(l.port)))}
}

// acceptOpen answers a channel the server opens: a "forwarded-tcpip"
// connection for a Listener, refused otherwise. It runs on the reader
// goroutine.
func (c *Client) acceptOpen(r *rd) {
	typ := r.str()
	remote, rwin, rmax := r.u32(), r.u32(), r.u32()
	refuse := func(code uint32, msg string) {
		c.t.write(buf{msgChannelOpenFailure}.u32(remote).u32(code).str(msg).str(""))
	}
	if r.err != nil {
		return
	}
	if typ != "forwarded-tcpip" {
		refuse(3, "unknown channel type") // SSH_OPEN_UNKNOWN_CHANNEL_TYPE
		return
	}
	host, port := r.str(), r.u32()
	origHost, origPort := r.str(), r.u32()
	if r.err != nil || rmax == 0 {
		refuse(1, "malformed open") // SSH_OPEN_ADMINISTRATIVELY_PROHIBITED
		return
	}
	c.mu.Lock()
	l := c.listeners[net.JoinHostPort(host, strconv.Itoa(int(port)))]
	if l == nil {
		// Servers usually echo the address as requested, but some
		// rewrite it; match on the port when only one listener has it.
		for _, x := range c.listeners {
			if x.port == port {
				if l != nil {
					l = nil
					break
				}
				l = x
			}
		}
	}
	if l == nil || c.err != nil || len(l.conns) == cap(l.conns) {
		// Only this goroutine fills l.conns, so a free slot stays free.
		c.mu.Unlock()
		refuse(4, "no such forward, or too many pending connections") // SSH_OPEN_RESOURCE_SHORTAGE
		return
	}
	// A connection waiting for Accept gets a small window, so the
	// pending ones hold at most maxPendingAccepts*pendingWindow bytes;
	// Accept opens it to the full chanWindow.
	ch := &Channel{c: c, local: c.nextID, remote: remote, rwin: rwin, rmax: rmax, lwin: pendingWindow, opened: true, replies: make(chan bool, 1)}
	ch.cond = sync.NewCond(&ch.mu)
	c.nextID++
	c.chans[ch.local] = ch
	c.mu.Unlock()
	// Confirm before Accept can hand the conn out and data is written.
	c.t.write(buf{msgChannelOpenConfirm}.u32(remote).u32(ch.local).u32(pendingWindow).u32(chanMaxPacket))
	cn := newChanConn(ch, l.Addr(), forwardAddr{l.network, net.JoinHostPort(origHost, strconv.Itoa(int(origPort)))})
	c.mu.Lock()
	select {
	case <-l.done:
		// Closed meanwhile: Close has drained l.conns already.
		c.mu.Unlock()
		ch.Close()
		return
	default:
	}
	l.conns <- cn
	c.mu.Unlock()
}
