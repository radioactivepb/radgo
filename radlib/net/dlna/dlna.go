package dlna

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

var (
	// ErrForeign is matched by the error for an address on another machine
	// than the device that it belongs to, and for one that isn't http or
	// https.
	ErrForeign = errors.New("dlna: an address that doesn't belong to the device")
	// ErrTooLarge is matched by the error for an answer over a limit.
	ErrTooLarge = errors.New("dlna: too large")
	// ErrUnsupported is matched by the error for what a device can't do. It
	// matches errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("dlna: the device can't do this")
	// ErrNotDevice is matched by the error for a description that has no
	// media server, or no renderer, as asked.
	ErrNotDevice = errors.New("dlna: not such a device")
)

// Options are for Find, OpenServer and OpenRenderer. A nil *Options means all
// defaults.
type Options struct {
	// Wait is how long Find listens for answers. Zero means 3 seconds.
	Wait time.Duration
	// Interfaces are the network interfaces that Find asks on. Nil means
	// all that are up and can multicast.
	Interfaces []net.Interface
	// Client makes the requests; nil means a client of the package, which
	// uses no proxy and looks a device's name up once, when it is opened.
	// Of a Client, the Transport, Timeout and Jar are used, and its
	// redirects are limited as Device.Client says; how often a name is
	// looked up is then the Transport's affair.
	Client *http.Client
	// AnyHost also accepts films, pictures and subtitles on other machines
	// than the one that lists them.
	AnyHost bool

	// For tests: where to search, and from which local address.
	group string
	local []net.IP
}

// Icon is a picture of a device.
type Icon struct {
	URL, MIME     string
	Width, Height int
}

// Device is what a media server and a renderer have in common.
type Device struct {
	ID           string // the UDN, the same from one search to the next
	Name         string // what its owner called it
	Manufacturer string
	Model        string
	Location     string // the address of its description, for OpenServer and OpenRenderer
	Icons        []Icon

	guard  *guard
	client *http.Client // what Client returns
	own    *http.Client // for commands, which stay on the device also with AnyHost
}

// Client returns an HTTP client that only reaches the device's machine (unless
// Options.AnyHost is set), for the addresses that the device gives: in
// particular for media/player/remote's Options.Client.
func (d *Device) Client() *http.Client { return d.client }

// DefaultMaxFetch is how much Fetch reads at most.
const DefaultMaxFetch = 16 << 20

// Fetch reads a small file that the device names, such as a Cover or an Icon.
// An answer of more than max bytes is an error; zero means DefaultMaxFetch.
func (d *Device) Fetch(ctx context.Context, address string, max int64) ([]byte, error) {
	if max <= 0 {
		max = DefaultMaxFetch
	}
	return get(ctx, d.client, address, max)
}

func get(ctx context.Context, c *http.Client, address string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, fmt.Errorf("dlna: %w", err)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("dlna: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("dlna: %s answers %s", req.URL.Host, resp.Status)
	}
	return readMax(resp.Body, max)
}

func readMax(r io.Reader, max int64) ([]byte, error) {
	n := max
	if n < 1<<62 {
		n++
	}
	data, err := io.ReadAll(io.LimitReader(r, n))
	if err != nil {
		return nil, fmt.Errorf("dlna: %w", err)
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("%w: more than %d bytes", ErrTooLarge, max)
	}
	return data, nil
}

// guard is the RoundTripper of a device: it lets requests only to the device's
// own machine, and so also redirects.
type guard struct {
	hosts map[string]bool // lower case host names and addresses, without port
	any   bool
	next  http.RoundTripper
}

// transport is what a device's requests go through without Options.Client. A
// proxy for the internet is no way into a home network.
var transport = func() *http.Transport {
	t := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		DisableCompression:    true, // files are asked for in parts
	}
	return t
}()

// pinned returns a transport that connects to the device's name only at the
// addresses that the name had when the device was opened. Without anyHost,
// every name that gets here is that one, however it is spelled.
func pinned(name string, ips []net.IPAddr, anyHost bool) *http.Transport {
	t := transport.Clone()
	dial := transport.DialContext
	t.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		number, _, _ := strings.Cut(host, "%")
		if err != nil || net.ParseIP(number) != nil || anyHost && hostKey(host) != name {
			return dial(ctx, network, address)
		}
		err = fmt.Errorf("%w: no address for %s", ErrForeign, host)
		for _, ip := range ips {
			var c net.Conn
			if c, err = dial(ctx, network, net.JoinHostPort(ip.String(), port)); err == nil {
				return c, nil
			}
		}
		return nil, err
	}
	return t
}

func hostKey(h string) string {
	if a := net.ParseIP(h); a != nil {
		return a.String()
	}
	return strings.ToLower(strings.TrimSuffix(h, "."))
}

// check reports whether u may be asked for; own limits it to the device's
// machine also with AnyHost.
func (g *guard) check(u *url.URL, own bool) error {
	if u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ErrForeign
	}
	if (own || !g.any) && !g.hosts[hostKey(u.Hostname())] {
		return ErrForeign
	}
	return nil
}

func (g *guard) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := g.check(r.URL, false); err != nil {
		if r.Body != nil {
			r.Body.Close()
		}
		return nil, fmt.Errorf("%w: %s", err, r.URL.Redacted())
	}
	resp, err := g.next.RoundTrip(r)
	// MiniDLNA refuses a part that ends past the file, where the standard
	// says to send what there is. The first block of a file under a
	// megabyte is asked for so, and the file could then not be sought in.
	if err == nil && resp.StatusCode == http.StatusRequestedRangeNotSatisfiable &&
		r.Method == http.MethodGet && strings.HasPrefix(r.Header.Get("Range"), "bytes=0-") &&
		r.Header.Get("Range") != "bytes=0-" {
		resp.Body.Close()
		again := r.Clone(r.Context())
		again.Header.Set("Range", "bytes=0-")
		return g.next.RoundTrip(again)
	}
	return resp, err
}

// newDevice returns the guard and clients of a device described at loc.
func newDevice(ctx context.Context, loc *url.URL, o *Options) Device {
	g := &guard{hosts: map[string]bool{}, any: o.AnyHost, next: transport}
	host := loc.Hostname()
	g.hosts[hostKey(host)] = true
	if net.ParseIP(host) == nil && !strings.Contains(host, "%") {
		// A device asked for by name gives its addresses by number. And
		// who controls the name must not move it elsewhere later.
		ips, _ := net.DefaultResolver.LookupIPAddr(ctx, host)
		for _, ip := range ips {
			g.hosts[hostKey(ip.IP.String())] = true
		}
		g.next = pinned(hostKey(host), ips, o.AnyHost)
	}
	c := &http.Client{}
	if o.Client != nil {
		if o.Client.Transport != nil {
			g.next = o.Client.Transport
		} else {
			g.next = http.DefaultTransport
		}
		c.Timeout, c.Jar = o.Client.Timeout, o.Client.Jar
	}
	c.Transport = g
	own := *c
	stays := *g
	stays.any = false
	own.Transport = &stays
	return Device{Location: loc.String(), guard: g, client: c, own: &own}
}

const maxAddress = 4096

// address resolves ref against base and returns it if it may be used, else "".
func (g *guard) address(base *url.URL, ref string, own bool) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || len(ref) > maxAddress {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	if base != nil {
		u = base.ResolveReference(u)
	}
	if g.check(u, own) != nil {
		return ""
	}
	return u.String()
}

const maxText = 1024

// clean makes a stranger's text fit to show: one line, no control or
// direction characters, not endless.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case unicode.IsControl(r), r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) > maxText {
		n := maxText
		for !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n]
	}
	return s
}

// number reads a whole number of zero or more; anything else is 0.
func number(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
