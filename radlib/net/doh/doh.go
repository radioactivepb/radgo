// Package doh is a DNS-over-HTTPS stub resolver (RFC 8484). It looks up
// addresses and HTTPS/SVCB records (RFC 9460, for HTTP/3 hints and
// Encrypted Client Hello keys), caches answers by TTL, and can stand in for
// the system resolver through a *net.Resolver so that net/http and every
// other net user resolve over HTTPS.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package doh

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/redact"
	"git.radon.win/radon/radgo/radlib/net/dnsmsg"
	rurl "git.radon.win/radon/radgo/radlib/net/url"
)

// Well-known resolvers.
const (
	Cloudflare = "https://cloudflare-dns.com/dns-query"
	Google     = "https://dns.google/dns-query"
	Quad9      = "https://dns.quad9.net/dns-query"
)

const mimeType = "application/dns-message"

// maxMessage is the largest DNS message: its length must fit the 16-bit
// prefix of DNS over TCP (RFC 1035 4.2.2), which NetResolver uses.
const maxMessage = 65535

// Resolver sends DNS queries over HTTPS.
type Resolver struct {
	// URL is the DoH endpoint, such as Cloudflare. Queries use GET with
	// ?dns= (cacheable) unless UsePOST is set.
	URL     string
	UsePOST bool
	// AllowHTTP permits an http:// URL. RFC 8484 requires HTTPS, and
	// without it queries and answers cross the network in clear and can
	// be forged, so Exchange refuses other schemes unless this is set
	// (for a resolver on the same machine, say).
	AllowHTTP bool
	// Client sends the requests. Its transport must not itself resolve
	// through this Resolver; give it Bootstrap addresses or use a plain
	// http.Client. Default: an http.Client whose dialer connects to
	// Bootstrap when set.
	Client *http.Client
	// Bootstrap lists IP addresses for the DoH server's host, so it can be
	// reached without another resolver (for example "1.1.1.1").
	Bootstrap []string
	// Timeout bounds one query. Default 5s.
	Timeout time.Duration
	// CacheSize bounds cached answers. Default 1024; negative disables.
	CacheSize int
	// Now returns the current time. Default time.Now.
	Now func() time.Time

	once   sync.Once
	client *http.Client
	mu     sync.Mutex
	cache  map[cacheKey]cacheEntry
}

type cacheKey struct {
	name  string
	qtype uint16
}

type cacheEntry struct {
	raw     []byte // parsed again on each hit, so callers never share a Message
	expires time.Time
}

func (r *Resolver) init() {
	r.once.Do(func() {
		if r.Timeout <= 0 {
			r.Timeout = 5 * time.Second
		}
		if r.Now == nil {
			r.Now = time.Now
		}
		if r.CacheSize == 0 {
			r.CacheSize = 1024
		}
		r.client = r.Client
		if r.client == nil {
			tr := http.DefaultTransport.(*http.Transport).Clone()
			if len(r.Bootstrap) > 0 {
				boot := append([]string(nil), r.Bootstrap...)
				var d net.Dialer
				tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
					_, port, err := net.SplitHostPort(addr)
					if err != nil {
						return nil, err
					}
					var last error
					for _, ip := range boot {
						c, err := d.DialContext(ctx, network, net.JoinHostPort(ip, port))
						if err == nil {
							return c, nil
						}
						last = err
					}
					return nil, last
				}
			}
			tr.ForceAttemptHTTP2 = true
			r.client = &http.Client{Transport: tr}
		}
	})
}

// Error is a DNS-level failure.
type Error struct {
	Name     string
	RCode    int
	NotFound bool // NXDOMAIN
}

// Error returns the error message.
func (e *Error) Error() string {
	if e.NotFound {
		return "doh: no such host " + e.Name
	}
	return fmt.Sprintf("doh: lookup %s failed with rcode %d", e.Name, e.RCode)
}

// Exchange sends a DNS message and returns the response bytes. The
// message ID is sent as 0 (RFC 8484 4.1) and restored in the response.
// It fails if the server does not answer 200 with Content-Type
// application/dns-message, or if the response is shorter than a DNS
// header or longer than 65535 bytes, the largest DNS message. The
// returned slice is the caller's. Exchange is safe for concurrent use.
func (r *Resolver) Exchange(ctx context.Context, msg []byte) ([]byte, error) {
	r.init()
	if len(msg) < 12 {
		return nil, errors.New("doh: message too short")
	}
	if u, err := redact.Parse(r.URL); err != nil {
		return nil, err
	} else if !strings.EqualFold(u.Scheme, "https") && !(r.AllowHTTP && strings.EqualFold(u.Scheme, "http")) {
		return nil, fmt.Errorf("doh: %s URL refused: DNS over HTTPS needs https (see Resolver.AllowHTTP)", u.Scheme)
	}
	id := binary.BigEndian.Uint16(msg)
	q := append([]byte(nil), msg...)
	binary.BigEndian.PutUint16(q, 0)
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	var req *http.Request
	var err error
	if r.UsePOST {
		req, err = http.NewRequestWithContext(ctx, "POST", r.URL, bytes.NewReader(q))
		if err == nil {
			req.Header.Set("Content-Type", mimeType)
		}
	} else {
		u, perr := url.Parse(r.URL)
		if perr != nil {
			return nil, perr
		}
		vals := u.Query()
		vals.Set("dns", base64.RawURLEncoding.EncodeToString(q))
		u.RawQuery = vals.Encode()
		req, err = http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	}
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", mimeType)
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("doh: server returned %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(strings.ToLower(ct), mimeType) {
		return nil, fmt.Errorf("doh: unexpected content type %q", ct)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMessage+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxMessage {
		return nil, errors.New("doh: response longer than a DNS message")
	}
	if len(body) < 12 {
		return nil, errors.New("doh: response too short")
	}
	binary.BigEndian.PutUint16(body, id)
	return body, nil
}

// Query looks up records of qtype for name and returns the parsed
// response, using the cache. A name with non-ASCII characters is converted
// to its A-label form (UTS #46, as browsers do) before it is sent. Each
// call returns its own Message, which the caller may modify.
func (r *Resolver) Query(ctx context.Context, name string, qtype uint16) (*dnsmsg.Message, error) {
	r.init()
	name, err := queryName(name)
	if err != nil {
		return nil, err
	}
	k := cacheKey{name, qtype}
	now := r.Now()
	if r.CacheSize > 0 {
		r.mu.Lock()
		e, ok := r.cache[k]
		r.mu.Unlock()
		if ok && now.Before(e.expires) {
			// Parsed messages point into their input: give each its own copy.
			if m, err := dnsmsg.Parse(bytes.Clone(e.raw)); err == nil {
				return m, nil
			}
		}
	}
	q, err := dnsmsg.QueryEDNS(0, name, qtype, 4096, 128)
	if err != nil {
		return nil, err
	}
	raw, err := r.Exchange(ctx, q)
	if err != nil {
		return nil, err
	}
	m, err := dnsmsg.Parse(raw)
	if err != nil {
		return nil, err
	}
	if !m.Response || !strings.EqualFold(strings.TrimSuffix(m.Question, "."), name) || m.QType != qtype {
		return nil, errors.New("doh: response does not match the question")
	}
	if m.Truncate {
		return nil, errors.New("doh: truncated response")
	}
	if r.CacheSize > 0 {
		ttl := ttlOf(m)
		if ttl > 0 {
			r.mu.Lock()
			if r.cache == nil {
				r.cache = map[cacheKey]cacheEntry{}
			}
			if len(r.cache) >= r.CacheSize {
				for ck, e := range r.cache {
					if !now.Before(e.expires) || len(r.cache) >= r.CacheSize {
						delete(r.cache, ck)
					}
					if len(r.cache) < r.CacheSize*3/4 {
						break
					}
				}
			}
			r.cache[k] = cacheEntry{bytes.Clone(raw), now.Add(ttl)}
			r.mu.Unlock()
		}
	}
	return m, nil
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// ttlOf returns how long a response may be cached: the smallest answer
// TTL, or the negative TTL for empty answers; capped at a day.
func ttlOf(m *dnsmsg.Message) time.Duration {
	if m.RCode != dnsmsg.RCodeSuccess && m.RCode != dnsmsg.RCodeNXDomain {
		return 0
	}
	var ttl uint32
	if len(m.Answers) == 0 {
		ttl = m.NegativeTTL
	} else {
		ttl = m.Answers[0].TTL
		for _, a := range m.Answers[1:] {
			ttl = min(ttl, a.TTL)
		}
	}
	return min(time.Duration(ttl)*time.Second, 24*time.Hour)
}

// queryName returns name as it is sent: without a trailing dot, in A-label
// form and lower case.
func queryName(name string) (string, error) {
	name = strings.TrimSuffix(name, ".")
	if !isASCII(name) {
		a, err := rurl.DomainToASCII(name, false)
		if err != nil {
			return "", fmt.Errorf("doh: invalid name %q: %w", name, err)
		}
		name = a
	}
	return strings.ToLower(name), nil
}

func check(name string, m *dnsmsg.Message) error {
	switch m.RCode {
	case dnsmsg.RCodeSuccess:
		return nil
	case dnsmsg.RCodeNXDomain:
		return &Error{Name: name, RCode: m.RCode, NotFound: true}
	}
	return &Error{Name: name, RCode: m.RCode}
}

// LookupIP returns the IPv4 and IPv6 addresses of host, querying A and
// AAAA in parallel. IPv6 addresses come first, as RFC 6724 usually
// prefers them.
func (r *Resolver) LookupIP(ctx context.Context, host string) ([]net.IP, error) {
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		return []net.IP{ip}, nil
	}
	// Match answers against the name that is sent (the A-label for an
	// internationalized name), not the caller's spelling.
	qname, err := queryName(host)
	if err != nil {
		return nil, err
	}
	type res struct {
		ips []net.IP
		err error
	}
	ch := make(chan res, 2)
	for _, qt := range []uint16{dnsmsg.TypeAAAA, dnsmsg.TypeA} {
		go func(qt uint16) {
			m, err := r.Query(ctx, qname, qt)
			if err == nil {
				err = check(host, m)
			}
			if err != nil {
				ch <- res{err: err}
				return
			}
			ch <- res{ips: m.Addresses(qname)}
		}(qt)
	}
	var v6, v4 []net.IP
	var firstErr error
	for i := 0; i < 2; i++ {
		x := <-ch
		if x.err != nil {
			if firstErr == nil {
				firstErr = x.err
			}
			continue
		}
		for _, ip := range x.ips {
			if ip.To4() != nil {
				v4 = append(v4, ip)
			} else {
				v6 = append(v6, ip)
			}
		}
	}
	out := append(v6, v4...)
	if len(out) == 0 {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, &Error{Name: host, NotFound: true}
	}
	return out, nil
}

// LookupHTTPS returns the HTTPS records of host (RFC 9460), following
// CNAMEs within the answer, sorted by priority. Alias-mode records
// (priority 0) are followed up to 8 times. An empty result is not an
// error.
func (r *Resolver) LookupHTTPS(ctx context.Context, host string) ([]dnsmsg.SVCB, error) {
	name := host
	for hops := 0; hops < 8; hops++ {
		m, err := r.Query(ctx, name, dnsmsg.TypeHTTPS)
		if err != nil {
			return nil, err
		}
		if err := check(name, m); err != nil {
			var de *Error
			if errors.As(err, &de) && de.NotFound {
				return nil, nil
			}
			return nil, err
		}
		var out []dnsmsg.SVCB
		var alias string
		for _, rr := range m.Answers {
			if rr.SVCB == nil {
				continue
			}
			if rr.SVCB.Priority == 0 {
				alias = rr.SVCB.Target
				continue
			}
			out = append(out, *rr.SVCB)
		}
		if len(out) > 0 || alias == "" || alias == "." {
			sortSVCB(out)
			return out, nil
		}
		name = alias
	}
	return nil, errors.New("doh: HTTPS alias chain too long")
}

func sortSVCB(s []dnsmsg.SVCB) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j].Priority < s[j-1].Priority; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// NetResolver returns a *net.Resolver that sends every query of Go's
// built-in resolver over this DoH resolver. Use it in net.Dialer.Resolver
// to make an http.Transport resolve over HTTPS. Keep the DoH client's own
// connections off it (see Bootstrap).
func (r *Resolver) NetResolver() *net.Resolver {
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return &streamConn{r: r, ctx: ctx}, nil
		},
	}
}

// streamConn speaks DNS over TCP framing (2-byte length prefix) to Go's
// resolver and answers each query with a DoH exchange.
type streamConn struct {
	r        *Resolver
	ctx      context.Context
	mu       sync.Mutex
	in       []byte
	out      bytes.Buffer
	deadline time.Time
	closed   bool
}

func (c *streamConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return 0, net.ErrClosed
	}
	c.in = append(c.in, p...)
	var msgs [][]byte
	for len(c.in) >= 2 {
		n := int(binary.BigEndian.Uint16(c.in))
		if len(c.in) < 2+n {
			break
		}
		if n >= 12 { // shorter than a DNS header: nothing to answer
			msgs = append(msgs, append([]byte(nil), c.in[2:2+n]...))
		}
		c.in = c.in[2+n:]
	}
	dl := c.deadline
	c.mu.Unlock()
	for _, m := range msgs {
		ctx := c.ctx
		var cancel context.CancelFunc = func() {}
		if !dl.IsZero() {
			ctx, cancel = context.WithDeadline(ctx, dl)
		}
		resp, err := c.r.Exchange(ctx, m)
		cancel()
		if err != nil {
			// SERVFAIL lets the Go resolver report a temporary error.
			resp = servfail(m)
		}
		c.mu.Lock()
		var l [2]byte
		binary.BigEndian.PutUint16(l[:], uint16(len(resp)))
		c.out.Write(l[:])
		c.out.Write(resp)
		c.mu.Unlock()
	}
	return len(p), nil
}

func servfail(q []byte) []byte {
	r := append([]byte(nil), q...)
	r[2] |= 0x80 // QR
	r[3] = r[3]&0xf0 | dnsmsg.RCodeServFail
	// Keep the question; drop the rest.
	binary.BigEndian.PutUint16(r[6:], 0)
	binary.BigEndian.PutUint16(r[8:], 0)
	binary.BigEndian.PutUint16(r[10:], 0)
	if m, err := dnsmsg.Parse(q); err == nil && m.Question != "" {
		end := 12
		for end < len(r) && r[end] != 0 {
			end += int(r[end]) + 1
		}
		if end+5 <= len(r) {
			r = r[:end+5]
		}
	}
	return r
}

func (c *streamConn) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.out.Len() == 0 {
		if c.closed {
			return 0, net.ErrClosed
		}
		return 0, io.EOF
	}
	return c.out.Read(p)
}

func (c *streamConn) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	return nil
}

func (c *streamConn) LocalAddr() net.Addr  { return dohAddr{} }
func (c *streamConn) RemoteAddr() net.Addr { return dohAddr{} }

func (c *streamConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	c.deadline = t
	c.mu.Unlock()
	return nil
}
func (c *streamConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *streamConn) SetWriteDeadline(t time.Time) error { return c.SetDeadline(t) }

type dohAddr struct{}

func (dohAddr) Network() string { return "doh" }
func (dohAddr) String() string  { return "doh" }
