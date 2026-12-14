// Package socks is a SOCKS4, SOCKS4a, SOCKS5 and SOCKS5h client dialer,
// contributed from gurl (radon/gurl socks.go).
//
//	u, _ := url.Parse("socks5h://user:pass@127.0.0.1:1080")
//	d := &socks.Dialer{Proxy: u}
//	tr := &http.Transport{DialContext: d.DialContext}
//
// Plain socks4 and socks5 resolve the target name locally; socks4a and
// socks5h let the proxy resolve it, as curl does. Under socks5h an
// address literal is still sent as an address.
//
// # Status
//
// Experimental: handed over from gurl as-is (radon/radlib-go#52). The API
// will be reworked to API.md before 2.0. Tested against an in-process
// fake proxy only.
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

// ErrHandshake is wrapped by every error that comes from the SOCKS
// exchange itself (rejection, bad reply, unsupported method). gurl maps
// it to curl exit code 97.
var ErrHandshake = errors.New("socks: proxy handshake failed")

// Dialer connects to targets through the SOCKS proxy in Proxy.
type Dialer struct {
	// Proxy is the proxy URL. Its scheme is socks4, socks4a, socks5 or
	// socks5h (anything else is treated as socks5); its user info, when
	// set, is sent as the SOCKS4 user id or SOCKS5 user/password.
	Proxy *url.URL
	// Dial connects to the proxy. Nil means a net.Dialer.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// Resolve looks up a target name for socks4 and socks5. Nil means
	// net.DefaultResolver.
	Resolve func(ctx context.Context, host string) ([]net.IP, error)
	// Timeout bounds the handshake when ctx has no deadline. Zero means
	// no bound other than ctx being cancelled.
	Timeout time.Duration
	// OnInfo, when set, receives a line once the tunnel is up.
	OnInfo func(msg string)
}

func handshakeErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrHandshake, fmt.Sprintf(format, args...))
}

// DialContext connects to addr (host:port) through the proxy. network
// must be a tcp network.
func (d *Dialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	switch network {
	case "tcp", "tcp4", "tcp6":
	default:
		return nil, fmt.Errorf("socks: network %q not supported", network)
	}
	if d.Proxy == nil {
		return nil, errors.New("socks: no proxy URL")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("socks: %w", err)
	}
	pn, err := strconv.Atoi(port)
	if err != nil || pn < 0 || pn > 65535 {
		return nil, errors.New("socks: bad port " + port)
	}
	proxy := d.Proxy
	pp := proxy.Port()
	if pp == "" {
		pp = "1080"
	}
	paddr := net.JoinHostPort(proxy.Hostname(), pp)
	dial := d.Dial
	if dial == nil {
		dial = (&net.Dialer{Timeout: d.Timeout}).DialContext
	}
	c, err := dial(ctx, "tcp", paddr)
	if err != nil {
		return nil, err
	}
	if dl, ok := ctx.Deadline(); ok {
		c.SetDeadline(dl)
	} else if d.Timeout > 0 {
		c.SetDeadline(time.Now().Add(d.Timeout))
	}
	// a cancelled ctx unblocks the handshake too
	stop := context.AfterFunc(ctx, func() { c.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	scheme := strings.ToLower(proxy.Scheme)
	remoteResolve := scheme == "socks5h" || scheme == "socks4a"
	var ip net.IP
	if lit := net.ParseIP(strings.Trim(host, "[]")); lit != nil && scheme == "socks5h" {
		ip = lit
	} else if !remoteResolve {
		ips, err := d.resolve(ctx, host)
		if err != nil {
			c.Close()
			return nil, err
		}
		ip = ips[0]
		if scheme == "socks4" {
			for _, cand := range ips {
				if cand.To4() != nil {
					ip = cand
					break
				}
			}
		}
	}
	switch scheme {
	case "socks4", "socks4a":
		err = socks4(c, proxy, host, ip, pn)
	default:
		err = socks5(c, proxy, host, ip, pn)
	}
	if err != nil {
		c.Close()
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return nil, err
	}
	if !stop() {
		// cancelled just as the handshake finished
		c.Close()
		return nil, ctx.Err()
	}
	c.SetDeadline(time.Time{})
	if d.OnInfo != nil {
		d.OnInfo(fmt.Sprintf("SOCKS: connected to %s:%s through %s", host, port, paddr))
	}
	return c, nil
}

func (d *Dialer) resolve(ctx context.Context, host string) ([]net.IP, error) {
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		return []net.IP{ip}, nil
	}
	var ips []net.IP
	var err error
	if d.Resolve != nil {
		ips, err = d.Resolve(ctx, host)
	} else {
		ips, err = net.DefaultResolver.LookupIP(ctx, "ip", host)
	}
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, errors.New("socks: no addresses for " + host)
	}
	return ips, nil
}

func socks4(c net.Conn, proxy *url.URL, host string, ip net.IP, port int) error {
	// both are NUL terminated on the wire
	if strings.ContainsRune(host, 0) || (proxy.User != nil && strings.ContainsRune(proxy.User.Username(), 0)) {
		return handshakeErr("SOCKS4: NUL in host name or user id")
	}
	req := []byte{4, 1, byte(port >> 8), byte(port)}
	if ip != nil {
		ip4 := ip.To4()
		if ip4 == nil {
			return handshakeErr("SOCKS4 connection to %s not supported (IPv6)", ip)
		}
		req = append(req, ip4...)
	} else {
		req = append(req, 0, 0, 0, 1)
	}
	if proxy.User != nil {
		req = append(req, proxy.User.Username()...)
	}
	req = append(req, 0)
	if ip == nil {
		req = append(req, host...)
		req = append(req, 0)
	}
	if _, err := c.Write(req); err != nil {
		return err
	}
	var resp [8]byte
	if _, err := io.ReadFull(c, resp[:]); err != nil {
		return handshakeErr("Failed to receive SOCKS4 connect request ack.")
	}
	if resp[1] != 0x5a {
		return handshakeErr("SOCKS4 connection to %s:%d was rejected (0x%02x)", host, port, resp[1])
	}
	return nil
}

var socks5Errors = map[byte]string{
	1: "General server failure", 2: "Connection not allowed by ruleset", 3: "Network unreachable",
	4: "Host unreachable", 5: "Connection refused", 6: "TTL expired", 7: "Command not supported",
	8: "Address type not supported",
}

func socks5(c net.Conn, proxy *url.URL, host string, ip net.IP, port int) error {
	methods := []byte{0}
	if proxy.User != nil {
		methods = []byte{0, 2}
	}
	if _, err := c.Write(append([]byte{5, byte(len(methods))}, methods...)); err != nil {
		return err
	}
	var hs [2]byte
	if _, err := io.ReadFull(c, hs[:]); err != nil {
		return handshakeErr("Unable to receive initial SOCKS5 response.")
	}
	if hs[0] != 5 {
		return handshakeErr("Received invalid version in initial SOCKS5 response.")
	}
	switch hs[1] {
	case 0:
	case 2:
		if proxy.User == nil {
			return handshakeErr("No authentication method was acceptable.")
		}
		user := proxy.User.Username()
		pass, _ := proxy.User.Password()
		if len(user) > 255 || len(pass) > 255 {
			return handshakeErr("SOCKS5 user name or password too long")
		}
		b := []byte{1, byte(len(user))}
		b = append(b, user...)
		b = append(b, byte(len(pass)))
		b = append(b, pass...)
		if _, err := c.Write(b); err != nil {
			return err
		}
		if _, err := io.ReadFull(c, hs[:]); err != nil || hs[1] != 0 {
			return handshakeErr("User was rejected by the SOCKS5 server (%d %d).", hs[0], hs[1])
		}
	default:
		return handshakeErr("No authentication method was acceptable.")
	}
	req := []byte{5, 1, 0}
	switch {
	case ip == nil:
		if len(host) > 255 {
			return handshakeErr("SOCKS5: host name too long")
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
		return err
	}
	var rh [4]byte
	if _, err := io.ReadFull(c, rh[:]); err != nil {
		return handshakeErr("Failed to receive SOCKS5 connect request ack.")
	}
	if rh[1] != 0 {
		msg := socks5Errors[rh[1]]
		if msg == "" {
			msg = "unknown error"
		}
		return handshakeErr("Can't complete SOCKS5 connection to %s. (%d) %s", host, rh[1], msg)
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
			return handshakeErr("Failed to receive SOCKS5 connect request ack.")
		}
		skip = int(l[0])
	default:
		return handshakeErr("SOCKS5 reply has unknown address type")
	}
	if _, err := io.CopyN(io.Discard, c, int64(skip+2)); err != nil {
		return handshakeErr("Failed to receive SOCKS5 connect request ack.")
	}
	return nil
}
