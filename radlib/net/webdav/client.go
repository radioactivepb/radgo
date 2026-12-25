package webdav

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/net/idna"
	"git.radon.win/radon/radgo/radlib/net/psl"
)

// Defaults for the limits in Options.
const (
	// DefaultMaxResponseSize is the default limit on the bytes of one XML
	// response body: 64 MiB.
	DefaultMaxResponseSize = 64 << 20
	// DefaultMaxResponses is the default limit on DAV:response elements
	// in one multistatus.
	DefaultMaxResponses = 100000
	// DefaultMaxPropSize is the default limit on the bytes of one
	// property value: 16 MiB.
	DefaultMaxPropSize = 16 << 20
	// DefaultMaxDepth is the default limit on XML nesting.
	DefaultMaxDepth = 64
	// DefaultMaxRedirects is the default limit on redirects followed for
	// one request.
	DefaultMaxRedirects = 10
	// DefaultFSTimeout is how long an FS call waits for response headers
	// by default.
	DefaultFSTimeout = 60 * time.Second
)

// Options configures a Client. A nil *Options means all defaults.
type Options struct {
	// Client sends the requests. Nil means http.DefaultClient. New copies
	// it; its CheckRedirect is not used, because the Client follows
	// redirects itself (net/http turns a redirected PROPFIND into a GET).
	// Its Transport may add authentication of its own, such as an
	// auth/oauth2.Transport for a bearer token.
	Client *http.Client
	// Username and Password are sent with HTTP Basic authentication on
	// every request the credential rule allows (see the package doc).
	// An empty Username means no Basic authentication.
	Username, Password string
	// AllowInsecureAuth allows credentials over plain http to a host
	// other than loopback. False means New returns ErrInsecureAuth for
	// such an endpoint, and Do for a request with its own credentials.
	AllowInsecureAuth bool
	// LimitAuthToEndpoint sends credentials only to the endpoint and to
	// paths below it on the same origin, so another user's folder on the
	// server, or another host of the same site, never gets them. False
	// means the wider rule in the package doc, which iCloud needs. With
	// true, requests elsewhere are still sent, without credentials, so
	// the endpoint must hold everything the app uses: for CalDAV and
	// CardDAV the principal and the home set too, such as
	// "https://cloud.example.com/remote.php/dav/". New in 0.3.
	LimitAuthToEndpoint bool
	// Header holds extra fields for every request, such as User-Agent.
	// Authorization, Cookie and Proxy-Authorization here are credentials:
	// they follow the same rule as Username and Password. Nil means none.
	// They all go to the WebDAV server: for an https endpoint a proxy
	// never sees Proxy-Authorization set here, so put proxy credentials
	// in the Transport (its Proxy URL or ProxyConnectHeader) instead.
	Header http.Header
	// MaxResponseSize is the most bytes of one XML response body. Zero
	// means DefaultMaxResponseSize; a negative value means no limit.
	MaxResponseSize int64
	// MaxResponses is the most DAV:response elements in one multistatus,
	// and also the most DAV:href elements in it and the most failed
	// entries a MultiStatusError holds. A multistatus may hold ten times
	// as many properties, and at least a million. Zero means
	// DefaultMaxResponses; a negative value means no limit.
	MaxResponses int
	// MaxPropSize is the most bytes of one property value. Zero means
	// DefaultMaxPropSize; a negative value means no limit.
	MaxPropSize int
	// MaxDepth is the deepest XML nesting read. Zero means
	// DefaultMaxDepth; a negative value means no limit.
	MaxDepth int
	// MaxRedirects is the most redirects followed for one request. Zero
	// means DefaultMaxRedirects; a negative value means redirects are not
	// followed (the 3xx comes back as a *StatusError).
	MaxRedirects int
	// FSTimeout is how long each FS call waits for response headers.
	// Reading a file's body is not timed. Zero means DefaultFSTimeout; a
	// negative value means no timeout.
	FSTimeout time.Duration

	resolver resolver // tests: DNS for DiscoverService
}

// Client talks to one WebDAV server. Create it with New. It is safe for
// concurrent use and holds no connections of its own (they belong to
// the http.Client), so it needs no Close.
type Client struct {
	hc           http.Client
	endpoint     *url.URL
	user, pass   string
	header       http.Header // non-credential fields
	credHeader   http.Header // credential fields from Options.Header
	lim          limits
	maxRedirects int
	fsTimeout    time.Duration
	insecureOK   bool
	limitAuth    bool // Options.LimitAuthToEndpoint
}

// New returns a Client for the collection at endpoint, an http or https
// URL such as "https://cloud.example.com/remote.php/dav/files/me/". A
// missing final "/" is added. New does no I/O.
//
// It returns an error wrapping ErrInsecureAuth when credentials
// (Username, or a credential field in Header) would go over plain http
// to a host other than loopback and AllowInsecureAuth is false.
func New(endpoint string, opt *Options) (*Client, error) {
	u, err := parseURL(endpoint)
	if err != nil {
		return nil, fmt.Errorf("webdav: endpoint: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("webdav: endpoint %q is not an http or https URL", redactRef(endpoint))
	}
	if u.User != nil {
		return nil, errors.New("webdav: endpoint must not hold credentials; use Options.Username and Password")
	}
	if !rawSegmentsOK(endpoint) || !plainPath(u) {
		return nil, fmt.Errorf("webdav: endpoint %q has an encoded \"/\" or a dot segment", redactRef(endpoint))
	}
	u.Fragment, u.RawFragment, u.RawQuery = "", "", ""
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	if u.Host, err = asciiHost(u.Host); err != nil {
		return nil, fmt.Errorf("webdav: endpoint %q: %w", redactRef(endpoint), err)
	}
	if u.Path == "" {
		u.Path = "/"
	}
	if !strings.HasSuffix(u.Path, "/") {
		u.Path += "/"
		if u.RawPath != "" {
			u.RawPath += "/"
		}
	}
	var o Options
	if opt != nil {
		o = *opt
	}
	c := &Client{endpoint: u, user: o.Username, pass: o.Password, insecureOK: o.AllowInsecureAuth, limitAuth: o.LimitAuthToEndpoint}
	if o.Client != nil {
		c.hc = *o.Client
	} else {
		c.hc = *http.DefaultClient
	}
	c.hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.header = http.Header{}
	c.credHeader = http.Header{}
	for k, v := range o.Header {
		k = http.CanonicalHeaderKey(k)
		if isCredentialHeader(k) {
			c.credHeader[k] = append([]string(nil), v...)
		} else {
			c.header[k] = append([]string(nil), v...)
		}
	}
	c.lim = limits{
		body:      pick64(o.MaxResponseSize, DefaultMaxResponseSize),
		responses: pick(o.MaxResponses, DefaultMaxResponses),
		prop:      pick(o.MaxPropSize, DefaultMaxPropSize),
		depth:     pick(o.MaxDepth, DefaultMaxDepth),
	}
	c.maxRedirects = pick(o.MaxRedirects, DefaultMaxRedirects)
	c.fsTimeout = o.FSTimeout
	if c.fsTimeout == 0 {
		c.fsTimeout = DefaultFSTimeout
	}
	if (c.user != "" || len(c.credHeader) > 0) && u.Scheme == "http" && !isLoopback(u.Hostname()) && !o.AllowInsecureAuth {
		return nil, fmt.Errorf("%w: %s", ErrInsecureAuth, u.Redacted())
	}
	return c, nil
}

func pick(v, def int) int {
	if v == 0 {
		return def
	}
	if v < 0 {
		return -1
	}
	return v
}

func pick64(v, def int64) int64 {
	if v == 0 {
		return def
	}
	if v < 0 {
		return -1
	}
	return v
}

// isCredentialHeader reports whether k, in any case, names a header that
// carries credentials.
func isCredentialHeader(k string) bool {
	k = http.CanonicalHeaderKey(k)
	return k == "Authorization" || k == "Cookie" || k == "Proxy-Authorization"
}

// isLoopback reports whether host is "localhost" or a loopback IP
// literal: the names net/http never sends through a proxy. Other names
// that may resolve to loopback, such as "x.localhost", do not count.
func isLoopback(host string) bool {
	h := strings.ToLower(host)
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// asciiHost returns host, a name with an optional port, in the ASCII
// (Punycode) form. Servers write their own absolute hrefs in it, so
// origins are compared in that form.
func asciiHost(host string) (string, error) {
	u := url.URL{Host: host}
	h := u.Hostname()
	if isASCII(h) {
		return host, nil
	}
	a, err := idna.Lookup.ToASCII(h)
	if err != nil {
		return "", err
	}
	if p := u.Port(); p != "" {
		a = net.JoinHostPort(a, p)
	}
	return a, nil
}

// plainHost reports whether host holds only what a host name, an IP
// address and a port are made of, so that whoever reads it (net/http,
// a proxy, the server) finds the same host in it.
func plainHost(host string) bool {
	// "evil.example:80:.example.com": a colon belongs to a port or an IP
	// address only.
	if h := (&url.URL{Host: host}).Hostname(); strings.Contains(h, ":") && net.ParseIP(h) == nil {
		return false
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte(".-_:[]", c) >= 0) {
			return false
		}
	}
	return true
}

// parseURL is url.Parse whose error does not show a password in s.
func parseURL(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil {
		if r := redactText(s); r != s {
			// The reason may quote a part of the password too, such as
			// an "invalid port" when it holds a "/".
			err = &url.Error{Op: "parse", URL: r, Err: errors.New("malformed URL")}
		}
		return nil, err
	}
	return u, nil
}

// redactRef returns s, a URL or reference, for an error message: a
// password in it is replaced by "xxxxx", as url.URL.Redacted does.
func redactRef(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return redactText(s)
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 && u.Path == "" && strings.Contains(s[i:], "@") {
		// "https://me:123#x@host/" is more likely a password than a port
		// and a fragment. With a "/" for the "#" it cannot be told from a
		// path that holds an email address.
		if r := redactText(s); r != s {
			return r
		}
		return s[:i+1] + "xxxxx" + s[strings.LastIndexByte(s, '@'):]
	}
	if _, ok := u.User.Password(); ok {
		return u.Redacted()
	}
	return s
}

// redactText replaces what may be a password in a URL that net/url
// cannot split: everything from the first ":" after the scheme to the
// last "@".
func redactText(s string) string {
	from := 0
	if i := strings.Index(s, "://"); i >= 0 && !strings.ContainsAny(s[:i], ":@") {
		from = i + 3
	}
	i, at := strings.IndexByte(s[from:], ':'), strings.LastIndexByte(s, '@')
	if i < 0 || at < from+i {
		return s
	}
	return s[:from+i+1] + "xxxxx" + s[at:]
}

// Endpoint returns a copy of the endpoint URL, with its final "/".
func (c *Client) Endpoint() *url.URL {
	u := *c.endpoint
	return &u
}

// port returns u's port, or the scheme's default.
func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

func hostOf(u *url.URL) string {
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && hostOf(a) == hostOf(b) && port(a) == port(b)
}

// trusted reports whether u is on an origin that may receive the
// Client's credentials: the endpoint's, or, unless LimitAuthToEndpoint
// is set, an https URL on the same port whose host has the
// endpoint's registrable domain (net/psl, private suffixes included),
// when the endpoint is https too. IP addresses match only their own
// origin.
func (c *Client) trusted(u *url.URL) bool {
	if sameOrigin(u, c.endpoint) {
		return true
	}
	if c.limitAuth || !plainHost(u.Host) || !strings.EqualFold(u.Scheme, "https") || c.endpoint.Scheme != "https" || port(u) != port(c.endpoint) {
		return false
	}
	h1, h2 := hostOf(u), hostOf(c.endpoint)
	if h1 == "" || net.ParseIP(h1) != nil || net.ParseIP(h2) != nil {
		return false
	}
	r1, err := psl.RegistrableDomain(h1)
	if err != nil || r1 == "" {
		return false
	}
	r2, err := psl.RegistrableDomain(h2)
	if err != nil || r2 == "" {
		return false
	}
	return r1 == r2
}

// getsAuth reports whether a request to u carries the credentials: u is
// on a trusted origin and, with LimitAuthToEndpoint, is the endpoint or
// below it.
func (c *Client) getsAuth(u *url.URL) bool {
	if !c.trusted(u) {
		return false
	}
	if !c.limitAuth {
		return true
	}
	// Do takes any absolute URL, so the path has not been checked yet.
	if u.Opaque != "" || !plainPath(u) || !rawSegmentsOK(u.EscapedPath()) {
		return false
	}
	// Some servers decode twice, or read "\" as "/" or "..;x" as "..".
	p, _ := url.PathUnescape(escapeHref(u.Path))
	for _, s := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if s, _, _ = strings.Cut(s, ";"); s == "." || s == ".." {
			return false
		}
	}
	return strings.HasPrefix(u.Path+"/", c.endpoint.Path)
}

// requestGetsAuth is getsAuth for r. The server picks the site by the
// Host field, so one the caller set must get the credentials as well.
func (c *Client) requestGetsAuth(r *http.Request) bool {
	if !c.getsAuth(r.URL) {
		return false
	}
	if r.Host == "" || strings.EqualFold(r.Host, r.URL.Host) {
		return true
	}
	if !plainHost(r.Host) {
		return false
	}
	u := *r.URL
	u.Host = r.Host
	if u.Port() == "" { // left out is the one connected to
		u.Host = net.JoinHostPort(u.Hostname(), port(r.URL))
	}
	return c.getsAuth(&u)
}

// isFullURL reports whether ref starts like an http or https URL.
func isFullURL(ref string) bool {
	scheme, _, ok := strings.Cut(ref, "://")
	return ok && (strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https"))
}

// url resolves a reference: a full http(s) URL is used as it is; an
// absolute path is on the endpoint's origin; anything else is relative to
// the endpoint. Path segments are escaped with url.PathEscape.
func (c *Client) url(ref string) (*url.URL, error) {
	if isFullURL(ref) {
		u, err := parseURL(ref)
		if err != nil {
			return nil, fmt.Errorf("webdav: %w", err)
		}
		if u.Host == "" || u.User != nil || !rawSegmentsOK(ref) || !plainPath(u) {
			return nil, fmt.Errorf("webdav: %q: not a usable URL (credentials, an encoded \"/\" or a dot segment)", redactRef(ref))
		}
		if u.Host, err = asciiHost(u.Host); err != nil {
			return nil, fmt.Errorf("webdav: %q: %w", redactRef(ref), err)
		}
		u.Fragment, u.RawFragment = "", ""
		return u, nil
	}
	if strings.ContainsRune(ref, 0) {
		return nil, fmt.Errorf("webdav: %q: NUL in path", ref)
	}
	p := ref
	if !strings.HasPrefix(p, "/") {
		p = c.endpoint.Path + p
	}
	// Remove dot segments (RFC 3986 section 5.2.4) on the decoded
	// segments, then escape each one. The URL is built field by field, so
	// a path such as "//host" or "a:b" can never become a host or scheme.
	segs := strings.Split(p, "/")[1:]
	out := make([]string, 0, len(segs))
	for i, s := range segs {
		last := i == len(segs)-1
		switch s {
		case ".":
			if last {
				out = append(out, "")
			}
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
			if last {
				out = append(out, "")
			}
		default:
			out = append(out, s)
		}
	}
	esc := make([]string, len(out))
	for i, s := range out {
		esc[i] = url.PathEscape(s)
	}
	u := *c.endpoint
	u.Path = "/" + strings.Join(out, "/")
	u.RawPath = "/" + strings.Join(esc, "/")
	if u.RawPath == u.Path {
		u.RawPath = ""
	}
	return &u, nil
}

// URL returns the URL that the reference ref resolves to, with the same
// rules as every method (see the package doc on paths). It is for
// building request bodies that name resources, such as the hrefs of a
// multiget.
func (c *Client) URL(ref string) (*url.URL, error) { return c.url(ref) }

// refOf returns the reference form of u: its decoded path on the
// endpoint's origin, otherwise the URL.
func (c *Client) refOf(u *url.URL) string {
	if sameOrigin(u, c.endpoint) {
		if u.Path == "" {
			return "/"
		}
		return u.Path
	}
	v := *u
	v.RawQuery, v.Fragment, v.RawFragment = "", "", ""
	return v.String()
}

// notQuery escapes "?" and "#" in an href. A resource has no query or
// fragment, so they are part of a name that the server wrote raw, as Cyrus
// does with "?". Read as a query it would name another resource.
var notQuery = strings.NewReplacer("?", "%3F", "#", "%23")

// resolveHref resolves an href from a response against base. It returns
// false when the href cannot be read or is on an origin the Client does
// not trust.
func (c *Client) resolveHref(base *url.URL, href string) (*url.URL, bool) {
	href = notQuery.Replace(href)
	if !rawSegmentsOK(href) {
		return nil, false
	}
	h, err := url.Parse(href)
	if err != nil {
		h, err = url.Parse(escapeHref(href))
		if err != nil {
			return nil, false
		}
	}
	u := base.ResolveReference(h)
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, false
	}
	if u.Host, err = asciiHost(u.Host); err != nil {
		return nil, false
	}
	if u.User != nil || !c.trusted(u) || !plainPath(u) {
		return nil, false
	}
	u.RawQuery, u.Fragment, u.RawFragment = "", "", ""
	return u, true
}

// plainPath reports whether u's resolved path has no "." or ".."
// segment and no NUL, and its decoded path has as many segments as its
// escaped one (RawPath as parsed, when set). Every URL the Client uses (endpoint, full-URL references,
// redirect targets, hrefs) passes rawSegmentsOK first; this is a second
// line of defence.
func plainPath(u *url.URL) bool {
	if strings.ContainsRune(u.Path, 0) {
		return false
	}
	segs := strings.Split(u.Path, "/")
	esc := u.RawPath // as parsed, even when EscapedPath would ignore it
	if esc == "" {
		esc = u.EscapedPath()
	}
	if len(segs) != strings.Count(esc, "/")+1 {
		return false
	}
	for _, s := range segs {
		if s == "." || s == ".." {
			return false
		}
	}
	return true
}

// rawSegmentsOK checks the path of an href as the server wrote it: no
// segment may decode to something holding "/" or NUL, or to "." or ".."
// when it was written escaped (such as "%2e%2e"). Such an href would
// name a different resource once its decoded path is escaped again.
func rawSegmentsOK(href string) bool {
	p := href
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if i := strings.Index(p, "://"); i >= 0 && !strings.Contains(p[:i], "/") {
		p = p[i+3:]
		if j := strings.IndexByte(p, '/'); j >= 0 {
			p = p[j:]
		} else {
			p = ""
		}
	} else if strings.HasPrefix(p, "//") {
		p = p[2:]
		if j := strings.IndexByte(p, '/'); j >= 0 {
			p = p[j:]
		} else {
			p = ""
		}
	}
	segs := strings.Split(p, "/")
	dots, empty := false, false
	for i, seg := range segs {
		if seg == "." || seg == ".." {
			dots = true
		}
		if seg == "" && i > 0 && i < len(segs)-1 {
			empty = true
		}
		if dots && empty {
			// "a//../b": RFC 3986 and net/url disagree on the result,
			// so it is not used. Servers do not send such hrefs.
			return false
		}
		if !strings.ContainsRune(seg, '%') {
			continue
		}
		d, err := url.PathUnescape(seg)
		if err != nil {
			d, err = url.PathUnescape(escapeHref(seg))
			if err != nil {
				return false
			}
		}
		if strings.ContainsAny(d, "/\x00") || d == "." || d == ".." {
			return false
		}
	}
	return true
}

// escapeHref percent-escapes bytes that RFC 3986 does not allow in a
// reference, and '%' not followed by two hex digits, so servers that send
// raw hrefs still parse.
func escapeHref(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c > 0x20 && c < 0x7f && !strings.ContainsRune(`"<>\^`+"`{|}", rune(c))
		if c == '%' {
			ok = i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2])
		}
		if ok {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

// Do sends req with the Client's credentials (where the credential rule
// allows), Options.Header fields and redirect handling, and returns the
// response whatever its status; the caller closes its body. A relative
// req.URL is a path, resolved against the endpoint as for any other
// method (a scheme-relative "//host/x" is refused, and so is a
// URL with Opaque set). To build a request for a Resource.Path, which is
// decoded, use the URL from Client.URL. A redirect is followed when its
// request can be sent again (no body, or req.GetBody set) and it does not
// go from https to http; otherwise the 3xx response is returned. A 303 is
// followed only for GET and HEAD, and a Location whose path has an encoded
// "/" or dot segment is not followed. ctx bounds the whole exchange, body
// included.
//
// Credentials that req brings itself, "user:password@" in its URL or a
// credential field in its Header, follow the same rule as those of
// Options, and win over them: they are removed where the rule gives none,
// and over plain http to a host other than loopback Do returns
// ErrInsecureAuth unless Options.AllowInsecureAuth is set. A req.Host that
// names another host than the URL is sent, but then the credentials go
// only if the rule allows that host and port too. A redirect to a URL that
// gets no credentials ends the use of the request's own; later ones carry
// none at all then. To reach a server by another address, set DialContext
// in the Transport instead.
func (c *Client) Do(ctx context.Context, req *http.Request) (*http.Response, error) {
	if !req.URL.IsAbs() {
		raw := req.URL.RawPath // as parsed, even when EscapedPath would ignore it
		if raw == "" {
			raw = req.URL.EscapedPath()
		}
		if req.URL.Host != "" || req.URL.User != nil || req.URL.Opaque != "" || !rawSegmentsOK(raw) ||
			strings.Count(raw, "/") != strings.Count(req.URL.Path, "/") {
			// "//host/x" would leave the endpoint, and an encoded "/"
			// would name another resource once the path is rebuilt.
			closeBody(req)
			return nil, fmt.Errorf("webdav: %q: a relative URL must be a path without an encoded \"/\" or dot segment", redactRef(req.URL.String()))
		}
		u, err := c.url(req.URL.Path)
		if err != nil {
			closeBody(req)
			return nil, err
		}
		u.RawQuery = req.URL.RawQuery
		r2 := req.Clone(ctx)
		r2.URL = u
		req = r2
	}
	return c.send(ctx, req)
}

func isRedirect(code int) bool {
	switch code {
	case 301, 302, 303, 307, 308:
		return true
	}
	return false
}

// closeBody closes the body of a request that is not sent, as
// http.Client.Do does.
func closeBody(r *http.Request) {
	if r.Body != nil {
		r.Body.Close()
	}
}

// send runs one request and follows redirects.
func (c *Client) send(ctx context.Context, req *http.Request) (*http.Response, error) {
	// "*" is the target of an OPTIONS request about the whole server.
	if p := req.URL.EscapedPath(); req.URL.Opaque != "" || p != "" && p[0] != '/' && (p != "*" || req.Method != http.MethodOptions) {
		closeBody(req)
		// net/http writes both into the request as they are, where a
		// proxy or the server can read another host than the one checked
		// here: "//evil.example/x", or ".evil.example" after the host.
		return nil, fmt.Errorf("webdav: %s %q: the URL is opaque or its path does not start with \"/\"", req.Method, redactRef(req.URL.String()))
	}
	req, own := ownCredentials(ctx, req)
	spent := false // the request's own credentials met a hop that gets none
	for hops := 0; ; hops++ {
		out := req.Clone(ctx)
		var err error
		if out.URL.Host, err = asciiHost(out.URL.Host); err == nil {
			out.Host, err = asciiHost(out.Host)
		}
		if err != nil {
			closeBody(out)
			return nil, fmt.Errorf("webdav: %s %s: %w", req.Method, redactRef(req.URL.String()), err)
		}
		if hops > 0 && req.GetBody != nil {
			b, err := req.GetBody()
			if err != nil {
				return nil, fmt.Errorf("webdav: %s %s: replaying body: %w", req.Method, redactRef(req.URL.String()), err)
			}
			out.Body = b
		}
		if ok, err := c.authorize(out, spent); err != nil {
			closeBody(out)
			return nil, err
		} else if !ok && own {
			// They may have been meant for this host, so they do not come
			// back when it redirects to one that gets credentials. Those of
			// Options do not take their place: the request is not theirs.
			spent = true
		}
		resp, err := c.hc.Do(out)
		if err != nil {
			var ue *url.Error
			if errors.As(err, &ue) {
				ue.URL = redactRef(ue.URL)
				if strings.Contains(ue.Err.Error(), "Location header") {
					ue.Err = errors.New("malformed Location header") // net/http quotes it
				}
			}
			return nil, err
		}
		if resp.Request == nil {
			resp.Request = out // a RoundTripper of the caller's may not set it
		}
		if !isRedirect(resp.StatusCode) || c.maxRedirects < 0 {
			return resp, nil
		}
		loc := resp.Header.Get("Location")
		if loc == "" {
			return resp, nil
		}
		lu, err := url.Parse(loc)
		if err != nil || !rawSegmentsOK(loc) {
			return resp, nil
		}
		next := req.URL.ResolveReference(lu)
		if !plainPath(next) {
			return resp, nil
		}
		if next.Scheme != "http" && next.Scheme != "https" || next.Host == "" || next.User != nil {
			return resp, nil
		}
		if next.Host, err = asciiHost(next.Host); err != nil {
			return resp, nil
		}
		if req.URL.Scheme == "https" && next.Scheme == "http" {
			return resp, nil // never downgrade
		}
		method := req.Method
		keepBody := true
		if resp.StatusCode == 303 {
			if method != http.MethodGet && method != http.MethodHead {
				// A 303 to PROPFIND, DELETE or PUT would turn it into a
				// GET whose 200 looks like success.
				return resp, nil
			}
			keepBody = false
		}
		if keepBody && req.Body != nil && req.Body != http.NoBody && req.GetBody == nil {
			return resp, nil // a streamed body cannot be sent again
		}
		if hops >= c.maxRedirects {
			drain(resp)
			return nil, fmt.Errorf("webdav: %s %s: more than %d redirects", req.Method, redactRef(req.URL.String()), c.maxRedirects)
		}
		drain(resp)
		nr := req.Clone(ctx)
		nr.Method = method
		nr.URL = next
		nr.Host = ""
		// Keep the redirect chain readable, as net/http does, so a
		// Transport such as auth/oauth2's can see where the request has
		// been.
		nr.Response = resp
		if !keepBody {
			nr.Body, nr.GetBody, nr.ContentLength = nil, nil, 0
			nr.Header.Del("Content-Type")
			nr.Header.Del("Content-Length")
			nr.Header.Del("Depth")
		}
		req = nr
	}
}

func drain(resp *http.Response) {
	io.CopyN(io.Discard, resp.Body, 64<<10)
	resp.Body.Close()
}

// authorize adds headers and credentials to a request about to be sent.
// Credentials the caller set on the request itself (see ownCredentials) are
// removed when the request does not get credentials, which it reports; with
// none set it never does.
func (c *Client) authorize(r *http.Request, none bool) (bool, error) {
	for k, v := range c.header {
		if _, ok := r.Header[k]; !ok {
			r.Header[k] = v
		}
	}
	if none || !c.requestGetsAuth(r) {
		dropCredentials(r.Header)
		return false, nil
	}
	for k, v := range c.credHeader {
		if _, ok := r.Header[k]; !ok {
			r.Header[k] = v
		}
	}
	if c.user != "" && r.Header.Get("Authorization") == "" {
		r.SetBasicAuth(c.user, c.pass)
	}
	if !strings.EqualFold(r.URL.Scheme, "https") && !isLoopback(r.URL.Hostname()) && !c.insecureOK {
		for k, v := range r.Header {
			if isCredentialHeader(k) && strings.Join(v, "") != "" {
				return true, fmt.Errorf("%w: %s", ErrInsecureAuth, redactRef(r.URL.String()))
			}
		}
	}
	return true, nil
}

// dropCredentials removes the credential fields of h, canonical or not.
func dropCredentials(h http.Header) {
	for k := range h {
		if isCredentialHeader(k) {
			delete(h, k)
		}
	}
}

// ownCredentials moves the credentials that req brings to where authorize
// looks for them: credential fields to their canonical keys, whatever case
// they were set in, and the user and password of the URL to an
// Authorization field, as net/http does, unless there is one. net/http
// would do it later than the checks, keep the password in the URL, where
// errors show it, and drop it at a redirect to a full URL. It reports
// whether there are any, and removes the URL's fragment, which is never
// sent but shows in errors.
func ownCredentials(ctx context.Context, req *http.Request) (*http.Request, bool) {
	r := req.Clone(ctx)
	r.URL.Fragment, r.URL.RawFragment = "", ""
	if r.Header == nil {
		r.Header = http.Header{}
	}
	for k, v := range r.Header {
		if ck := http.CanonicalHeaderKey(k); ck != k && isCredentialHeader(k) {
			delete(r.Header, k)
			r.Header[ck] = append(r.Header[ck], v...)
		}
	}
	if u := r.URL.User; u != nil {
		if pass, _ := u.Password(); (u.Username() != "" || pass != "") && r.Header.Get("Authorization") == "" {
			r.SetBasicAuth(u.Username(), pass)
		}
		r.URL.User = nil
	}
	for k, v := range r.Header {
		if isCredentialHeader(k) && strings.Join(v, "") != "" {
			return r, true
		}
	}
	return r, false
}
