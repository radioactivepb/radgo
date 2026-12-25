package mailsubmit

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"git.radon.win/radon/radgo/radlib/auth/oauth2"
	"git.radon.win/radon/radgo/radlib/auth/sasl"
)

// Default ports and limits.
const (
	// DefaultPort is the port Dial uses when addr has none (message
	// submission with STARTTLS, RFC 6409).
	DefaultPort = 587
	// DefaultImplicitTLSPort is the port Dial uses with ImplicitTLS when
	// addr has none (RFC 8314).
	DefaultImplicitTLSPort = 465
	// DefaultMaxReplySize is the default bound on one server reply, all
	// its lines together, in bytes (64 KiB).
	DefaultMaxReplySize = 64 << 10
)

// Errors returned by Dial and Client methods.
var (
	// ErrTooLarge is returned for a reply over Options.MaxReplySize, and
	// for a message whose SendOptions.Size is over the server's SIZE
	// limit (nothing is sent then).
	ErrTooLarge = errors.New("mailsubmit: too large")
	// ErrLineTooLong is returned by Send for a message line over 998
	// bytes, which SMTP cannot carry (RFC 5321 section 4.5.3.1.6). The
	// connection is closed in the middle of the data, so the server
	// delivers nothing, and the Client is unusable afterwards.
	ErrLineTooLong = errors.New("mailsubmit: message line over 998 bytes")
	// ErrProtocol is returned for a reply that is not SMTP, and for data
	// the server sent after its reply to STARTTLS, before the TLS
	// handshake (which an attacker on the path could have added). The
	// Client is unusable afterwards.
	ErrProtocol = errors.New("mailsubmit: malformed server reply")
	// ErrTLSRequired is returned by Dial when TLS is StartTLS (or
	// TLSDefault on a port other than 465) and the server does not offer
	// STARTTLS.
	ErrTLSRequired = errors.New("mailsubmit: server does not offer STARTTLS")
	// ErrAuthUnavailable is returned by Dial when credentials are set
	// and the server offers no AUTH, or no mechanism the credentials can
	// use, or not the one in Options.Mechanism.
	ErrAuthUnavailable = errors.New("mailsubmit: no usable authentication mechanism")
	// ErrInsecureAuth is returned by Dial when credentials are set, TLS
	// is NoTLS, the connection is not to a loopback address through the
	// default dialer, and AllowInsecureAuth is false.
	ErrInsecureAuth = errors.New("mailsubmit: refusing to authenticate without TLS")
	// ErrUTF8Unsupported is returned by Send when SendOptions.UTF8 is
	// set and the server does not offer SMTPUTF8 (RFC 6531). It matches
	// errors.ErrUnsupported.
	ErrUTF8Unsupported error = utf8Unsupported{}
	// ErrInvalidArg is returned for an address or EHLO name with a
	// control character, space, '<' or '>', which could change the
	// command, and for other arguments the call cannot use. Nothing is
	// sent and the Client stays usable.
	ErrInvalidArg = errors.New("mailsubmit: invalid argument")
	// ErrClosed is returned by calls on a closed Client.
	ErrClosed = errors.New("mailsubmit: client closed")
)

type utf8Unsupported struct{}

func (utf8Unsupported) Error() string        { return "mailsubmit: server does not support SMTPUTF8" }
func (utf8Unsupported) Is(target error) bool { return target == errors.ErrUnsupported }

// ReplyError is a server reply that the command did not expect, such as
// 535 for refused credentials or 550 for an unknown recipient.
type ReplyError struct {
	// Command is the command's verb, such as "RCPT" or "AUTH", without
	// arguments (so no address or secret shows here), or "" for the
	// server's greeting.
	Command string
	// Code is the three-digit reply code.
	Code int
	// Enhanced is the enhanced status code (RFC 3463) such as "5.7.8",
	// or "" when the server sent none or did not announce
	// ENHANCEDSTATUSCODES. It is not repeated in Text.
	Enhanced string
	// Text is the reply's text; the lines of a multi-line reply are
	// joined with "\n".
	Text string
}

func (e *ReplyError) Error() string {
	cmd := e.Command
	if cmd == "" {
		cmd = "greeting"
	}
	s := "mailsubmit: " + cmd + ": " + strconv.Itoa(e.Code)
	if e.Enhanced != "" {
		s += " " + e.Enhanced
	}
	return s + " " + e.Text
}

// Temporary reports whether the reply is a transient negative one (4xx),
// after which the same command may succeed later.
func (e *ReplyError) Temporary() bool { return e.Code/100 == 4 }

// RecipientError is returned by Send when the server refused one or more
// recipients. Nothing was sent: the transaction was reset.
type RecipientError struct {
	// Recipients are the refused addresses, in the order given.
	Recipients []string
	// Replies are the server's replies, one for each of Recipients.
	Replies []*ReplyError
}

func (e *RecipientError) Error() string {
	s := fmt.Sprintf("mailsubmit: %d recipient(s) refused", len(e.Recipients))
	if len(e.Replies) > 0 {
		s += ": " + e.Recipients[0] + ": " + strings.TrimPrefix(e.Replies[0].Error(), "mailsubmit: ")
	}
	return s
}

// Unwrap returns the replies, so errors.As finds a *ReplyError.
func (e *RecipientError) Unwrap() []error {
	errs := make([]error, len(e.Replies))
	for i, r := range e.Replies {
		errs[i] = r
	}
	return errs
}

// TLSMode selects how a connection uses TLS. The zero value is safe.
type TLSMode int

const (
	// TLSDefault is ImplicitTLS when the port is 465 and StartTLS
	// otherwise.
	TLSDefault TLSMode = iota
	// StartTLS connects in plain text and upgrades with STARTTLS (RFC
	// 3207) before anything else; a server that does not offer it fails
	// Dial with ErrTLSRequired. There is no "use it if offered" mode: an
	// attacker on the path can remove the offer.
	StartTLS
	// ImplicitTLS starts TLS at once (RFC 8314, usually port 465).
	ImplicitTLS
	// NoTLS is plain text. Credentials are then refused with
	// ErrInsecureAuth unless the default dialer reached a loopback
	// address or AllowInsecureAuth is set.
	NoTLS
)

// Options are the optional settings of Dial. Nil means all defaults:
// TLSDefault, no authentication.
type Options struct {
	// TLS selects the TLS mode. Zero means TLSDefault.
	TLS TLSMode
	// TLSConfig configures TLS. Nil means a default configuration. It is
	// cloned; an empty ServerName becomes the host of addr.
	TLSConfig *tls.Config

	// Credentials turn on authentication (AUTH, RFC 4954). Nil means
	// none, unless TokenSource is set. The struct is copied at Dial.
	// With an empty Host and zero Port, OAUTHBEARER sends the host and
	// port of addr.
	Credentials *sasl.Credentials
	// TokenSource, when set, gives the OAuth 2.0 access token for
	// XOAUTH2 and OAUTHBEARER: Dial asks it for a token each time and
	// uses its AccessToken in place of Credentials.Token. Nil means
	// Credentials.Token is used as it is.
	TokenSource oauth2.TokenSource
	// Mechanism forces a SASL mechanism, such as "PLAIN" or "XOAUTH2";
	// the server must offer it. Empty means the first the server offers
	// of OAUTHBEARER and XOAUTH2 when there is a token, else of PLAIN,
	// LOGIN and CRAM-MD5 (with NoTLS, CRAM-MD5 first).
	Mechanism string
	// AllowInsecureAuth allows authentication over a plain-text
	// connection (NoTLS) to a host that is not loopback. False refuses
	// it with ErrInsecureAuth.
	AllowInsecureAuth bool

	// LocalName is the name sent with EHLO or HELO. Empty means
	// "localhost", as net/smtp sends, rather than this machine's name,
	// which providers copy into the Received field. A server that
	// refuses "localhost" needs a real name here.
	LocalName string
	// Dial opens the connection. Nil means a zero net.Dialer's
	// DialContext. A SOCKS dialer such as net/socks's Dialer.DialContext
	// fits here.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// MaxReplySize bounds one server reply, all its lines together, in
	// bytes. Zero means DefaultMaxReplySize; negative means no limit.
	MaxReplySize int

	// OnCommand, when set, is called with each command line sent,
	// without its CRLF; the data of AUTH lines shows as "****". The
	// message itself is not shown. It is called on the goroutine making
	// the call.
	OnCommand func(line string)
	// OnReply, when set, is called with each reply line received, as
	// for OnCommand.
	OnReply func(line string)
}

// Client is a connection to a submission server, ready to send. Its
// methods may be called from any goroutine but run one at a time. After
// a network error, a malformed reply, or a ctx that ended in the middle
// of a command, the Client is unusable and every call returns that
// error. A refused command (*ReplyError, *RecipientError) or a refused
// argument (ErrInvalidArg) leaves it usable. Close may be called at any
// time from any goroutine; a call waiting on the network then returns
// ErrClosed.
type Client struct {
	opt      Options
	host     string
	port     int
	maxReply int

	// mu is held by a call for all of its network I/O. Close does not
	// wait for it: what Close needs (closed, conn) is guarded by cmu.
	mu     sync.Mutex
	cmu    sync.Mutex
	closed bool
	conn   net.Conn
	br     *bufio.Reader
	err    error // sticky: the Client is unusable

	ext      map[string]string // EHLO keywords, upper case, to parameters
	enhanced bool              // ENHANCEDSTATUSCODES offered
	inAuth   bool              // lines sent are SASL responses
}

// Dial connects to the submission server at addr ("host:port", or "host"
// for DefaultPort, or DefaultImplicitTLSPort with ImplicitTLS), reads its
// greeting, says EHLO (HELO when EHLO is refused), sets up TLS as
// Options.TLS asks and authenticates when Options has credentials. ctx
// bounds all of it; Dial returns an error wrapping ctx.Err() when it
// ends first. A refused greeting, EHLO, STARTTLS or AUTH is a
// *[ReplyError]; for XOAUTH2 and OAUTHBEARER the server's error details
// (a JSON object) are added to its Text.
func Dial(ctx context.Context, addr string, opt *Options) (*Client, error) {
	c := &Client{}
	if opt != nil {
		c.opt = *opt
	}
	o := &c.opt
	if o.Credentials != nil {
		cr := *o.Credentials
		o.Credentials = &cr
	}
	if o.Dial == nil {
		o.Dial = new(net.Dialer).DialContext
	}
	c.maxReply = o.MaxReplySize
	if c.maxReply == 0 {
		c.maxReply = DefaultMaxReplySize
	}
	if o.LocalName == "" {
		o.LocalName = "localhost"
	}
	if !validArg(o.LocalName) {
		return nil, fmt.Errorf("%w: EHLO name %q", ErrInvalidArg, o.LocalName)
	}
	defPort := DefaultPort
	switch o.TLS {
	case TLSDefault, StartTLS, NoTLS:
	case ImplicitTLS:
		defPort = DefaultImplicitTLSPort
	default:
		return nil, fmt.Errorf("%w: unknown TLS mode %d", ErrInvalidArg, o.TLS)
	}
	host, port, err := splitAddr(addr, defPort)
	if err != nil {
		return nil, err
	}
	c.host, c.port = host, port
	if o.TLS == TLSDefault {
		o.TLS = StartTLS
		if port == DefaultImplicitTLSPort {
			o.TLS = ImplicitTLS
		}
	}
	if o.TLS != NoTLS {
		cfg := &tls.Config{}
		if o.TLSConfig != nil {
			cfg = o.TLSConfig.Clone()
		}
		if cfg.ServerName == "" {
			cfg.ServerName = host
		}
		o.TLSConfig = cfg
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("mailsubmit: %w", err)
	}
	conn, err := o.Dial(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, fmt.Errorf("mailsubmit: %w", err)
	}
	c.setConn(conn)
	end, err := c.begin(ctx)
	if err != nil {
		conn.Close()
		return nil, err
	}
	err = c.setup(ctx, opt != nil && opt.Dial != nil)
	end(&err)
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func splitAddr(addr string, defPort int) (host string, port int, err error) {
	h, p, err := net.SplitHostPort(addr)
	if err == nil {
		n, perr := strconv.Atoi(p)
		if perr != nil || n < 1 || n > 65535 || h == "" {
			return "", 0, fmt.Errorf("%w: bad address %q", ErrInvalidArg, addr)
		}
		return h, n, nil
	}
	h = strings.TrimSuffix(strings.TrimPrefix(addr, "["), "]")
	if h != "" && (!strings.Contains(h, ":") || net.ParseIP(h) != nil) {
		return h, defPort, nil
	}
	return "", 0, fmt.Errorf("%w: bad address %q", ErrInvalidArg, addr)
}

// validArg reports whether s can go in a command: no control character,
// space, '<' or '>', and not empty.
func validArg(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= ' ' || c == 0x7f || c == '<' || c == '>' {
			return false
		}
	}
	return true
}

func (c *Client) setConn(conn net.Conn) {
	c.cmu.Lock()
	c.conn = conn
	c.cmu.Unlock()
	c.br = bufio.NewReaderSize(conn, 4096)
}

// setup runs the greeting, EHLO, TLS and AUTH. Called with c.mu held.
func (c *Client) setup(ctx context.Context, customDial bool) error {
	o := &c.opt
	if o.TLS == ImplicitTLS {
		if err := c.handshake(ctx); err != nil {
			return err
		}
	}
	r, err := c.readReply()
	if err != nil {
		return err
	}
	if r.Code != 220 {
		return r.err("")
	}
	if err := c.hello(); err != nil {
		return err
	}
	if o.TLS == StartTLS {
		if _, ok := c.ext["STARTTLS"]; !ok {
			return ErrTLSRequired
		}
		if _, err := c.expect("STARTTLS", "STARTTLS", 220); err != nil {
			return err
		}
		// Anything the server sent after its reply arrived before the
		// handshake, so it is not protected by TLS: refuse it rather
		// than read it as a reply later (CVE-2011-0411 and its kin).
		if c.br.Buffered() > 0 {
			return fmt.Errorf("%w: data after the STARTTLS reply", ErrProtocol)
		}
		if err := c.handshake(ctx); err != nil {
			return err
		}
		// What EHLO said before TLS may have been changed on the way:
		// forget it and ask again (RFC 3207 section 4.2).
		if err := c.hello(); err != nil {
			return err
		}
	}
	if o.Credentials == nil && o.TokenSource == nil {
		return nil
	}
	if o.TLS == NoTLS && !o.AllowInsecureAuth && (customDial || !isLoopback(c.conn.RemoteAddr())) {
		return ErrInsecureAuth
	}
	return c.auth(ctx)
}

// isLoopback reports whether the connection's peer is a loopback
// address: the address connected to, not the name, which a resolver
// could send elsewhere.
func isLoopback(a net.Addr) bool {
	ta, ok := a.(*net.TCPAddr)
	return ok && ta.IP.IsLoopback()
}

// handshake runs a TLS client handshake over the connection.
func (c *Client) handshake(ctx context.Context) error {
	tc := tls.Client(c.conn, c.opt.TLSConfig)
	if err := tc.HandshakeContext(ctx); err != nil {
		return fmt.Errorf("mailsubmit: TLS: %w", err)
	}
	c.setConn(tc)
	return nil
}

// hello sends EHLO, or HELO when the server refuses EHLO, and records
// the extensions.
func (c *Client) hello() error {
	c.ext = map[string]string{}
	c.enhanced = false
	r, err := c.cmd("EHLO " + c.opt.LocalName)
	if err != nil {
		return err
	}
	if r.Code/100 == 5 {
		// RFC 5321 section 3.2: an old server; no extensions.
		_, err := c.expect("HELO", "HELO "+c.opt.LocalName, 250)
		return err
	}
	if r.Code != 250 {
		return r.err("EHLO")
	}
	lines := strings.Split(r.Text, "\n")
	for _, l := range lines[1:] { // the first line is the server's name
		kw, param, _ := strings.Cut(strings.TrimSpace(l), " ")
		kw = strings.ToUpper(kw)
		if rest, ok := strings.CutPrefix(kw, "AUTH="); ok {
			// The pre-standard form some servers still send.
			kw, param = "AUTH", strings.TrimSpace(rest+" "+param)
		}
		if kw == "" {
			continue
		}
		if old, ok := c.ext[kw]; ok && kw == "AUTH" {
			param = old + " " + param
		}
		c.ext[kw] = strings.TrimSpace(param)
	}
	_, c.enhanced = c.ext["ENHANCEDSTATUSCODES"]
	return nil
}

// auth authenticates with SASL.
func (c *Client) auth(ctx context.Context) error {
	o := &c.opt
	var cr sasl.Credentials
	if o.Credentials != nil {
		cr = *o.Credentials
	}
	if o.TokenSource != nil {
		tok, err := o.TokenSource.Token(ctx)
		if err != nil {
			return fmt.Errorf("mailsubmit: token: %w", err)
		}
		cr.Token = tok.AccessToken
	}
	if cr.Host == "" && cr.Port == 0 {
		cr.Host, cr.Port = c.host, c.port
	}
	params, ok := c.ext["AUTH"]
	if !ok {
		return fmt.Errorf("%w: the server offers no AUTH", ErrAuthUnavailable)
	}
	offered := map[string]bool{}
	for _, m := range strings.Fields(params) {
		offered[strings.ToUpper(m)] = true
	}
	mech := strings.ToUpper(o.Mechanism)
	if mech == "" {
		var prefs []string
		switch {
		case cr.Token != "":
			prefs = []string{sasl.OAuthBearer, sasl.XOAuth2}
		case o.TLS == NoTLS:
			// No TLS: CRAM-MD5 does not send the password itself.
			prefs = []string{sasl.CRAMMD5, sasl.Plain, sasl.Login}
		default:
			prefs = []string{sasl.Plain, sasl.Login, sasl.CRAMMD5}
		}
		for _, m := range prefs {
			if offered[m] {
				mech = m
				break
			}
		}
		if mech == "" {
			return fmt.Errorf("%w: the server offers %s", ErrAuthUnavailable, params)
		}
	} else if !offered[mech] {
		return fmt.Errorf("%w: the server does not offer %s", ErrAuthUnavailable, mech)
	}
	sc, err := sasl.NewClient(mech, cr)
	if err != nil {
		return fmt.Errorf("mailsubmit: %w", err)
	}
	_, ir, err := sc.Start()
	if err != nil {
		return fmt.Errorf("mailsubmit: %w", err)
	}
	line := "AUTH " + mech
	var held []byte // an initial response too long for the command
	if ir != nil {
		if enc := encodeIR(ir); len(line)+1+len(enc)+2 <= maxCommandLine {
			line += " " + enc
		} else {
			// RFC 4954 section 4: send it as the answer to the server's
			// first, empty, challenge instead. OAuth access tokens are
			// often this long, and Dovecot answers "500 Line too long".
			held = ir
		}
	}
	c.inAuth = true
	defer func() { c.inAuth = false }()
	r, err := c.cmd(line)
	var detail string // an error report sent as a challenge
	for err == nil && r.Code == 334 {
		if held != nil {
			resp := held
			held = nil
			r, err = c.cmd(base64.StdEncoding.EncodeToString(resp))
			continue
		}
		var ch []byte
		ch, err = decodeChallenge(r.Text)
		if err != nil {
			break
		}
		if len(ch) > 0 && (mech == sasl.XOAuth2 || mech == sasl.OAuthBearer) {
			detail = printable(string(ch))
		}
		resp, nerr := sc.Next(ch)
		if nerr != nil {
			// Cancel the exchange (RFC 4954 section 4); the server
			// answers with an error.
			if _, err := c.cmd("*"); err != nil {
				return err
			}
			return fmt.Errorf("mailsubmit: AUTH: %w", nerr)
		}
		// An empty response is an empty line.
		r, err = c.cmd(base64.StdEncoding.EncodeToString(resp))
	}
	if err != nil {
		return err
	}
	if r.Code != 235 {
		re := r.err("AUTH")
		if detail != "" {
			re.Text += "\n" + detail
		}
		return re
	}
	return nil
}

// maxCommandLine is the longest command line, CRLF included, that SMTP
// promises to carry (RFC 5321 section 4.5.3.1.4).
const maxCommandLine = 512

// encodeIR returns a SASL initial response in base64, "=" when empty
// (RFC 4954 section 4).
func encodeIR(b []byte) string {
	if len(b) == 0 {
		return "="
	}
	return base64.StdEncoding.EncodeToString(b)
}

func decodeChallenge(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "=" {
		return nil, nil
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("%w: bad AUTH challenge", ErrProtocol)
	}
	return b, nil
}

// printable replaces control characters (C0, DEL and C1), format
// characters (bidi overrides, zero-width marks) and the line and
// paragraph separators with spaces, so server text is safe to show.
func printable(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < ' ' || c >= 0x7f {
			return strings.Map(func(r rune) rune {
				if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
					return ' '
				}
				return r
			}, s)
		}
	}
	return s
}

// begin locks c for one call bounded by ctx. end must be called with a
// pointer to the call's error: it unlocks, makes the Client unusable
// after an error that left the connection in an unknown state, and
// reports a ctx that ended as the error.
func (c *Client) begin(ctx context.Context) (end func(*error), err error) {
	c.mu.Lock()
	if err := c.usable(); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return nil, fmt.Errorf("mailsubmit: %w", err)
	}
	raw := c.conn
	dl, _ := ctx.Deadline()
	raw.SetDeadline(dl)
	// The callback may still run after stop returns false; done keeps a
	// late one from cutting short a later call.
	var cbmu sync.Mutex
	done := false
	stop := context.AfterFunc(ctx, func() {
		cbmu.Lock()
		defer cbmu.Unlock()
		if !done {
			raw.SetDeadline(time.Unix(1, 0))
		}
	})
	return func(errp *error) {
		stop()
		cbmu.Lock()
		done = true
		cbmu.Unlock()
		if c.isClosed() {
			c.err = ErrClosed
			if *errp != nil {
				*errp = ErrClosed
			}
		} else if *errp != nil {
			c.check(ctx, errp)
		}
		if c.err == nil {
			c.conn.SetDeadline(time.Time{})
		}
		c.mu.Unlock()
	}, nil
}

// keep marks an error after which the connection is still in a known
// state.
type keep struct{ error }

func (k keep) Unwrap() error { return k.error }

// check classifies a call's error: a reply error or a refused argument
// leaves the Client usable; anything else breaks it. A ctx that ended
// becomes the reported error. Called with c.mu held.
func (c *Client) check(ctx context.Context, errp *error) {
	err := *errp
	var re *ReplyError
	var rcpt *RecipientError
	var k keep
	switch {
	case errors.As(err, &k):
		*errp = k.error
		return
	case errors.As(err, &re), errors.As(err, &rcpt):
		return
	}
	if cerr := ctxErr(ctx); cerr != nil {
		err = fmt.Errorf("mailsubmit: %w", cerr)
		*errp = err
	}
	c.fail(err)
}

// ctxErr returns ctx's error, or DeadlineExceeded when its deadline has
// passed: the connection's deadline, set from it, can fire before ctx
// itself reports the end.
func ctxErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if dl, ok := ctx.Deadline(); ok && !time.Now().Before(dl) {
		return context.DeadlineExceeded
	}
	return nil
}

// fail makes the Client unusable with err. Called with c.mu held.
func (c *Client) fail(err error) {
	if c.err == nil {
		c.err = err
		c.conn.Close()
	}
}

func (c *Client) isClosed() bool {
	c.cmu.Lock()
	defer c.cmu.Unlock()
	return c.closed
}

// usable reports why no call can run now. Called with c.mu held.
func (c *Client) usable() error {
	if c.isClosed() {
		c.err = ErrClosed
	}
	return c.err
}

// Close closes the connection at once, without QUIT. It may be called
// at any time from any goroutine; a call waiting on the network returns
// ErrClosed.
// Calls after the first return nil.
func (c *Client) Close() error {
	c.cmu.Lock()
	defer c.cmu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	return c.conn.Close()
}

// Quit sends QUIT, waits for the reply and closes the connection. The
// connection is closed even when Quit returns an error.
func (c *Client) Quit(ctx context.Context) error {
	end, err := c.begin(ctx)
	if err != nil {
		c.Close()
		if errors.Is(err, ErrClosed) {
			return nil
		}
		return err
	}
	_, err = c.expect("QUIT", "QUIT", 221)
	end(&err)
	c.Close()
	return err
}

// Noop sends NOOP, to check the connection is alive or keep it open.
func (c *Client) Noop(ctx context.Context) error {
	end, err := c.begin(ctx)
	if err != nil {
		return err
	}
	_, err = c.expect("NOOP", "NOOP", 250)
	end(&err)
	return err
}

// Reset sends RSET, which ends any mail transaction in progress.
func (c *Client) Reset(ctx context.Context) error {
	end, err := c.begin(ctx)
	if err != nil {
		return err
	}
	_, err = c.expect("RSET", "RSET", 250)
	end(&err)
	return err
}

// Extension reports whether the server announced the EHLO keyword name
// (case-insensitive), such as "PIPELINING" or "SIZE", and its
// parameters ("" when none). For "AUTH" the parameters are the
// mechanisms. After STARTTLS these are the ones announced over TLS. A
// server that only took HELO has none.
func (c *Client) Extension(name string) (ok bool, param string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	param, ok = c.ext[strings.ToUpper(name)]
	return ok, param
}

// MaxSize returns the largest message the server takes, in bytes, from
// its SIZE extension (RFC 1870); 0 means it set no limit or did not say.
func (c *Client) MaxSize() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.maxSize()
}

func (c *Client) maxSize() int64 {
	p, ok := c.ext["SIZE"]
	if !ok {
		return 0
	}
	n, err := strconv.ParseInt(p, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// TLSConnectionState returns the TLS state of the connection, and false
// when it does not use TLS.
func (c *Client) TLSConnectionState() (tls.ConnectionState, bool) {
	c.cmu.Lock()
	defer c.cmu.Unlock()
	if tc, ok := c.conn.(*tls.Conn); ok {
		return tc.ConnectionState(), true
	}
	return tls.ConnectionState{}, false
}

// reply is one server reply.
type reply struct {
	Code     int
	Enhanced string
	Text     string
}

func (r reply) err(cmd string) *ReplyError {
	return &ReplyError{Command: cmd, Code: r.Code, Enhanced: r.Enhanced, Text: r.Text}
}

// send writes one command line. The caller has checked its arguments;
// a CR, LF or NUL here is still refused.
func (c *Client) send(line string) error {
	if strings.ContainsAny(line, "\r\n\x00") {
		return keep{fmt.Errorf("%w: CR, LF or NUL in a command", ErrInvalidArg)}
	}
	c.show(line)
	if _, err := io.WriteString(c.conn, line+"\r\n"); err != nil {
		return fmt.Errorf("mailsubmit: %w", err)
	}
	return nil
}

// show passes a command line to OnCommand, with AUTH data masked.
func (c *Client) show(line string) {
	if c.opt.OnCommand == nil {
		return
	}
	shown := line
	verb, rest, _ := strings.Cut(line, " ")
	switch {
	case c.inAuth && !strings.HasPrefix(line, "AUTH "):
		shown = "****"
	case strings.EqualFold(verb, "AUTH"):
		mech, _, hasIR := strings.Cut(rest, " ")
		shown = verb + " " + mech
		if hasIR {
			shown += " ****"
		}
	}
	c.opt.OnCommand(shown)
}

// readLine reads one reply line of at most max bytes (negative: no
// limit), without its line end.
func (c *Client) readLine(max int) (string, error) {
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
				return "", fmt.Errorf("mailsubmit: server closed the connection: %w", io.ErrUnexpectedEOF)
			}
			return "", fmt.Errorf("mailsubmit: %w", err)
		}
		line := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
		if c.opt.OnReply != nil {
			// Control characters (terminal escapes from a hostile
			// server) become spaces, so replies are safe to log.
			c.opt.OnReply(printable(line))
		}
		return line, nil
	}
}

// readReply reads one reply, "250-..." lines up to "250 ...". Every line
// must carry the same code (RFC 5321 section 4.2.1).
func (c *Client) readReply() (reply, error) {
	budget := c.maxReply
	var r reply
	var b strings.Builder
	for i := 0; ; i++ {
		l, err := c.readLine(budget)
		if err != nil {
			return reply{}, err
		}
		code, ok := replyCode(l)
		if !ok || len(l) > 3 && l[3] != ' ' && l[3] != '-' || i > 0 && code != r.Code {
			return reply{}, fmt.Errorf("%w: %q", ErrProtocol, truncate(l))
		}
		if budget >= 0 {
			// 32: what an empty line costs us, so many short lines count.
			if budget -= len(l) + 32; budget < 0 {
				return reply{}, fmt.Errorf("%w: reply over %d bytes", ErrTooLarge, c.maxReply)
			}
		}
		r.Code = code
		text := ""
		if len(l) > 4 {
			// Checked raw above; made safe to show here.
			text = printable(l[4:])
		}
		if c.enhanced {
			if enh, rest, ok := enhancedCode(text, code); ok {
				if i == 0 {
					r.Enhanced = enh
				}
				if enh == r.Enhanced {
					text = rest
				}
			}
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(text)
		if len(l) == 3 || l[3] == ' ' {
			r.Text = b.String()
			return r, nil
		}
	}
}

// replyCode parses the three digits that start an SMTP reply: 2 to 5,
// then 0 to 5, then 0 to 9 (RFC 5321 section 4.2).
func replyCode(l string) (int, bool) {
	if len(l) < 3 || l[0] < '2' || l[0] > '5' || l[1] < '0' || l[1] > '5' || l[2] < '0' || l[2] > '9' {
		return 0, false
	}
	return int(l[0]-'0')*100 + int(l[1]-'0')*10 + int(l[2]-'0'), true
}

// enhancedCode splits an RFC 3463 code, "class.subject.detail", from the
// start of text. Its class must match the reply's first digit.
func enhancedCode(text string, code int) (enh, rest string, ok bool) {
	enh, rest, _ = strings.Cut(text, " ")
	parts := strings.Split(enh, ".")
	if len(parts) != 3 || len(parts[0]) != 1 || int(parts[0][0]-'0') != code/100 {
		return "", "", false
	}
	for _, p := range parts[1:] {
		if len(p) < 1 || len(p) > 3 {
			return "", "", false
		}
		for i := 0; i < len(p); i++ {
			if p[i] < '0' || p[i] > '9' {
				return "", "", false
			}
		}
	}
	return enh, rest, true
}

func truncate(s string) string {
	if len(s) > 64 {
		return s[:64] + "..."
	}
	return s
}

func (c *Client) cmd(line string) (reply, error) {
	if err := c.send(line); err != nil {
		return reply{}, err
	}
	return c.readReply()
}

// expect sends line and returns a *ReplyError named verb unless the
// reply has one of the codes.
func (c *Client) expect(verb, line string, codes ...int) (reply, error) {
	r, err := c.cmd(line)
	if err != nil {
		return r, err
	}
	for _, code := range codes {
		if r.Code == code {
			return r, nil
		}
	}
	return r, r.err(verb)
}
