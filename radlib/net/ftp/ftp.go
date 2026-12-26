package ftp

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Default ports and limits.
const (
	// DefaultPort is the port Dial uses when addr has none.
	DefaultPort = 21
	// DefaultImplicitTLSPort is the port Dial uses with ImplicitTLS when
	// addr has none.
	DefaultImplicitTLSPort = 990
	// DefaultMaxReplySize is the default bound on one server reply, all
	// its lines together, in bytes (1 MiB).
	DefaultMaxReplySize = 1 << 20
	// DefaultMaxListSize is the default bound on the data of one List or
	// NameList, in bytes (16 MiB).
	DefaultMaxListSize = 16 << 20
)

// Errors returned by Conn methods.
var (
	// ErrTooLarge is returned when a reply or a listing is over its limit.
	ErrTooLarge = errors.New("ftp: reply or listing too large")
	// ErrProtocol is returned for a reply that breaks the protocol. Size,
	// ModTime and CurrentDir return it for an answer whose text they cannot
	// use (a SIZE that is not a number, say), and the Conn stays usable.
	// Every other case makes the Conn unusable: a reply line without a
	// three-digit code, a PASV or EPSV answer without a usable port, too
	// many 1xx replies, no answer in step after an abandoned transfer, and
	// an active data connection from an address that is not the server's.
	ErrProtocol = errors.New("ftp: malformed server reply")
	// ErrBusy is returned by a call made while a reader from Retrieve is
	// still open.
	ErrBusy = errors.New("ftp: a transfer is in progress")
	// ErrInvalidArg is returned for a path or command containing CR, LF
	// or NUL, which would let it add commands of its own.
	ErrInvalidArg = errors.New("ftp: CR, LF or NUL in argument")
	// ErrClosed is returned by calls on a closed Conn, and matched by the
	// error of every call after one that made the Conn unusable: Dial again.
	ErrClosed = errors.New("ftp: connection closed")
	// ErrInsecureAuth is returned by Dial when Options.User names a user
	// other than "anonymous" or "ftp" or Options.Account is set, TLS is
	// NoTLS, the connection is not to a loopback address through the default
	// dialer, and AllowInsecureAuth is false. Nothing has been sent then.
	ErrInsecureAuth = errors.New("ftp: refusing to send a password without TLS")
)

// ReplyError is a server reply that the command did not expect, such as
// 550 for a missing file or 530 for a refused login.
type ReplyError struct {
	// Command is the command's verb, such as "RETR" or "PASS" (without
	// arguments, so a password never shows here), or "" for the server's
	// greeting.
	Command string
	// Code is the three-digit reply code.
	Code int
	// Text is the reply's text, without the code; lines of a multi-line
	// reply are joined with "\n".
	Text string
}

func (e *ReplyError) Error() string {
	cmd := e.Command
	if cmd == "" {
		cmd = "greeting"
	}
	return "ftp: " + cmd + ": " + strconv.Itoa(e.Code) + " " + e.Text
}

// Temporary reports whether the reply is a transient negative one (4xx),
// after which the same command may succeed later.
func (e *ReplyError) Temporary() bool { return e.Code/100 == 4 }

// Reply is one server reply.
type Reply struct {
	// Code is the three-digit reply code.
	Code int
	// Text is the reply's text, without the code; lines of a multi-line
	// reply are joined with "\n".
	Text string
}

// TLSMode selects how a connection uses TLS.
type TLSMode int

const (
	// NoTLS is plain FTP.
	NoTLS TLSMode = iota
	// ExplicitTLS connects in plain text, then upgrades with AUTH TLS
	// before logging in (RFC 4217, "FTPES"). A server that refuses
	// fails Dial.
	ExplicitTLS
	// ImplicitTLS starts TLS at once ("ftps://", usually port 990).
	ImplicitTLS
)

// Options are the optional settings of [Dial]. Nil or the zero value
// means all defaults: anonymous login, no TLS, passive mode.
type Options struct {
	// User and Password log in. An empty User means anonymous, with
	// Password "anonymous@" when Password is empty.
	User     string
	Password string
	// Account is sent with ACCT when the server asks for one (reply 332).
	// Empty means a server that asks fails the login.
	Account string

	// TLS selects plain FTP, explicit or implicit TLS. Zero means NoTLS,
	// with which Dial refuses a User or an Account with ErrInsecureAuth
	// unless the default dialer reached a loopback address or
	// AllowInsecureAuth is set.
	TLS TLSMode
	// AllowInsecureAuth allows logging in as User over plain FTP (NoTLS) to
	// a host that is not loopback, where anyone on the way can read the
	// password and Account. False refuses it with ErrInsecureAuth.
	// Anonymous logins without an Account are always allowed.
	AllowInsecureAuth bool
	// TLSConfig configures TLS. Nil means a default configuration.
	// It is cloned; an empty ServerName becomes the host of addr, and a
	// nil ClientSessionCache gets one, so data connections can resume the
	// control connection's session.
	TLSConfig *tls.Config

	// Dial opens the control and data connections. Nil means a zero
	// net.Dialer's DialContext, and passive data connections then go to
	// the IP address the control connection reached. With Dial set they
	// are dialed by the host name in addr instead, since the control
	// connection may end at a proxy.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// Active makes data connections active: the client listens and the
	// server connects to it (EPRT, then PORT). It needs a TCP control
	// connection and fails through proxies. False means passive mode.
	// While waiting for the server to connect, the client also reads the
	// control connection, so a server that cannot connect and says so
	// (425) ends the wait; one that says nothing is waited for until ctx
	// ends or Close is called.
	Active bool
	// ActiveAddr is the local address to listen on in active mode, as
	// "host:port" or "host". Empty means the control connection's local
	// address with any free port.
	ActiveAddr string
	// ListHidden makes List and NameList ask for hidden files too, with
	// the ls option -a, which vsftpd, ProFTPD and Pure-FTPd understand and
	// leave out otherwise. The listing may then have "." and ".." entries.
	//
	// Experimental: it may move into options of List.
	ListHidden bool
	// DisableEPSV makes passive mode use only PASV.
	DisableEPSV bool
	// UsePASVAddress makes passive mode connect to the address in the
	// server's PASV reply instead of the control connection's server.
	// Only set it for servers that need it: a hostile server can name any
	// host there.
	UsePASVAddress bool

	// MaxReplySize bounds one server reply, in bytes. Zero means
	// DefaultMaxReplySize; negative means no limit.
	MaxReplySize int
	// MaxListSize bounds the data of one List or NameList, in bytes. Zero
	// means DefaultMaxListSize; negative means no limit.
	MaxListSize int64

	// OnCommand, when set, is called with each command line sent, without
	// its CRLF; the arguments of PASS and ACCT show as "****". It is
	// called on the goroutine making the call.
	OnCommand func(line string)
	// OnReply, when set, is called with each reply line received, as for
	// OnCommand.
	OnReply func(line string)
}

// Conn is a logged-in FTP control connection. Its methods may be called
// from any goroutine, but run one at a time; while a reader returned by
// Retrieve is open, other calls return ErrBusy. After a network error, a
// reply that breaks the protocol (see ErrProtocol) or a cancelled ctx in the
// middle of a command, the Conn is unusable: every later call returns an
// error that matches ErrClosed and says what happened, but does not match
// the earlier call's ctx error. Close may be called at any time from any
// goroutine: it does not wait for a call in progress, which then returns
// ErrClosed.
type Conn struct {
	opt        Options
	host       string // host part of the address dialed
	customDial bool   // Options.Dial was set

	// mu is held by a call for all of its network I/O. Close must not
	// wait for it, so what Close needs is guarded by cmu instead: closed,
	// and the connections Close closes (ctrl, data, pend). Those are
	// written with both locks held (ctrl is set only in Dial, before
	// Close can be called); with mu held they may be read without cmu.
	mu   sync.Mutex
	cmu  sync.Mutex
	ctrl net.Conn
	br   *bufio.Reader
	err  error // sticky: the connection is unusable
	busy bool  // a Retrieve reader is open
	data net.Conn
	pend *pending // a data connection being set up

	closed  bool               // guarded by cmu
	closing context.Context    // done when Close is called
	cancel  context.CancelFunc // ends closing

	tlsCfg   *tls.Config // nil: data connections are plain
	typ      byte        // current TYPE, 0 if not set
	noEPSV   bool
	maxReply int
	maxList  int64
}

// Dial connects to the FTP server at addr ("host:port", or "host" for the
// default port), and logs in. ctx bounds the connection and login; Dial
// returns an error wrapping ctx.Err() when it ends first. A refused login
// or TLS upgrade is a *[ReplyError]. A password or Account is not sent over
// plain FTP to another machine unless Options.AllowInsecureAuth is set (see
// ErrInsecureAuth).
func Dial(ctx context.Context, addr string, opt *Options) (*Conn, error) {
	c := &Conn{}
	c.closing, c.cancel = context.WithCancel(context.Background())
	if opt != nil {
		c.opt = *opt
	}
	o := &c.opt
	c.customDial = o.Dial != nil
	if !c.customDial {
		o.Dial = new(net.Dialer).DialContext
	}
	c.maxReply = o.MaxReplySize
	if c.maxReply == 0 {
		c.maxReply = DefaultMaxReplySize
	}
	c.maxList = o.MaxListSize
	if c.maxList == 0 {
		c.maxList = DefaultMaxListSize
	}
	switch o.TLS {
	case NoTLS, ExplicitTLS, ImplicitTLS:
	default:
		return nil, fmt.Errorf("ftp: unknown TLS mode %d", o.TLS)
	}
	defPort := DefaultPort
	if o.TLS == ImplicitTLS {
		defPort = DefaultImplicitTLSPort
	}
	host, port, err := splitAddr(addr, defPort)
	if err != nil {
		return nil, err
	}
	c.host = host
	if o.TLS != NoTLS {
		cfg := &tls.Config{}
		if o.TLSConfig != nil {
			cfg = o.TLSConfig.Clone()
		}
		if cfg.ServerName == "" {
			cfg.ServerName = host
		}
		if cfg.ClientSessionCache == nil {
			cfg.ClientSessionCache = tls.NewLRUClientSessionCache(4)
		}
		c.tlsCfg = cfg
	}
	conn, err := o.Dial(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		c.cancel()
		return nil, fmt.Errorf("ftp: %w", err)
	}
	c.setCtrl(conn)
	if o.TLS == NoTLS && !o.AllowInsecureAuth && (!isAnonymous(o.User) || o.Account != "") && (c.customDial || !isLoopback(conn.RemoteAddr())) {
		c.cancel()
		conn.Close()
		return nil, ErrInsecureAuth
	}
	end, err := c.begin(ctx)
	if err != nil {
		c.cancel()
		conn.Close()
		return nil, err
	}
	err = c.login(ctx)
	end(&err)
	if err != nil {
		c.cancel()
		c.ctrl.Close()
		conn.Close()
		return nil, err
	}
	return c, nil
}

// isAnonymous reports whether user is a name for logging in without an
// account, whose password is no secret.
func isAnonymous(user string) bool {
	return user == "" || strings.EqualFold(user, "anonymous") || strings.EqualFold(user, "ftp")
}

// isLoopback reports whether the connection's peer is a loopback
// address: the address connected to, not the name, which a resolver
// could send elsewhere.
func isLoopback(a net.Addr) bool {
	ta, ok := a.(*net.TCPAddr)
	return ok && ta.IP.IsLoopback()
}

func splitAddr(addr string, defPort int) (host, port string, err error) {
	host, port, err = net.SplitHostPort(addr)
	if err == nil {
		if n, perr := strconv.Atoi(port); perr != nil || n < 1 || n > 65535 {
			return "", "", fmt.Errorf("ftp: bad port in %q", addr)
		}
		return host, port, nil
	}
	h := strings.TrimSuffix(strings.TrimPrefix(addr, "["), "]")
	if h != "" && (!strings.Contains(h, ":") || net.ParseIP(h) != nil) {
		return h, strconv.Itoa(defPort), nil
	}
	return "", "", fmt.Errorf("ftp: bad address %q", addr)
}

func (c *Conn) setCtrl(conn net.Conn) {
	c.ctrl = conn
	c.br = bufio.NewReaderSize(conn, 4096)
}

func (c *Conn) login(ctx context.Context) error {
	o := &c.opt
	if o.TLS == ImplicitTLS {
		tc, err := c.handshake(ctx, c.ctrl)
		if err != nil {
			return err
		}
		c.setCtrl(tc)
	}
	r, err := c.readReply()
	if err == nil && r.Code == 120 { // "ready in nnn minutes", then 220
		r, err = c.readReply()
	}
	if err != nil {
		return err
	}
	if r.Code != 220 {
		return &ReplyError{Code: r.Code, Text: r.Text}
	}
	if o.TLS == ExplicitTLS {
		if _, err := c.expect("AUTH TLS", 234); err != nil {
			return err
		}
		tc, err := c.handshake(ctx, c.ctrl)
		if err != nil {
			return err
		}
		c.setCtrl(tc)
	}
	user, pass := o.User, o.Password
	if user == "" {
		user = "anonymous"
		if pass == "" {
			pass = "anonymous@"
		}
	}
	verb := "USER"
	r, err = c.cmd("USER " + user)
	if err == nil && r.Code == 331 {
		verb = "PASS"
		r, err = c.cmd("PASS " + pass)
	}
	if err == nil && r.Code == 332 && o.Account != "" {
		verb = "ACCT"
		r, err = c.cmd("ACCT " + o.Account)
	}
	if err != nil {
		return err
	}
	if r.Code != 230 && r.Code != 202 {
		return &ReplyError{Command: verb, Code: r.Code, Text: r.Text}
	}
	if o.TLS != NoTLS {
		if _, err := c.expect("PBSZ 0", 200); err != nil {
			return err
		}
		if _, err := c.expect("PROT P", 200); err != nil {
			return err
		}
	}
	return nil
}

// handshake runs a TLS client handshake over conn.
func (c *Conn) handshake(ctx context.Context, conn net.Conn) (*tls.Conn, error) {
	tc := tls.Client(conn, c.tlsCfg)
	if err := tc.HandshakeContext(ctx); err != nil {
		return nil, fmt.Errorf("ftp: TLS: %w", err)
	}
	return tc, nil
}

// afterCancel runs f, which must not block, when ctx ends. The returned
// func ends the watch: after it returns, f is not running and will not
// run, so what f did can be undone.
func afterCancel(ctx context.Context, f func()) (stop func()) {
	done := make(chan struct{})
	cancel := context.AfterFunc(ctx, func() {
		defer close(done)
		f()
	})
	return sync.OnceFunc(func() {
		if !cancel() {
			<-done
		}
	})
}

// ctxErr returns why ctx ended, or nil. A connection's deadline, which is
// ctx's, can end a read a moment before ctx.Err reports it.
func ctxErr(ctx context.Context) error {
	if dl, ok := ctx.Deadline(); ok && ctx.Err() == nil && !time.Now().Before(dl) {
		return context.DeadlineExceeded
	}
	return ctx.Err()
}

// begin locks c for one call bounded by ctx. end must be called with a
// pointer to the call's error: it unlocks, makes the connection unusable
// after an error that left it in an unknown state, and reports a ctx that
// ended as the error.
func (c *Conn) begin(ctx context.Context) (end func(*error), err error) {
	c.mu.Lock()
	if err := c.usable(); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	if err := ctxErr(ctx); err != nil {
		c.mu.Unlock()
		return nil, fmt.Errorf("ftp: %w", err)
	}
	ctrl := c.ctrl
	dl, _ := ctx.Deadline()
	ctrl.SetDeadline(dl)
	stop := afterCancel(ctx, func() { ctrl.SetDeadline(time.Unix(1, 0)) })
	return func(errp *error) {
		// A call that finished without error left the connection in a
		// known state even if ctx ended just then.
		stop()
		if c.isClosed() {
			// Close cut the call short: whatever failed, that is why
			c.err = ErrClosed
			if *errp != nil {
				*errp = ErrClosed
			}
		} else if *errp != nil {
			c.check(ctx, errp)
		}
		if c.err == nil {
			ctrl.SetDeadline(time.Time{})
		}
		c.mu.Unlock()
	}, nil
}

// check classifies the error of a call: a reply error or a refused
// argument leaves the connection usable; anything else breaks it. A ctx
// that ended becomes the reported error. Called with c.mu held.
func (c *Conn) check(ctx context.Context, errp *error) {
	err := *errp
	var re *ReplyError
	var kc *keepConn
	if errors.As(err, &re) || errors.As(err, &kc) || errors.Is(err, ErrInvalidArg) || errors.Is(err, ErrBusy) {
		return
	}
	if cerr := ctxErr(ctx); cerr != nil {
		err = fmt.Errorf("ftp: %w", cerr)
		*errp = err
	}
	c.fail(err)
}

// fail makes the connection unusable with err. Called with c.mu held.
func (c *Conn) fail(err error) {
	if c.err == nil {
		c.err = err
		c.ctrl.Close()
		if c.data != nil {
			c.data.Close()
		}
	}
}

// isClosed reports whether Close has been called.
func (c *Conn) isClosed() bool {
	c.cmu.Lock()
	defer c.cmu.Unlock()
	return c.closed
}

// setData records the open data connection (nil: none), so Close can
// close it. After Close it closes conn and returns ErrClosed. Called with
// c.mu held.
func (c *Conn) setData(conn net.Conn) error {
	c.cmu.Lock()
	defer c.cmu.Unlock()
	if c.closed && conn != nil {
		conn.Close()
		return ErrClosed
	}
	c.data = conn
	return nil
}

// setPending records the data connection being set up (nil: none), as
// setData does; after Close it returns ErrClosed and the caller closes p.
func (c *Conn) setPending(p *pending) error {
	c.cmu.Lock()
	defer c.cmu.Unlock()
	if c.closed && p != nil {
		return ErrClosed
	}
	c.pend = p
	return nil
}

// setPendingConn sets p's connection, as setPending does; after Close
// it returns ErrClosed and the caller closes conn.
func (c *Conn) setPendingConn(p *pending, conn net.Conn) error {
	c.cmu.Lock()
	defer c.cmu.Unlock()
	if c.closed {
		return ErrClosed
	}
	p.conn = conn
	return nil
}

// usable reports why no call can run now. Called with c.mu held.
func (c *Conn) usable() error {
	if c.isClosed() {
		c.err = ErrClosed
	}
	if c.err == ErrClosed {
		return ErrClosed
	}
	if c.err != nil {
		var ne net.Error
		if errors.Is(c.err, context.Canceled) || errors.As(c.err, &ne) && ne.Timeout() {
			// It was another call's ctx that ended, not this one's.
			return fmt.Errorf("%w after an earlier error: %v", ErrClosed, c.err)
		}
		return fmt.Errorf("%w after an earlier error: %w", ErrClosed, c.err)
	}
	if c.busy {
		return ErrBusy
	}
	return nil
}

func (c *Conn) send(line string) error {
	if strings.ContainsAny(line, "\r\n\x00") {
		return ErrInvalidArg
	}
	if c.opt.OnCommand != nil {
		shown := line
		if verb, _, ok := strings.Cut(line, " "); ok {
			if v := strings.ToUpper(verb); v == "PASS" || v == "ACCT" {
				shown = verb + " ****"
			}
		}
		c.opt.OnCommand(shown)
	}
	if _, err := io.WriteString(c.ctrl, line+"\r\n"); err != nil {
		return fmt.Errorf("ftp: %w", err)
	}
	return nil
}

// readLine reads one reply line of at most max bytes (negative: no
// limit), without its line end.
func (c *Conn) readLine(max int) (string, error) {
	var b []byte
	for {
		frag, err := c.br.ReadSlice('\n')
		b = append(b, frag...)
		if max >= 0 && len(b)-2 > max {
			return "", fmt.Errorf("%w: reply line over %d bytes", ErrTooLarge, max)
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return "", fmt.Errorf("ftp: server closed the connection: %w", io.ErrUnexpectedEOF)
			}
			return "", fmt.Errorf("ftp: %w", err)
		}
		line := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
		if c.opt.OnReply != nil {
			c.opt.OnReply(line)
		}
		return line, nil
	}
}

// readReply reads one reply, multi-line ("123-..." up to "123 ...") or
// not.
func (c *Conn) readReply() (Reply, error) {
	budget := c.maxReply
	first, err := c.readLine(budget)
	if err != nil {
		return Reply{}, err
	}
	code, ok := replyCode(first)
	if !ok || (len(first) > 3 && first[3] != ' ' && first[3] != '-') {
		return Reply{}, fmt.Errorf("%w: %q", ErrProtocol, truncate(first))
	}
	text := ""
	if len(first) > 4 {
		text = first[4:]
	}
	if len(first) < 4 || first[3] != '-' {
		return Reply{Code: code, Text: text}, nil
	}
	var b strings.Builder
	b.WriteString(text)
	if budget >= 0 {
		budget = max(budget-len(first), 0)
	}
	for {
		l, err := c.readLine(budget)
		if err != nil {
			return Reply{}, err
		}
		if budget >= 0 {
			// 32: what an empty line costs us, so many short lines count
			if budget -= len(l) + 32; budget < 0 {
				return Reply{}, fmt.Errorf("%w: reply over %d bytes", ErrTooLarge, c.maxReply)
			}
		}
		b.WriteByte('\n')
		if len(l) >= 3 && l[:3] == first[:3] && (len(l) == 3 || l[3] == ' ') {
			if len(l) > 4 {
				b.WriteString(l[4:])
			}
			return Reply{Code: code, Text: b.String()}, nil
		}
		b.WriteString(l)
	}
}

func replyCode(l string) (int, bool) {
	if len(l) < 3 || l[0] < '1' || l[0] > '5' || l[1] < '0' || l[1] > '9' || l[2] < '0' || l[2] > '9' {
		return 0, false
	}
	return int(l[0]-'0')*100 + int(l[1]-'0')*10 + int(l[2]-'0'), true
}

func truncate(s string) string {
	if len(s) > 64 {
		return s[:64] + "..."
	}
	return s
}

func (c *Conn) cmd(line string) (Reply, error) {
	if err := c.send(line); err != nil {
		return Reply{}, err
	}
	return c.readReply()
}

// expect sends line and returns a *ReplyError unless the reply has one
// of the codes, or (with no codes) any 2xx code.
func (c *Conn) expect(line string, codes ...int) (Reply, error) {
	r, err := c.cmd(line)
	if err != nil {
		return r, err
	}
	ok := len(codes) == 0 && r.Code/100 == 2
	for _, code := range codes {
		ok = ok || r.Code == code
	}
	if !ok {
		verb, _, _ := strings.Cut(line, " ")
		if r.Code/100 == 1 {
			// A preliminary reply is followed by a final one this command
			// does not read: later replies would pair with the wrong
			// commands. Fail the connection (RFC 959 section 4.2).
			c.fail(fmt.Errorf("ftp: %s: unexpected preliminary reply %d", strings.ToUpper(verb), r.Code))
		}
		return r, &ReplyError{Command: strings.ToUpper(verb), Code: r.Code, Text: r.Text}
	}
	return r, nil
}

func checkArg(s string) error {
	if strings.ContainsAny(s, "\r\n\x00") {
		return ErrInvalidArg
	}
	return nil
}

// do runs one simple command: begin, f, end.
func (c *Conn) do(ctx context.Context, f func() error) (err error) {
	end, err := c.begin(ctx)
	if err != nil {
		return err
	}
	defer end(&err)
	return f()
}

// Cmd sends one command line (without CRLF) and returns the server's
// reply, whatever its code: checking it is up to the caller. It opens no
// data connection, so use the transfer methods for LIST, RETR and similar
// commands. A 1xx reply, after which the server has more to say, makes the
// Conn unusable.
func (c *Conn) Cmd(ctx context.Context, line string) (r Reply, err error) {
	if err := checkArg(line); err != nil {
		return Reply{}, err
	}
	err = c.do(ctx, func() error {
		r, err = c.cmd(line)
		if err == nil && strings.HasPrefix(strings.ToUpper(line), "TYPE") {
			c.typ = 0 // the caller changed it
		}
		if err == nil {
			verb, _, _ := strings.Cut(line, " ")
			c.failPrelim(strings.ToUpper(verb), r)
		}
		return err
	})
	return r, err
}

// CurrentDir returns the server's current directory (PWD).
func (c *Conn) CurrentDir(ctx context.Context) (dir string, err error) {
	err = c.do(ctx, func() error {
		r, err := c.expect("PWD", 257)
		if err != nil {
			return err
		}
		if dir, err = parsePWD(r.Text); err != nil {
			return &keepConn{err} // the reply was read whole
		}
		return nil
	})
	return dir, err
}

// parsePWD takes the quoted directory out of a 257 reply; "" inside the
// quotes is one quote (RFC 959 appendix II). A single quote that neither a
// space nor the end follows belongs to the name, since Pure-FTPd does not
// double them, unless no later quote ends it: then the first such quote does
// (`"/home".`).
func parsePWD(text string) (string, error) {
	i := strings.IndexByte(text, '"')
	if i < 0 {
		return "", fmt.Errorf("%w: PWD reply without a quoted directory", ErrProtocol)
	}
	var b strings.Builder
	lone := -1 // the name's length at the first lone quote
	for j := i + 1; j < len(text); j++ {
		if text[j] != '"' {
			b.WriteByte(text[j])
			continue
		}
		if j+1 < len(text) && text[j+1] == '"' {
			b.WriteByte('"')
			j++
			continue
		}
		if j+1 < len(text) && text[j+1] != ' ' {
			if lone < 0 {
				lone = b.Len()
			}
			b.WriteByte('"')
			continue
		}
		return b.String(), nil
	}
	if lone >= 0 {
		return b.String()[:lone], nil
	}
	return "", fmt.Errorf("%w: PWD reply without a closing quote", ErrProtocol)
}

// ChangeDir changes the server's current directory (CWD).
func (c *Conn) ChangeDir(ctx context.Context, dir string) error {
	return c.simple(ctx, "CWD", dir)
}

// MakeDir creates a directory (MKD).
func (c *Conn) MakeDir(ctx context.Context, dir string) error {
	return c.simple(ctx, "MKD", dir)
}

// RemoveDir removes an empty directory (RMD).
func (c *Conn) RemoveDir(ctx context.Context, dir string) error {
	return c.simple(ctx, "RMD", dir)
}

// Delete deletes a file (DELE).
func (c *Conn) Delete(ctx context.Context, path string) error {
	return c.simple(ctx, "DELE", path)
}

func (c *Conn) simple(ctx context.Context, verb, arg string) error {
	if err := checkArg(arg); err != nil {
		return err
	}
	return c.do(ctx, func() error {
		_, err := c.expect(verb + " " + arg)
		return err
	})
}

// Rename renames or moves a file or directory (RNFR, RNTO).
func (c *Conn) Rename(ctx context.Context, from, to string) error {
	if err := checkArg(from + to); err != nil {
		return err
	}
	return c.do(ctx, func() error {
		if _, err := c.expect("RNFR "+from, 350); err != nil {
			return err
		}
		_, err := c.expect("RNTO " + to)
		return err
	})
}

// Size returns the size of a file in bytes (SIZE, in binary mode).
func (c *Conn) Size(ctx context.Context, path string) (n int64, err error) {
	if err := checkArg(path); err != nil {
		return 0, err
	}
	err = c.do(ctx, func() error {
		if err := c.setType('I'); err != nil {
			return err
		}
		r, err := c.expect("SIZE "+path, 213)
		if err != nil {
			return err
		}
		n, err = strconv.ParseInt(strings.TrimSpace(r.Text), 10, 64)
		if err != nil || n < 0 {
			return &keepConn{fmt.Errorf("%w: SIZE %q", ErrProtocol, truncate(r.Text))}
		}
		return nil
	})
	return n, err
}

// ModTime returns the modification time of a file (MDTM), in UTC.
func (c *Conn) ModTime(ctx context.Context, path string) (t time.Time, err error) {
	if err := checkArg(path); err != nil {
		return time.Time{}, err
	}
	err = c.do(ctx, func() error {
		r, err := c.expect("MDTM "+path, 213)
		if err != nil {
			return err
		}
		if t, err = parseMDTM(strings.TrimSpace(r.Text)); err != nil {
			return &keepConn{err}
		}
		return nil
	})
	return t, err
}

// parseMDTM reads RFC 3659's YYYYMMDDHHMMSS[.sss] (UTC).
func parseMDTM(s string) (time.Time, error) {
	layout := "20060102150405"
	if len(s) > 15 && s[14] == '.' {
		layout += "." + strings.Repeat("0", len(s)-15)
	}
	t, err := time.Parse(layout, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: MDTM %q", ErrProtocol, truncate(s))
	}
	return t, nil
}

func (c *Conn) setType(t byte) error {
	if c.typ == t {
		return nil
	}
	if _, err := c.expect("TYPE " + string(t)); err != nil {
		return err
	}
	c.typ = t
	return nil
}

// Quit sends QUIT, waits for the server's answer and closes the
// connection. A reader from Retrieve that is still open is closed first.
// ctx bounds the wait.
func (c *Conn) Quit(ctx context.Context) error {
	c.mu.Lock()
	if c.busy {
		c.cmu.Lock()
		if c.data != nil {
			c.data.Close()
		}
		c.cmu.Unlock()
	}
	c.busy = false
	c.mu.Unlock()
	err := c.do(ctx, func() error {
		_, err := c.cmd("QUIT")
		return err
	})
	if cerr := c.Close(); err == nil && !errors.Is(cerr, ErrClosed) {
		err = cerr
	}
	return err
}

// Close closes the connection at once, without QUIT, and any data
// connection still open. It does not wait for a call in progress on
// another goroutine: that call returns ErrClosed. Later calls return
// ErrClosed too.
func (c *Conn) Close() error {
	c.cmu.Lock()
	if c.closed {
		c.cmu.Unlock()
		return ErrClosed
	}
	c.closed = true
	ctrl, data := c.ctrl, c.data
	var pc net.Conn
	var pl net.Listener
	if c.pend != nil {
		pc, pl = c.pend.conn, c.pend.ln
	}
	c.cmu.Unlock()
	c.cancel() // stops a data connection being dialed
	if pl != nil {
		pl.Close()
	}
	if pc != nil {
		pc.Close()
	}
	if data != nil {
		data.Close()
	}
	err := ctrl.Close()
	if errors.Is(err, net.ErrClosed) {
		err = nil // a failed call closed it already
	}
	return err
}
