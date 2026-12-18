// Package ssh is an SSH-2 client (RFC 4251-4254) with the algorithms
// current OpenSSH servers use, built only on the standard library.
//
// # Forwarding and jump hosts
//
// Client.Dial opens a TCP (or Unix socket) connection from the server
// ("ssh -L"), Client.Listen asks the server to forward connections back
// ("ssh -R"), and Client.DialClient reaches another SSH server through
// this one ("ssh -J"). For a dynamic forward ("ssh -D"), serve SOCKS5
// with net/socks:
//
//	srv := &socks.Server{Dial: client.Dial}
//	go srv.Serve(ln)
//
// LoadConfig reads ~/.ssh/config (Host, HostName, User, Port,
// IdentityFile, ProxyJump, Include), and DialHost connects to a host
// through its ProxyJump chain as "ssh host" would.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages"). Forwarding, DialClient, the config reader and
// DialHost are new in 2.1 and tested against an in-process server only,
// not yet against OpenSSH.
package ssh

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// ClientConfig configures a client connection.
type ClientConfig struct {
	User string
	// Auth methods are tried in order until one succeeds.
	Auth []AuthMethod
	// HostKeyCallback checks the server's host key. Required.
	HostKeyCallback func(hostname string, remote net.Addr, key PublicKey) error
	// HostKeyAlgorithms overrides the host key algorithm preference.
	HostKeyAlgorithms []string
	// ClientVersion is the identification string, e.g. "SSH-2.0-gurl".
	ClientVersion string
	// BannerCallback receives SSH_MSG_USERAUTH_BANNER text.
	BannerCallback func(string)
	// Logf, if set, receives debug lines.
	Logf func(format string, args ...any)
}

// AuthMethod is a user authentication method.
type AuthMethod interface {
	method() string
}

type passwordAuth string

func (passwordAuth) method() string { return "password" }

// Password authenticates with a password.
func Password(p string) AuthMethod { return passwordAuth(p) }

type publicKeysAuth struct{ signers func() ([]Signer, error) }

func (publicKeysAuth) method() string { return "publickey" }

// PublicKeys authenticates with private keys.
func PublicKeys(s ...Signer) AuthMethod {
	return publicKeysAuth{func() ([]Signer, error) { return s, nil }}
}

// PublicKeysCallback authenticates with keys obtained lazily (e.g. from an agent).
func PublicKeysCallback(f func() ([]Signer, error)) AuthMethod { return publicKeysAuth{f} }

// KeyboardInteractiveChallenge answers prompts.
type KeyboardInteractiveChallenge func(name, instruction string, prompts []string, echo []bool) ([]string, error)

type kbdAuth KeyboardInteractiveChallenge

func (kbdAuth) method() string { return "keyboard-interactive" }

// KeyboardInteractive authenticates by answering server prompts.
func KeyboardInteractive(f KeyboardInteractiveChallenge) AuthMethod { return kbdAuth(f) }

// AuthError is returned when every method was rejected.
type AuthError struct {
	Tried   []string
	Allowed []string
}

// Error returns the error message.
func (e *AuthError) Error() string {
	return fmt.Sprintf("ssh: authentication failed (tried %s; server allows %s)",
		strings.Join(e.Tried, ","), strings.Join(e.Allowed, ","))
}

// Client is an authenticated SSH connection.
//
// A Client fails as a whole on the first connection error, read or
// write. After a failed write it closes the connection itself, since the
// stream can no longer be trusted. Pending opens, requests, reads, writes
// and waits on any of its channels then return the error, and every
// later call returns an error without writing. Any write error counts,
// including a timeout from a deadline the caller set on its own conn.
// The error reported is the write error, unless the server's
// *DisconnectError arrived first, which is then kept.
type Client struct {
	t        *transport
	mu       sync.Mutex
	chans    map[uint32]*Channel
	nextID   uint32
	err      error
	done     chan struct{}
	globalCh chan []byte

	globalMu  sync.Mutex                  // one global request at a time
	listeners map[string]*forwardListener // by "addr:port"; c.mu
	closers   []io.Closer                 // closed after the connection (jump hosts)
}

// Dial connects to addr on the named network (such as "tcp") and calls
// NewClientContext with addr as the host name for host key checking.
// ctx bounds the connection and the handshake and authentication, not the
// Client afterwards. On error the connection is closed.
func Dial(ctx context.Context, network, addr string, cfg *ClientConfig) (*Client, error) {
	if err := checkConfig(cfg); err != nil {
		return nil, err
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	c, err := NewClientContext(ctx, conn, addr, cfg)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return c, nil
}

// NewClientContext is NewClient with a context that bounds the handshake
// and authentication. If ctx ends first it returns ctx.Err(); conn's
// deadline has then been moved into the past, and the caller still owns
// conn and should close it, as after any NewClient error. ctx does not
// apply to the Client once it is returned.
//
// If a handshake or authentication write fails (including one cut short
// when ctx ends), conn may already be closed; closing it again is safe.
func NewClientContext(ctx context.Context, conn net.Conn, addr string, cfg *ClientConfig) (*Client, error) {
	if err := checkConfig(cfg); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
	c, err := NewClient(conn, addr, cfg)
	if !stop() {
		// ctx ended during the handshake (or just after it).
		if c != nil {
			c.Close()
		}
		return nil, ctx.Err()
	}
	return c, err
}

func checkConfig(cfg *ClientConfig) error {
	if cfg == nil {
		return errors.New("ssh: nil ClientConfig")
	}
	if cfg.HostKeyCallback == nil {
		return errors.New("ssh: ClientConfig.HostKeyCallback is required")
	}
	return nil
}

// NewClient performs the handshake and authentication over conn. addr is
// the host name used for host key checking. cfg and its HostKeyCallback
// are required; without them NewClient returns an error before any I/O.
// On any other error the caller still owns conn and should close it;
// after a failed write NewClient has already closed it, and closing it
// again is safe.
func NewClient(conn net.Conn, addr string, cfg *ClientConfig) (*Client, error) {
	if err := checkConfig(cfg); err != nil {
		return nil, err
	}
	t := &transport{conn: conn, br: bufio.NewReaderSize(conn, 64<<10), cfg: cfg, host: addr, remote: conn.RemoteAddr()}
	if err := t.handshake(); err != nil {
		return nil, err
	}
	if cfg.Logf != nil {
		i := t.handshakeInfo()
		cfg.Logf("SSH server: %s", i.ServerVersion)
		cfg.Logf("SSH kex %s, host key %s, cipher %s/%s, MAC %s/%s", i.Kex, i.HostKey, i.CipherCS, i.CipherSC, i.MACCS, i.MACSC)
	}
	c := &Client{t: t, chans: map[uint32]*Channel{}, done: make(chan struct{}), globalCh: make(chan []byte, 1)}
	if err := c.authenticate(); err != nil {
		return nil, err
	}
	go c.loop()
	return c, nil
}

// Info returns the negotiated algorithms: those of the latest key
// exchange, so the result can change when the connection is re-keyed. It
// is safe to call from any goroutine.
func (c *Client) Info() HandshakeInfo { return c.t.handshakeInfo() }

// HostKey returns the server's host key blob. It is the same for the
// whole connection (a re-key with another host key fails), and the slice
// must not be modified.
func (c *Client) HostKey() []byte { return c.t.hostKey }

// Close sends DISCONNECT and closes the connection. It returns nil when
// the connection was already closed: by an earlier Close, or by the
// Client itself after a failed write or a read error (see Client). This
// relies on conn reporting net.ErrClosed when closed twice, as the
// standard library's conns do; another error from conn.Close is returned.
//
// Close does not wait for a write that is stalled (a peer that stopped
// reading): DISCONNECT is skipped while another write is in progress and
// is given one second otherwise, and closing the connection then makes the
// stalled write fail.
//
// A Client from DialHost also closes the jump-host Clients it was reached
// through.
func (c *Client) Close() error {
	// Never wait behind a stuck writer: that write can only fail once the
	// conn is closed, which is what Close is for (#363).
	if c.t.wmu.TryLock() {
		c.t.conn.SetWriteDeadline(time.Now().Add(time.Second))
		c.t.writeLocked(buf{msgDisconnect}.u32(11).str("bye").str(""))
		c.t.wmu.Unlock()
	}
	err := c.t.conn.Close()
	for _, cl := range c.closers {
		cl.Close()
	}
	if err != nil && errors.Is(err, net.ErrClosed) && c.t.writeErr() != nil {
		return nil
	}
	return err
}

func (c *Client) authenticate() error {
	t := c.t
	if err := t.write(buf{msgServiceRequest}.str("ssh-userauth")); err != nil {
		return err
	}
	p, err := t.readPacket()
	if err != nil {
		return err
	}
	if p[0] != msgServiceAccept {
		return fmt.Errorf("ssh: service request refused (message %d)", p[0])
	}
	user := t.cfg.User
	// Ask which methods the server allows.
	ok, allowed, err := c.authRequest(buf{msgUserauthRequest}.str(user).str("ssh-connection").str("none"), nil)
	if err != nil || ok {
		return err
	}
	var tried []string
	for _, m := range t.cfg.Auth {
		if !contains(allowed, m.method()) {
			continue
		}
		var ok bool
		var al []string
		switch m := m.(type) {
		case passwordAuth:
			tried = append(tried, "password")
			ok, al, err = c.authRequest(buf{msgUserauthRequest}.str(user).str("ssh-connection").str("password").bool(false).str(string(m)), nil)
		case publicKeysAuth:
			var signers []Signer
			if signers, err = m.signers(); err != nil {
				signers = nil
			}
			for _, s := range signers {
				tried = append(tried, "publickey("+s.PublicKey().Type()+")")
				ok, al, err = c.pubkeyAuth(user, s)
				if ok || err != nil {
					break
				}
				if len(al) > 0 {
					allowed = al
				}
			}
		case kbdAuth:
			tried = append(tried, "keyboard-interactive")
			ok, al, err = c.authRequest(buf{msgUserauthRequest}.str(user).str("ssh-connection").str("keyboard-interactive").str("").str(""), m)
		}
		if err != nil {
			return err
		}
		if ok {
			if t.cfg.Logf != nil {
				t.cfg.Logf("SSH authentication succeeded (%s)", m.method())
			}
			return nil
		}
		if len(al) > 0 {
			allowed = al
		}
	}
	return &AuthError{Tried: tried, Allowed: allowed}
}

// authRequest sends an auth request and reads until success or failure.
func (c *Client) authRequest(req []byte, kbd kbdAuth) (bool, []string, error) {
	t := c.t
	if err := t.write(req); err != nil {
		return false, nil, err
	}
	for {
		p, err := t.readPacket()
		if err != nil {
			return false, nil, err
		}
		switch p[0] {
		case msgUserauthSuccess:
			return true, nil, nil
		case msgUserauthFailure:
			r := &rd{b: p[1:]}
			return false, r.names(), nil
		case msgUserauthBanner:
			r := &rd{b: p[1:]}
			if t.cfg.BannerCallback != nil {
				t.cfg.BannerCallback(r.str())
			}
		case msgUserauthPKOK:
			if kbd == nil {
				return false, nil, errors.New("ssh: unexpected auth message 60")
			}
			r := &rd{b: p[1:]}
			name, instr := r.str(), r.str()
			r.str() // language
			n := r.u32()
			if n > 64 {
				return false, nil, errors.New("ssh: too many prompts")
			}
			prompts := make([]string, n)
			echo := make([]bool, n)
			for i := range prompts {
				prompts[i], echo[i] = r.str(), r.bool()
			}
			if r.err != nil {
				return false, nil, r.err
			}
			ans, err := kbd(name, instr, prompts, echo)
			if err != nil {
				return false, nil, err
			}
			if len(ans) != len(prompts) {
				return false, nil, errors.New("ssh: keyboard-interactive: wrong number of answers")
			}
			b := buf{msgUserauthInfoResp}.u32(uint32(len(ans)))
			for _, a := range ans {
				b = b.str(a)
			}
			if err := t.write(b); err != nil {
				return false, nil, err
			}
		default:
			return false, nil, fmt.Errorf("ssh: unexpected message %d during authentication", p[0])
		}
	}
}

func (c *Client) sigAlgFor(k PublicKey) string {
	if k.Type() != "ssh-rsa" {
		return k.Type()
	}
	if len(c.t.sigAlgs) == 0 || contains(c.t.sigAlgs, "rsa-sha2-512") {
		return "rsa-sha2-512"
	}
	if contains(c.t.sigAlgs, "rsa-sha2-256") {
		return "rsa-sha2-256"
	}
	return "ssh-rsa"
}

func (c *Client) pubkeyAuth(user string, s Signer) (bool, []string, error) {
	t := c.t
	pub := s.PublicKey()
	alg := c.sigAlgFor(pub)
	// Query first so that agents and passphrase-protected keys are not used needlessly.
	if err := t.write(buf{msgUserauthRequest}.str(user).str("ssh-connection").str("publickey").bool(false).str(alg).bytes(pub.Marshal())); err != nil {
		return false, nil, err
	}
	for {
		p, err := t.readPacket()
		if err != nil {
			return false, nil, err
		}
		if p[0] == msgUserauthBanner {
			r := &rd{b: p[1:]}
			if t.cfg.BannerCallback != nil {
				t.cfg.BannerCallback(r.str())
			}
			continue
		}
		if p[0] == msgUserauthFailure {
			r := &rd{b: p[1:]}
			return false, r.names(), nil
		}
		if p[0] == msgUserauthSuccess {
			return true, nil, nil
		}
		if p[0] == msgUserauthPKOK {
			break
		}
		return false, nil, fmt.Errorf("ssh: unexpected message %d during authentication", p[0])
	}
	body := buf{msgUserauthRequest}.str(user).str("ssh-connection").str("publickey").bool(true).str(alg).bytes(pub.Marshal())
	data := append(buf(nil).bytes(t.sid), body...)
	sig, err := s.Sign(data, alg)
	if err != nil {
		return false, nil, err
	}
	return c.authRequest(body.bytes(sig), nil)
}

// --- connection layer ---

const (
	chanWindow    = 2 << 20
	chanMaxPacket = 32 << 10
)

// Channel is a session channel, or the channel under a forwarded
// connection (see Client.Dial and Client.Listen).
type Channel struct {
	c          *Client
	local      uint32
	remote     uint32
	mu         sync.Mutex
	cond       *sync.Cond
	rwin       uint32 // remote window
	rmax       uint32
	lwin       uint32 // window the peer may still fill
	lwinUsed   uint32 // bytes consumed but not yet returned to the peer
	stdout     []byte
	stderr     []byte
	eof        bool
	closed     bool // CLOSE sent to the peer
	userClosed bool // Close was called: Read and Wait stop waiting
	exitStatus int
	exitSet    bool
	exitSignal string
	openErr    error
	opened     bool
	replies    chan bool
	err        error
	abandoned  bool // OpenSessionContext gave up waiting for the open reply
}

func (c *Client) fail(err error) {
	c.mu.Lock()
	if c.err == nil {
		c.err = err
	}
	chans := make([]*Channel, 0, len(c.chans))
	for _, ch := range c.chans {
		chans = append(chans, ch)
	}
	c.mu.Unlock()
	for _, ch := range chans {
		ch.mu.Lock()
		if ch.err == nil {
			ch.err = err
		}
		ch.cond.Broadcast()
		ch.mu.Unlock()
		select {
		case ch.replies <- false:
		default:
		}
	}
}

func (c *Client) loop() {
	defer close(c.done)
	for {
		p, err := c.t.readPacket()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			var de *DisconnectError
			if werr := c.t.writeErr(); werr != nil && !errors.As(err, &de) {
				// A failed write closed the connection: report the
				// cause, not the read error that followed. A server
				// DISCONNECT read before that is kept, since it says
				// why the connection ended.
				err = werr
			}
			c.fail(err)
			return
		}
		r := &rd{b: p[1:]}
		switch p[0] {
		case msgGlobalRequest:
			r.str()
			if r.bool() {
				c.t.write([]byte{msgRequestFailure})
			}
			continue
		case msgRequestSuccess, msgRequestFailure:
			select {
			case c.globalCh <- p:
			default: // nobody asked: a server bug, ignored
			}
			continue
		case msgChannelOpen:
			c.acceptOpen(r)
			continue
		}
		if p[0] < msgChannelOpenConfirm || p[0] > msgChannelFailure {
			c.t.write(buf{msgUnimplemented}.u32(c.t.rseq - 1))
			continue
		}
		id := r.u32()
		c.mu.Lock()
		ch := c.chans[id]
		c.mu.Unlock()
		if ch == nil {
			continue
		}
		if err := ch.handle(p[0], r); err != nil {
			c.fail(err)
			c.t.conn.Close()
			return
		}
	}
}

// maxStderrBuf bounds the stderr data kept for a reader that may never come.
const maxStderrBuf = 256 << 10

// credit returns n consumed bytes to the peer's window once enough have
// accumulated. ch.mu is held.
func (ch *Channel) credit(n int) {
	ch.lwinUsed += uint32(n)
	if ch.lwinUsed >= chanWindow/2 && !ch.closed {
		adj := ch.lwinUsed
		ch.lwinUsed = 0
		ch.lwin += adj
		ch.c.t.write(buf{msgChannelWindowAdjust}.u32(ch.remote).u32(adj))
	}
}

// accept charges received data against our window. ch.mu is held.
func (ch *Channel) accept(d []byte) error {
	if uint32(len(d)) > ch.lwin {
		return errors.New("ssh: server exceeded the channel window")
	}
	ch.lwin -= uint32(len(d))
	return nil
}

func (ch *Channel) handle(typ byte, r *rd) error {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	defer ch.cond.Broadcast()
	switch typ {
	case msgChannelOpenConfirm:
		if ch.opened {
			return errors.New("ssh: duplicate channel open confirmation")
		}
		ch.remote, ch.rwin, ch.rmax = r.u32(), r.u32(), r.u32()
		if r.err != nil || ch.rmax == 0 {
			return errors.New("ssh: malformed channel open confirmation")
		}
		ch.opened = true
		if ch.abandoned && !ch.closed {
			// Nobody holds this channel: close it again at once.
			ch.closed = true
			ch.c.t.write(buf{msgChannelClose}.u32(ch.remote))
		}
	case msgChannelOpenFailure:
		if ch.opened {
			// Forgetting a confirmed channel would silence it for its
			// holder; the server broke the protocol, so fail the
			// connection as for a duplicate confirmation.
			return errors.New("ssh: channel open failure after confirmation")
		}
		code := r.u32()
		ch.openErr = fmt.Errorf("ssh: channel open failed (%d): %s", code, r.str())
		// The channel never existed on the server: nothing more will
		// arrive for it, whether or not OpenSessionContext still waits.
		ch.c.forget(ch.local)
	case msgChannelWindowAdjust:
		if n := r.u32(); n > ^uint32(0)-ch.rwin {
			ch.rwin = ^uint32(0)
		} else {
			ch.rwin += n
		}
	case msgChannelData:
		d := r.bytes()
		if err := ch.accept(d); err != nil {
			return err
		}
		ch.stdout = append(ch.stdout, d...)
	case msgChannelExtendedData:
		code := r.u32()
		d := r.bytes()
		if err := ch.accept(d); err != nil {
			return err
		}
		// Keep a bounded amount of stderr; anything else (and any other
		// data type) is dropped and its window space returned at once.
		keep := 0
		if code == 1 {
			keep = min(len(d), max(0, maxStderrBuf-len(ch.stderr)))
			ch.stderr = append(ch.stderr, d[:keep]...)
		}
		ch.credit(len(d) - keep)
	case msgChannelEOF:
		ch.eof = true
	case msgChannelClose:
		ch.eof = true
		if !ch.closed {
			ch.closed = true
			ch.c.t.write(buf{msgChannelClose}.u32(ch.remote))
		}
		ch.c.forget(ch.local)
	case msgChannelRequest:
		name := r.str()
		want := r.bool()
		switch name {
		case "exit-status":
			ch.exitStatus, ch.exitSet = int(r.u32()), true
		case "exit-signal":
			ch.exitSignal, ch.exitSet = r.str(), true
			ch.exitStatus = 128
		}
		if want {
			ch.c.t.write(buf{msgChannelFailure}.u32(ch.remote))
		}
	case msgChannelSuccess, msgChannelFailure:
		select {
		case ch.replies <- typ == msgChannelSuccess:
		default:
		}
	}
	return nil
}

// OpenSession opens a "session" channel.
func (c *Client) OpenSession() (*Channel, error) {
	return c.OpenSessionContext(context.Background())
}

// OpenSessionContext is OpenSession with a context that can abort the
// wait for the server's reply. If ctx ends first it returns ctx.Err(),
// and a channel the server opens afterwards is closed again at once.
// Sending the open request is a blocking write that ctx does not
// interrupt: on a connection stuck writing, OpenSessionContext can
// outlast ctx.
func (c *Client) OpenSessionContext(ctx context.Context) (*Channel, error) {
	return c.openChannel(ctx, "session", nil)
}

// openChannel opens a channel of type typ with the type-specific data
// extra, and waits for the server's answer.
func (c *Client) openChannel(ctx context.Context, typ string, extra []byte) (*Channel, error) {
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return nil, err
	}
	ch := &Channel{c: c, local: c.nextID, lwin: chanWindow, replies: make(chan bool, 1)}
	ch.cond = sync.NewCond(&ch.mu)
	c.nextID++
	c.chans[ch.local] = ch
	c.mu.Unlock()
	if err := c.t.write(append(buf{msgChannelOpen}.str(typ).u32(ch.local).u32(chanWindow).u32(chanMaxPacket), extra...)); err != nil {
		// The write failed, so the transport is broken; drop the channel
		// rather than leave it for a reply that cannot come.
		c.forget(ch.local)
		return nil, err
	}
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if err := ch.waitCtx(ctx, func() bool { return ch.opened || ch.openErr != nil || ch.err != nil }); err != nil {
		// Stay in c.chans: a late OPEN_CONFIRMATION must be answered with
		// CHANNEL_CLOSE (and the channel forgotten on the peer's CLOSE),
		// a late OPEN_FAILURE forgets it at once.
		ch.abandoned = true
		return nil, err
	}
	if ch.openErr != nil {
		return nil, ch.openErr
	}
	if ch.err != nil {
		// The connection failed: no caller will ever hold this channel.
		c.forget(ch.local)
		return nil, ch.err
	}
	return ch, nil
}

// forget removes channel id from c.chans. It may be called with a
// Channel's mu held (lock order: ch.mu, then c.mu).
func (c *Client) forget(id uint32) {
	c.mu.Lock()
	delete(c.chans, id)
	c.mu.Unlock()
}

func (ch *Channel) request(ctx context.Context, name string, payload []byte) error {
	if err := ch.c.t.write(append(buf{msgChannelRequest}.u32(ch.remote).str(name).bool(true), payload...)); err != nil {
		return err
	}
	var ok bool
	select {
	case ok = <-ch.replies:
	case <-ctx.Done():
		// The request may or may not have started: the channel is in an
		// unknown state, so close it.
		ch.Close()
		return ctx.Err()
	}
	if !ok {
		ch.mu.Lock()
		err := ch.err
		ch.mu.Unlock()
		if err != nil {
			return err
		}
		return fmt.Errorf("ssh: %s request refused", name)
	}
	return nil
}

// Exec starts a command.
func (ch *Channel) Exec(cmd string) error { return ch.ExecContext(context.Background(), cmd) }

// ExecContext is Exec with a context that can abort the wait for the
// server's reply. If ctx ends first, the command may or may not have
// started, so ExecContext closes the channel and returns ctx.Err().
// Sending the request, and the CHANNEL_CLOSE after a cancel, are
// blocking writes that ctx does not interrupt: on a connection stuck
// writing, ExecContext can outlast ctx.
func (ch *Channel) ExecContext(ctx context.Context, cmd string) error {
	return ch.request(ctx, "exec", buf(nil).str(cmd))
}

// Subsystem starts a subsystem such as "sftp".
func (ch *Channel) Subsystem(name string) error {
	return ch.SubsystemContext(context.Background(), name)
}

// SubsystemContext is Subsystem with a context that can abort the wait
// for the server's reply. If ctx ends first, SubsystemContext closes the
// channel and returns ctx.Err(), as ExecContext does.
func (ch *Channel) SubsystemContext(ctx context.Context, name string) error {
	return ch.request(ctx, "subsystem", buf(nil).str(name))
}

// Read reads stdout.
func (ch *Channel) Read(p []byte) (int, error) { return ch.read(context.Background(), p, false) }

// ReadContext is Read with a context that can abort the wait for data.
// If ctx ends first it returns 0 and ctx.Err(); no data is lost.
func (ch *Channel) ReadContext(ctx context.Context, p []byte) (int, error) {
	return ch.read(ctx, p, false)
}

// waitCtx waits on ch.cond until done reports true or ctx ends, and then
// returns ctx.Err() if done is still false. ch.mu is held.
func (ch *Channel) waitCtx(ctx context.Context, done func() bool) error {
	if done() {
		return nil
	}
	if ctx.Done() != nil {
		stop := context.AfterFunc(ctx, func() {
			ch.mu.Lock()
			ch.cond.Broadcast()
			ch.mu.Unlock()
		})
		defer stop()
	}
	for !done() {
		if err := ctx.Err(); err != nil {
			return err
		}
		ch.cond.Wait()
	}
	return nil
}

// Stderr returns a reader for the extended (stderr) stream.
func (ch *Channel) Stderr() io.Reader { return stderrReader{ch} }

type stderrReader struct{ ch *Channel }

func (s stderrReader) Read(p []byte) (int, error) { return s.ch.read(context.Background(), p, true) }

func (ch *Channel) read(ctx context.Context, p []byte, stderr bool) (int, error) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	src := &ch.stdout
	if stderr {
		src = &ch.stderr
	}
	if err := ch.waitCtx(ctx, func() bool { return len(*src) > 0 || ch.eof || ch.err != nil || ch.userClosed }); err != nil {
		return 0, err
	}
	if ch.userClosed {
		return 0, net.ErrClosed
	}
	if len(*src) == 0 {
		if ch.eof {
			return 0, io.EOF
		}
		return 0, ch.err
	}
	n := copy(p, *src)
	*src = (*src)[n:]
	if len(*src) == 0 {
		*src = nil
	}
	ch.credit(n)
	return n, nil
}

// Write sends data on the channel, respecting the peer's window.
func (ch *Channel) Write(p []byte) (int, error) {
	return ch.WriteContext(context.Background(), p)
}

// WriteContext is Write with a context that can abort the wait for the
// peer's window. If ctx ends first it returns the number of bytes sent
// and ctx.Err(). A packet already being written to the connection is not
// interrupted.
func (ch *Channel) WriteContext(ctx context.Context, p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		ch.mu.Lock()
		if err := ch.waitCtx(ctx, func() bool { return ch.rwin > 0 || ch.err != nil || ch.closed }); err != nil {
			ch.mu.Unlock()
			return n, err
		}
		if ch.err != nil || ch.closed {
			err := ch.err
			ch.mu.Unlock()
			if err == nil {
				err = io.ErrClosedPipe
			}
			return n, err
		}
		m := uint32(min(uint64(len(p)), uint64(ch.rwin), uint64(ch.rmax), chanMaxPacket))
		ch.rwin -= m
		ch.mu.Unlock()
		if err := ch.c.t.write(buf{msgChannelData}.u32(ch.remote).bytes(p[:m])); err != nil {
			return n, err
		}
		p = p[m:]
		n += int(m)
	}
	return n, nil
}

// CloseWrite sends EOF.
func (ch *Channel) CloseWrite() error {
	return ch.c.t.write(buf{msgChannelEOF}.u32(ch.remote))
}

// Close closes the channel. It wakes any Read, Stderr read or Wait
// blocked on the channel at once, without waiting for the peer to answer:
// from then on Read returns net.ErrClosed, and Wait returns the exit
// status if one has arrived, else -1 and net.ErrClosed. The CLOSE message
// itself is a blocking write to the connection.
func (ch *Channel) Close() error {
	ch.mu.Lock()
	ch.userClosed = true
	ch.cond.Broadcast()
	if ch.closed {
		ch.mu.Unlock()
		return nil
	}
	ch.closed = true
	ch.cond.Broadcast()
	ch.mu.Unlock()
	return ch.c.t.write(buf{msgChannelClose}.u32(ch.remote))
}

// Wait waits for the channel to close and returns the exit status (-1 if
// none was sent). A Close from this side ends the wait (see Close).
func (ch *Channel) Wait() (int, error) {
	return ch.WaitContext(context.Background())
}

// WaitContext is Wait with a context that can abort the wait. If ctx
// ends first it returns -1 and ctx.Err(); the channel stays open.
func (ch *Channel) WaitContext(ctx context.Context) (int, error) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if err := ch.waitCtx(ctx, func() bool { return ch.eof || ch.err != nil || ch.userClosed }); err != nil {
		return -1, err
	}
	if err := ch.waitCtx(ctx, func() bool { return ch.exitSet || ch.err != nil || ch.closed }); err != nil {
		return -1, err
	}
	if !ch.exitSet {
		if ch.err == nil && ch.userClosed {
			return -1, net.ErrClosed
		}
		return -1, ch.err
	}
	return ch.exitStatus, nil
}
