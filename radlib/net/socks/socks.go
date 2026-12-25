// Package socks is a SOCKS4, SOCKS4a, SOCKS5 and SOCKS5h client dialer,
// and a SOCKS5 server ([Server]) for CONNECT without authentication, such
// as a dynamic SSH forward.
//
// A [Dialer] connects to TCP targets through one proxy named by a URL whose
// scheme picks the protocol, as curl and most proxy settings write it:
//
//	socks4://[user@]host[:port]         SOCKS4, names resolved locally (IPv4 only)
//	socks4a://[user@]host[:port]        SOCKS4a, names resolved by the proxy
//	socks5://[user:pass@]host[:port]    SOCKS5 (RFC 1928), names resolved locally
//	socks5h://[user:pass@]host[:port]   SOCKS5, names resolved by the proxy
//
// The port defaults to [DefaultPort]. An address literal target is always
// sent as an address. A socks5 or socks5h URL with user info offers
// username/password authentication (RFC 1929) besides none; a SOCKS4 user
// id is the URL's user name.
//
//	u, _ := url.Parse("socks5h://127.0.0.1:1080")
//	d, err := socks.NewDialer(u, nil)
//	if err != nil {
//		return err
//	}
//	client := &http.Client{Transport: &http.Transport{DialContext: d.DialContext}}
//
// Only CONNECT is supported: no BIND, no UDP ASSOCIATE and no GSSAPI
// authentication. Servers differ in what they take: Dante has SOCKS4 but
// not SOCKS4a (use socks4 or SOCKS5 with it), and OpenSSH's dynamic
// forward closes the connection rather than say why it cannot reach a
// target, so that error matches [ErrHandshake] without being a
// *[ReplyError]. [Server] serves SOCKS5 CONNECT requests and hands each
// target, unresolved, to its Dial function:
//
//	srv := &socks.Server{Dial: sshClient.Dial} // like "ssh -D"
//	ln, err := net.Listen("tcp", "127.0.0.1:1080")
//	...
//	go srv.Serve(ln)
//
// # Security
//
// SOCKS itself is not encrypted: RFC 1929 sends the user name and password
// to the proxy in clear text, and the tunnel carries whatever the caller
// sends through it (use TLS on top for anything private). With socks4 and
// socks5 the target name is resolved locally, so DNS queries do not go
// through the proxy; use socks4a or socks5h to keep them there. Proxy
// replies are read with fixed bounds (at most 262 bytes for a SOCKS5
// connect reply) and the whole setup is bounded by the caller's context.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package socks

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultPort is the proxy port used when the proxy URL has none.
const DefaultPort = 1080

// Errors returned by [NewDialer] and [Dialer.DialContext].
var (
	// ErrUnsupportedScheme is returned by NewDialer for a proxy URL whose
	// scheme is not socks4, socks4a, socks5 or socks5h.
	ErrUnsupportedScheme = errors.New("socks: unsupported proxy scheme")
	// ErrHandshake is matched by every error that comes from the SOCKS
	// exchange itself: a malformed reply, a refused authentication (also
	// ErrAuth), a refused request (also a *[ReplyError]) or a request that
	// cannot be encoded.
	ErrHandshake = errors.New("socks: proxy handshake failed")
	// ErrAuth is matched when the proxy accepts none of the offered
	// authentication methods or refuses the user name and password. Such
	// errors match ErrHandshake too.
	ErrAuth = errors.New("socks: proxy authentication failed")
)

// handshakeError is an error that also matches ErrHandshake.
type handshakeError struct {
	msg  string
	base error // ErrAuth for authentication failures, else nil
}

func (e *handshakeError) Error() string { return e.msg }

func (e *handshakeError) Is(target error) bool { return target == ErrHandshake }

func (e *handshakeError) Unwrap() error { return e.base }

func handshakeErr(format string, args ...any) error {
	return &handshakeError{msg: "socks: " + fmt.Sprintf(format, args...)}
}

func authErr(format string, args ...any) error {
	return &handshakeError{msg: "socks: " + fmt.Sprintf(format, args...), base: ErrAuth}
}

// ReplyError is a connection request the proxy refused. It matches
// [ErrHandshake].
type ReplyError struct {
	// Version is the SOCKS version of the reply: 4 or 5.
	Version int
	// Code is the reply code: for SOCKS5 the REP field of RFC 1928
	// section 6 (1 general failure, 2 not allowed by ruleset, 3 network
	// unreachable, 4 host unreachable, 5 connection refused, 6 TTL
	// expired, 7 command not supported, 8 address type not supported);
	// for SOCKS4 the CD field (0x5b to 0x5d).
	Code int
}

var socks5Replies = [...]string{
	1: "general SOCKS server failure", 2: "connection not allowed by ruleset", 3: "network unreachable",
	4: "host unreachable", 5: "connection refused", 6: "TTL expired", 7: "command not supported",
	8: "address type not supported",
}

var socks4Replies = map[int]string{
	0x5b: "request rejected or failed", 0x5c: "proxy cannot reach the client's identd",
	0x5d: "identd user id does not match",
}

func (e *ReplyError) Error() string {
	var msg string
	if e.Version == 5 && e.Code > 0 && e.Code < len(socks5Replies) {
		msg = socks5Replies[e.Code]
	} else if e.Version == 4 {
		msg = socks4Replies[e.Code]
	}
	if msg == "" {
		msg = "unknown reply"
	}
	return fmt.Sprintf("socks: SOCKS%d proxy refused the connection: %s (0x%02x)", e.Version, msg, e.Code)
}

// Is reports whether target is ErrHandshake.
func (e *ReplyError) Is(target error) bool { return target == ErrHandshake }

// Options are the optional settings of a [Dialer]. Nil or the zero value
// means all defaults.
type Options struct {
	// Dial connects to the proxy itself. Nil means a zero net.Dialer's
	// DialContext. Set it to chain proxies or to bind a local address.
	// The connection needs no deadline support (see
	// [Dialer.DialContext]), but its Close must unblock Read and Write,
	// as net.Conn requires.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// LookupIP resolves target host names for socks4 and socks5, which
	// resolve locally. It has the signature of (*net.Resolver).LookupIP;
	// network is "ip4" for socks4 and for a "tcp4" dial, "ip6" for a
	// "tcp6" dial and "ip" otherwise. The first suitable address is used.
	// Nil means net.DefaultResolver.LookupIP. It is not called for socks4a
	// and socks5h, nor for address literals.
	LookupIP func(ctx context.Context, network, host string) ([]net.IP, error)
}

// Dialer connects to targets through one SOCKS proxy. Make one with
// [NewDialer]. A Dialer is safe for concurrent use; each DialContext makes
// its own proxy connection.
type Dialer struct {
	scheme   string
	addr     string // proxy host:port
	user     string
	pass     string
	hasUser  bool
	dial     func(ctx context.Context, network, addr string) (net.Conn, error)
	lookupIP func(ctx context.Context, network, host string) ([]net.IP, error)
}

// NewDialer returns a Dialer for the proxy URL proxy (see the package
// doc for the schemes, which match case-insensitively). Only the scheme,
// user info, host and port of proxy are used; they and the options are
// copied. It returns an error matching [ErrUnsupportedScheme] for any
// other scheme, and an error for a nil URL, a URL without a host or one
// with a bad port.
func NewDialer(proxy *url.URL, opt *Options) (*Dialer, error) {
	if proxy == nil {
		return nil, errors.New("socks: nil proxy URL")
	}
	scheme := strings.ToLower(proxy.Scheme)
	switch scheme {
	case "socks4", "socks4a", "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("%w %q", ErrUnsupportedScheme, proxy.Scheme)
	}
	host := proxy.Hostname()
	if host == "" {
		return nil, errors.New("socks: proxy URL has no host")
	}
	port := proxy.Port()
	if port == "" {
		port = strconv.Itoa(DefaultPort)
	} else if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return nil, fmt.Errorf("socks: bad proxy port %q", port)
	}
	d := &Dialer{scheme: scheme, addr: net.JoinHostPort(host, port)}
	if proxy.User != nil {
		d.hasUser = true
		d.user = proxy.User.Username()
		d.pass, _ = proxy.User.Password()
	}
	if opt != nil {
		d.dial = opt.Dial
		d.lookupIP = opt.LookupIP
	}
	if d.dial == nil {
		d.dial = new(net.Dialer).DialContext
	}
	if d.lookupIP == nil {
		d.lookupIP = net.DefaultResolver.LookupIP
	}
	return d, nil
}

// DialContext connects to addr (host:port) through the proxy and returns
// the tunnelled connection. network must be "tcp", "tcp4" or "tcp6"; with
// local resolution "tcp4" and "tcp6" pick the target's address family. An
// address literal of the other family is refused with a *[net.AddrError],
// as net.Dialer does (an IPv4-mapped IPv6 address counts as IPv4). It has
// the signature of net/http.Transport's DialContext.
//
// ctx bounds the whole setup (name lookup, proxy connection and
// handshake); once DialContext returns, ctx no longer affects the
// connection. Errors from the SOCKS exchange match [ErrHandshake]; a
// request the proxy refuses with a reply is a *[ReplyError] and a refused
// login matches [ErrAuth]. When ctx ends first the error wraps ctx.Err().
// The end of ctx unblocks a handshake by setting a past deadline on the
// proxy connection, or by closing it if it cannot set deadlines.
func (d *Dialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	switch network {
	case "tcp", "tcp4", "tcp6":
	default:
		return nil, fmt.Errorf("socks: network %q not supported", network)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("socks: %w", err)
	}
	pn, err := strconv.Atoi(port)
	if err != nil || pn < 0 || pn > 65535 {
		return nil, fmt.Errorf("socks: bad port %q", port)
	}
	if strings.Contains(host, "%") {
		// an IPv6 zone means nothing to a proxy, and net.ParseIP refuses it
		return nil, fmt.Errorf("socks: host %q: zones are not supported", host)
	}
	// resolve first, so a failed lookup costs no proxy connection
	var ip net.IP
	if lit := net.ParseIP(host); lit != nil {
		if v4 := lit.To4() != nil; network == "tcp4" && !v4 || network == "tcp6" && v4 {
			return nil, fmt.Errorf("socks: %w", &net.AddrError{Err: "no suitable address found", Addr: host})
		}
		ip = lit
	} else if d.scheme == "socks4" || d.scheme == "socks5" {
		if ip, err = d.resolve(ctx, network, host); err != nil {
			return nil, err
		}
	}
	c, err := d.dial(ctx, "tcp", d.addr)
	if err != nil {
		return nil, fmt.Errorf("socks: connect to proxy %s: %w", d.addr, err)
	}
	// The end of ctx, cancelled or timed out, unblocks the handshake. The
	// deadline is not set on c as well: c's timer could fire before ctx's,
	// and the error would not match ctx.Err(). A connection that refuses
	// deadlines (an SSH channel) is closed instead. That never hits a
	// returned connection: once this function has started, stop reports
	// false and c is not returned.
	stop := context.AfterFunc(ctx, func() {
		if c.SetDeadline(time.Unix(1, 0)) != nil {
			c.Close()
		}
	})
	if d.scheme == "socks4" || d.scheme == "socks4a" {
		err = d.socks4(c, host, ip, pn)
	} else {
		err = d.socks5(c, host, ip, pn)
	}
	if !stop() && err == nil {
		// cancelled just as the handshake finished
		err = ctx.Err()
	}
	if err != nil {
		c.Close()
		if cerr := ctx.Err(); cerr != nil {
			return nil, fmt.Errorf("socks: %w", cerr)
		}
		return nil, err
	}
	c.SetDeadline(time.Time{})
	return c, nil
}

func (d *Dialer) resolve(ctx context.Context, network, host string) (net.IP, error) {
	ipnet := "ip"
	switch {
	case d.scheme == "socks4", network == "tcp4":
		ipnet = "ip4"
	case network == "tcp6":
		ipnet = "ip6"
	}
	ips, err := d.lookupIP(ctx, ipnet, host)
	if err != nil {
		return nil, fmt.Errorf("socks: resolve %s: %w", host, err)
	}
	for _, ip := range ips {
		v4 := ip.To4() != nil
		if (ipnet == "ip4" && !v4) || (ipnet == "ip6" && v4) {
			continue
		}
		return ip, nil
	}
	return nil, fmt.Errorf("socks: no usable address for %s", host)
}

func (d *Dialer) socks4(c net.Conn, host string, ip net.IP, port int) error {
	// both are NUL terminated on the wire
	if strings.IndexByte(host, 0) >= 0 || strings.IndexByte(d.user, 0) >= 0 {
		return handshakeErr("NUL in SOCKS4 host name or user id")
	}
	if ip == nil && host == "" {
		return handshakeErr("SOCKS4a host name empty")
	}
	req := []byte{4, 1, byte(port >> 8), byte(port)}
	if ip != nil {
		ip4 := ip.To4()
		if ip4 == nil {
			return handshakeErr("SOCKS4 cannot reach IPv6 address %s", ip)
		}
		req = append(req, ip4...)
	} else {
		req = append(req, 0, 0, 0, 1) // SOCKS4a: the proxy resolves the name
	}
	req = append(req, d.user...)
	req = append(req, 0)
	if ip == nil {
		req = append(req, host...)
		req = append(req, 0)
	}
	if _, err := c.Write(req); err != nil {
		return fmt.Errorf("socks: %w", err)
	}
	var resp [8]byte
	if _, err := io.ReadFull(c, resp[:]); err != nil {
		return readErr(err)
	}
	if resp[0] != 0 {
		return handshakeErr("bad SOCKS4 reply version %d", resp[0])
	}
	if resp[1] != 0x5a {
		return &ReplyError{Version: 4, Code: int(resp[1])}
	}
	return nil
}

// readErr reports a failed read of a proxy reply. A closed or short
// stream is a handshake error; a timeout or other I/O error is kept as it
// is, so the caller can see it.
func readErr(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return handshakeErr("proxy closed the connection during the handshake")
	}
	return fmt.Errorf("socks: %w", err)
}

func (d *Dialer) socks5(c net.Conn, host string, ip net.IP, port int) error {
	methods := []byte{5, 1, 0}
	if d.hasUser {
		methods = []byte{5, 2, 0, 2}
	}
	if _, err := c.Write(methods); err != nil {
		return fmt.Errorf("socks: %w", err)
	}
	var hs [2]byte
	if _, err := io.ReadFull(c, hs[:]); err != nil {
		return readErr(err)
	}
	if hs[0] != 5 {
		return handshakeErr("bad SOCKS5 reply version %d", hs[0])
	}
	switch hs[1] {
	case 0:
	case 2:
		if !d.hasUser {
			return authErr("proxy chose username/password authentication, which was not offered")
		}
		if len(d.user) > 255 || len(d.pass) > 255 {
			return handshakeErr("SOCKS5 user name or password longer than 255 bytes")
		}
		// RFC 1929 gives ULEN and PLEN as 1-255; an empty user name or
		// password is sent with length 0, as curl does, and most servers
		// accept it.
		b := []byte{1, byte(len(d.user))}
		b = append(b, d.user...)
		b = append(b, byte(len(d.pass)))
		b = append(b, d.pass...)
		if _, err := c.Write(b); err != nil {
			return fmt.Errorf("socks: %w", err)
		}
		if _, err := io.ReadFull(c, hs[:]); err != nil {
			return readErr(err)
		}
		// RFC 1929 says VER is 1; some servers echo 5, so both pass.
		if hs[0] != 1 && hs[0] != 5 {
			return handshakeErr("bad SOCKS5 login reply version %d", hs[0])
		}
		if hs[1] != 0 {
			return authErr("proxy refused the user name and password")
		}
	case 0xff:
		return authErr("proxy accepted none of the offered authentication methods")
	default:
		return authErr("proxy chose authentication method 0x%02x, which was not offered", hs[1])
	}
	req := []byte{5, 1, 0}
	switch {
	case ip == nil:
		if host == "" || len(host) > 255 {
			return handshakeErr("SOCKS5 host name empty or longer than 255 bytes")
		}
		req = append(req, 3, byte(len(host)))
		req = append(req, host...)
	case ip.To4() != nil:
		req = append(req, 1)
		req = append(req, ip.To4()...)
	default:
		req = append(req, 4)
		req = append(req, ip.To16()...)
	}
	req = binary.BigEndian.AppendUint16(req, uint16(port))
	if _, err := c.Write(req); err != nil {
		return fmt.Errorf("socks: %w", err)
	}
	var rh [4]byte
	if _, err := io.ReadFull(c, rh[:]); err != nil {
		return readErr(err)
	}
	if rh[0] != 5 {
		return handshakeErr("bad SOCKS5 reply version %d", rh[0])
	}
	if rh[1] != 0 {
		return &ReplyError{Version: 5, Code: int(rh[1])}
	}
	var skip int
	switch rh[3] {
	case 1:
		skip = 4
	case 4:
		skip = 16
	case 3:
		var l [1]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return readErr(err)
		}
		skip = int(l[0])
	default:
		return handshakeErr("SOCKS5 reply has unknown address type %d", rh[3])
	}
	// the bound address and port: at most 255+2 bytes
	if _, err := io.CopyN(io.Discard, c, int64(skip+2)); err != nil {
		return readErr(err)
	}
	return nil
}
