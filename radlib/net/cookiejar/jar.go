// Package cookiejar is a cookie store following RFC 6265bis (the current
// revision of HTTP State Management): Set-Cookie parsing, the storage
// model with Secure/__Secure-/__Host- rules, SameSite enforcement,
// partitioned cookies (CHIPS), eviction limits, and saving to disk.
//
// It implements net/http.CookieJar for ordinary clients. A browser calls
// SetCookieHeaders and CookieHeader instead, passing a Context that says
// whether the request is same-site, a top-level navigation, and so on.
//
// Unlike the standard library's net/http/cookiejar, it applies SameSite
// and cookie prefixes, keeps partitioned cookies apart, lets callers list
// and delete cookies, and can be saved and loaded.
//
// # Quick start
//
//	jar := cookiejar.New(nil)
//	u, _ := url.Parse("https://example.com/")
//	jar.SetCookieHeaders(u, []string{"id=7; Path=/; Secure"}, cookiejar.Context{})
//	fmt.Println(jar.CookieHeader(u, cookiejar.Context{})) // id=7
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package cookiejar

import (
	"encoding/json"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/net/psl"
	rurl "git.radon.win/radon/radgo/radlib/net/url"
)

// Cookie is a stored cookie.
type Cookie struct {
	Name         string    `json:"name"`
	Value        string    `json:"value"`
	Domain       string    `json:"domain"` // canonical host or Domain attribute
	Path         string    `json:"path"`
	Expires      time.Time `json:"expires"` // zero for session cookies
	Persistent   bool      `json:"persistent"`
	HostOnly     bool      `json:"hostOnly"`
	Secure       bool      `json:"secure"`
	HTTPOnly     bool      `json:"httpOnly"`
	SameSite     SameSite  `json:"sameSite"`
	Partition    string    `json:"partition,omitempty"` // top-level site, for partitioned cookies
	Created      time.Time `json:"created"`
	LastAccessed time.Time `json:"lastAccessed"`

	seq  uint64 // creation order, to break ties between equal Created times
	site string // registrable domain of Domain, cached for the per-site limit
}

// Context describes the request a cookie is set by or retrieved for. The
// zero value is a same-site, top-level HTTP request, which is what a
// non-browser client wants.
type Context struct {
	// API is true for document.cookie and similar non-HTTP access; it can
	// neither see nor overwrite HttpOnly cookies.
	API bool
	// CrossSite is true when the request's initiator is not same-site with
	// the target (RFC 6265bis 5.2).
	CrossSite bool
	// TopLevelNav is true for a request that navigates a top-level
	// traversable (cross-site Lax cookies are sent with safe methods).
	TopLevelNav bool
	// UnsafeMethod is true for methods other than GET, HEAD, OPTIONS and
	// TRACE.
	UnsafeMethod bool
	// Partition is the partition key (the top-level site, such as
	// "https://example.com") for partitioned cookies. Empty means no
	// partitioned cookies are set or sent.
	Partition string
	// BlockUnpartitioned hides unpartitioned cookies, for third-party
	// contexts in a browser that blocks third-party cookies.
	BlockUnpartitioned bool
}

// Options configures a Jar. The zero value gives browser-like limits.
type Options struct {
	// MaxCookies bounds the whole jar. Zero means 3000. Going over it
	// evicts down to fifteen sixteenths of the limit. A negative value
	// means no limit, for trusted servers only: every site a client visits
	// can then add cookies until the jar holds more than memory allows,
	// and every lookup scans them all.
	MaxCookies int
	// MaxPerSite bounds cookies per registrable domain. Zero means 180. A
	// negative value means no limit, for trusted servers only: one site
	// can then store any number of cookies, and send them all back with
	// every request to it.
	MaxPerSite int
	// MaxAgeCap caps expiry dates (RFC 6265bis: 400 days). Default 400
	// days.
	MaxAgeCap time.Duration
	// Now returns the current time. Default time.Now.
	Now func() time.Time
}

// Jar stores cookies. It is safe for concurrent use.
type Jar struct {
	opt Options

	mu      sync.Mutex
	cookies map[key]*Cookie
	seq     uint64
}

type key struct {
	name, domain, path, partition string
	hostOnly                      bool
}

// New returns an empty Jar. opt may be nil.
func New(opt *Options) *Jar {
	j := &Jar{cookies: map[key]*Cookie{}}
	if opt != nil {
		j.opt = *opt
	}
	switch {
	case j.opt.MaxCookies == 0:
		j.opt.MaxCookies = 3000
	case j.opt.MaxCookies < 0:
		j.opt.MaxCookies = math.MaxInt // no limit
	}
	switch {
	case j.opt.MaxPerSite == 0:
		j.opt.MaxPerSite = 180
	case j.opt.MaxPerSite < 0:
		j.opt.MaxPerSite = math.MaxInt // no limit
	}
	if j.opt.MaxAgeCap <= 0 {
		j.opt.MaxAgeCap = 400 * 24 * time.Hour
	}
	if j.opt.Now == nil {
		j.opt.Now = time.Now
	}
	return j
}

func (j *Jar) now() time.Time { return j.opt.Now().UTC().Round(0) }

// canonicalHost lower-cases and IDNA-encodes a host, without port.
func canonicalHost(host string) (string, bool) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(host, ".")
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return strings.ToLower(host[1 : len(host)-1]), true
	}
	if net.ParseIP(host) != nil {
		return strings.ToLower(host), true // IPv6 hex digits
	}
	a, err := rurl.DomainToASCII(host, false)
	if err != nil || a == "" {
		return "", false
	}
	return a, true
}

// canonicalDomain canonicalizes a Domain attribute. Unlike a request
// host it keeps a trailing dot and rejects a port, so neither can match.
func canonicalDomain(d string) (string, bool) {
	if strings.HasSuffix(d, ".") || strings.ContainsAny(d, ":[]") {
		return "", false
	}
	if net.ParseIP(d) != nil {
		return strings.ToLower(d), true
	}
	a, err := rurl.DomainToASCII(d, false)
	if err != nil || a == "" {
		return "", false
	}
	return a, true
}

func isIP(host string) bool { return net.ParseIP(host) != nil }

// domainMatch implements RFC 6265bis 5.1.3.
func domainMatch(host, domain string) bool {
	if host == domain {
		return true
	}
	return !isIP(host) && strings.HasSuffix(host, domain) && host[len(host)-len(domain)-1] == '.'
}

// defaultPath implements RFC 6265bis 5.1.4.
func defaultPath(p string) string {
	if p == "" || p[0] != '/' {
		return "/"
	}
	i := strings.LastIndexByte(p, '/')
	if i == 0 {
		return "/"
	}
	return p[:i]
}

// pathMatch implements RFC 6265bis 5.1.4.
func pathMatch(reqPath, cookiePath string) bool {
	if reqPath == cookiePath {
		return true
	}
	if strings.HasPrefix(reqPath, cookiePath) {
		return strings.HasSuffix(cookiePath, "/") || reqPath[len(cookiePath)] == '/'
	}
	return false
}

// secureScheme reports whether a URL counts as secure for cookies: https,
// wss, or a potentially trustworthy loopback host.
func secureScheme(u *url.URL) bool {
	switch u.Scheme {
	case "https", "wss":
		return true
	}
	h, ok := canonicalHost(u.Host)
	if !ok {
		return false
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func uriPath(u *url.URL) string {
	p := u.EscapedPath()
	if u.Opaque != "" {
		p = ""
	}
	return p
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// SetCookieHeaders stores the cookies from Set-Cookie field values received
// for u.
func (j *Jar) SetCookieHeaders(u *url.URL, values []string, ctx Context) {
	for _, v := range values {
		if sc, ok := ParseSetCookie(v); ok {
			j.store(u, sc, ctx)
		}
	}
}

// SetCookieString stores a cookie written through a non-HTTP API such as
// document.cookie (ctx.API is forced on).
func (j *Jar) SetCookieString(u *url.URL, value string, ctx Context) {
	ctx.API = true
	j.SetCookieHeaders(u, []string{value}, ctx)
}

// SetCookies implements http.CookieJar. Cookies parsed by net/http carry
// their original line in Raw, which is re-parsed with RFC 6265bis rules.
func (j *Jar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	for _, c := range cookies {
		raw := c.Raw
		if raw == "" {
			raw = c.String()
		}
		if sc, ok := ParseSetCookie(raw); ok {
			j.store(u, sc, Context{})
		}
	}
}

// Cookies implements http.CookieJar for a same-site, top-level request.
// net/http quotes values containing spaces or commas when it writes them,
// and drops nameless cookies; use CookieHeader to get the exact field.
func (j *Jar) Cookies(u *url.URL) []*http.Cookie {
	var out []*http.Cookie
	for _, c := range j.Lookup(u, Context{}) {
		out = append(out, &http.Cookie{Name: c.Name, Value: c.Value, Quoted: false})
	}
	return out
}

// store runs the storage model (RFC 6265bis 5.7).
func (j *Jar) store(u *url.URL, sc SetCookie, ctx Context) {
	if sc.Name == "" && sc.Value == "" {
		return
	}
	if hasCTL(sc.Name) || hasCTL(sc.Value) {
		return
	}
	if sc.Name == "" && (hasPrefixFold(sc.Value, "__Secure-") || hasPrefixFold(sc.Value, "__Host-")) {
		return
	}
	host, ok := canonicalHost(u.Host)
	if !ok || host == "" {
		return
	}
	now := j.now()
	c := &Cookie{Name: sc.Name, Value: sc.Value, Created: now, LastAccessed: now}

	switch {
	case sc.HasMaxAge:
		c.Persistent = true
		if sc.MaxAge <= 0 {
			c.Expires = time.Unix(0, 0).UTC()
		} else {
			d := time.Duration(sc.MaxAge) * time.Second
			if sc.MaxAge > int64(j.opt.MaxAgeCap/time.Second) {
				d = j.opt.MaxAgeCap
			}
			c.Expires = now.Add(d)
		}
	case sc.HasExpires:
		c.Persistent = true
		c.Expires = sc.Expires
		if lim := now.Add(j.opt.MaxAgeCap); c.Expires.After(lim) {
			c.Expires = lim
		}
	}

	domain := ""
	if sc.HasDomain && sc.Domain != "" {
		d, ok := canonicalDomain(sc.Domain)
		if !ok {
			return
		}
		domain = d
	}
	if domain != "" && psl.IsPublicSuffix(domain) {
		if domain == host {
			domain = ""
		} else {
			return
		}
	}
	if domain != "" {
		if !domainMatch(host, domain) {
			return
		}
		c.Domain = domain
	} else {
		c.HostOnly = true
		c.Domain = host
	}
	if sc.HasPath && sc.Path != "" {
		c.Path = sc.Path
	} else {
		c.Path = defaultPath(uriPath(u))
	}
	c.Secure = sc.Secure
	secure := secureScheme(u)
	if c.Secure && !secure {
		return
	}
	c.HTTPOnly = sc.HTTPOnly
	if ctx.API && c.HTTPOnly {
		return
	}
	c.SameSite = sc.SameSite
	if c.SameSite != SameSiteNone {
		if ctx.CrossSite && !ctx.TopLevelNav {
			return
		}
	} else if !c.Secure {
		return
	}
	if hasPrefixFold(c.Name, "__Secure-") && !c.Secure {
		return
	}
	if hasPrefixFold(c.Name, "__Host-") && !(c.Secure && c.HostOnly && sc.HasPath && c.Path == "/") {
		return
	}
	if sc.Partitioned {
		if !c.Secure || ctx.Partition == "" {
			// Without a partition key the attribute is ignored (CHIPS):
			// the cookie is stored unpartitioned.
			if !c.Secure {
				return
			}
		} else {
			c.Partition = ctx.Partition
		}
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	if !c.Secure && !secure {
		// Leave secure cookies alone (RFC 6265bis 5.7 step 15).
		for k, old := range j.cookies {
			if k.name == c.Name && old.Secure && k.partition == c.Partition &&
				(domainMatch(c.Domain, old.Domain) || domainMatch(old.Domain, c.Domain)) &&
				pathMatch(c.Path, old.Path) {
				return
			}
		}
	}
	k := key{c.Name, c.Domain, c.Path, c.Partition, c.HostOnly}
	if old, ok := j.cookies[k]; ok {
		if ctx.API && old.HTTPOnly {
			return
		}
		c.Created = old.Created
		c.seq = old.seq
		delete(j.cookies, k)
	} else {
		j.seq++
		c.seq = j.seq
	}
	if c.Persistent && !c.Expires.After(now) {
		return // expired: the delete above was the point
	}
	c.site = site(c.Domain)
	j.cookies[k] = c
	j.evictLocked(now, c)
}

func site(domain string) string {
	if isIP(domain) {
		return domain
	}
	if s, err := psl.RegistrableDomain(domain); err == nil && s != "" {
		return s
	}
	return domain
}

// evictLocked removes expired cookies and enforces the limits, keeping the
// cookie just stored where possible.
func (j *Jar) evictLocked(now time.Time, just *Cookie) {
	for k, c := range j.cookies {
		if c.Persistent && !c.Expires.After(now) {
			delete(j.cookies, k)
		}
	}
	// The site of every cookie is cached: a public suffix lookup per stored
	// cookie on every Set-Cookie made a full jar cost milliseconds per store.
	var same []key
	for k, c := range j.cookies {
		if c.site == just.site {
			same = append(same, k)
		}
	}
	if len(same) > j.opt.MaxPerSite {
		j.evictOldest(same, len(same)-j.opt.MaxPerSite, just)
	}
	if len(j.cookies) > j.opt.MaxCookies {
		all := make([]key, 0, len(j.cookies))
		for k := range j.cookies {
			all = append(all, k)
		}
		// Evict a batch (one sixteenth below the limit), so that a full
		// jar is sorted once in a while and not on every store.
		j.evictOldest(all, len(j.cookies)-j.opt.MaxCookies+j.opt.MaxCookies/16, just)
	}
}

// evictOldest removes n cookies from keys: non-secure ones first, then the
// least recently accessed (RFC 6265bis 5.7 eviction priority).
func (j *Jar) evictOldest(keys []key, n int, keep *Cookie) {
	sort.Slice(keys, func(a, b int) bool {
		ca, cb := j.cookies[keys[a]], j.cookies[keys[b]]
		if ca.Secure != cb.Secure {
			return !ca.Secure
		}
		return ca.LastAccessed.Before(cb.LastAccessed)
	})
	for _, k := range keys {
		if n == 0 {
			return
		}
		if j.cookies[k] == keep {
			continue
		}
		delete(j.cookies, k)
		n--
	}
}

// Lookup returns the cookies to send with a request to u, in the order
// they belong in the Cookie header (longest path first, then oldest), and
// updates their access times.
func (j *Jar) Lookup(u *url.URL, ctx Context) []Cookie {
	host, ok := canonicalHost(u.Host)
	if !ok {
		return nil
	}
	path := uriPath(u)
	if path == "" {
		path = "/"
	}
	secure := secureScheme(u)
	now := j.now()
	j.mu.Lock()
	defer j.mu.Unlock()
	var list []*Cookie
	for k, c := range j.cookies {
		if c.Persistent && !c.Expires.After(now) {
			delete(j.cookies, k)
			continue
		}
		if c.HostOnly {
			if host != c.Domain {
				continue
			}
		} else if !domainMatch(host, c.Domain) {
			continue
		}
		if !pathMatch(path, c.Path) {
			continue
		}
		if c.Secure && !secure {
			continue
		}
		if c.HTTPOnly && ctx.API {
			continue
		}
		if c.Partition != "" {
			if c.Partition != ctx.Partition {
				continue
			}
		} else if ctx.BlockUnpartitioned {
			continue
		}
		if ctx.CrossSite {
			switch c.SameSite {
			case SameSiteStrict:
				continue
			case SameSiteLax, SameSiteDefault:
				if !ctx.TopLevelNav || ctx.UnsafeMethod {
					continue
				}
			}
		}
		list = append(list, c)
	}
	sort.Slice(list, func(a, b int) bool {
		if len(list[a].Path) != len(list[b].Path) {
			return len(list[a].Path) > len(list[b].Path)
		}
		if !list[a].Created.Equal(list[b].Created) {
			return list[a].Created.Before(list[b].Created)
		}
		return list[a].seq < list[b].seq
	})
	out := make([]Cookie, len(list))
	for i, c := range list {
		c.LastAccessed = now
		out[i] = *c
	}
	return out
}

// CookieHeader returns the Cookie field value for a request to u, or "".
func (j *Jar) CookieHeader(u *url.URL, ctx Context) string {
	return Serialize(j.Lookup(u, ctx))
}

// Serialize joins cookies into a Cookie field value.
func Serialize(cs []Cookie) string {
	var b strings.Builder
	for i, c := range cs {
		if i > 0 {
			b.WriteString("; ")
		}
		if c.Name != "" {
			b.WriteString(c.Name)
			b.WriteByte('=')
		}
		b.WriteString(c.Value)
	}
	return b.String()
}

// All returns every stored, unexpired cookie, sorted by domain, path and
// name.
func (j *Jar) All() []Cookie {
	now := j.now()
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]Cookie, 0, len(j.cookies))
	for k, c := range j.cookies {
		if c.Persistent && !c.Expires.After(now) {
			delete(j.cookies, k)
			continue
		}
		out = append(out, *c)
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Domain != out[b].Domain {
			return out[a].Domain < out[b].Domain
		}
		if out[a].Path != out[b].Path {
			return out[a].Path < out[b].Path
		}
		return out[a].Name < out[b].Name
	})
	return out
}

// Delete removes the cookies for which match returns true and reports how
// many were removed.
func (j *Jar) Delete(match func(Cookie) bool) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	n := 0
	for k, c := range j.cookies {
		if match(*c) {
			delete(j.cookies, k)
			n++
		}
	}
	return n
}

// DeleteSite removes every cookie whose domain belongs to the registrable
// domain of host, including partitioned cookies keyed by that site.
func (j *Jar) DeleteSite(host string) int {
	h, ok := canonicalHost(host)
	if !ok {
		return 0
	}
	s := site(h)
	return j.Delete(func(c Cookie) bool {
		if site(c.Domain) == s {
			return true
		}
		if c.Partition != "" {
			if pu, err := url.Parse(c.Partition); err == nil {
				if ph, ok := canonicalHost(pu.Host); ok && site(ph) == s {
					return true
				}
			}
		}
		return false
	})
}

// EndSession removes session (non-persistent) cookies, as when the browser
// exits.
func (j *Jar) EndSession() int {
	return j.Delete(func(c Cookie) bool { return !c.Persistent })
}

// Save writes the persistent cookies as JSON.
func (j *Jar) Save(w io.Writer) error {
	var keep []Cookie
	for _, c := range j.All() {
		if c.Persistent {
			keep = append(keep, c)
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", " ")
	return enc.Encode(struct {
		Version int      `json:"version"`
		Cookies []Cookie `json:"cookies"`
	}{1, keep})
}

// Load adds cookies saved by Save. Expired and malformed entries are
// skipped.
func (j *Jar) Load(r io.Reader) error {
	var f struct {
		Version int      `json:"version"`
		Cookies []Cookie `json:"cookies"`
	}
	if err := json.NewDecoder(io.LimitReader(r, 64<<20)).Decode(&f); err != nil {
		return err
	}
	now := j.now()
	j.mu.Lock()
	defer j.mu.Unlock()
	for i := range f.Cookies {
		c := f.Cookies[i]
		if c.Domain == "" || c.Path == "" || c.Path[0] != '/' || hasCTL(c.Name) || hasCTL(c.Value) || len(c.Name)+len(c.Value) > 4096 {
			continue
		}
		if c.Persistent && !c.Expires.After(now) {
			continue
		}
		cp := c
		j.seq++
		cp.seq = j.seq
		cp.site = site(cp.Domain)
		j.cookies[key{c.Name, c.Domain, c.Path, c.Partition, c.HostOnly}] = &cp
	}
	if len(j.cookies) > j.opt.MaxCookies {
		all := make([]key, 0, len(j.cookies))
		for k := range j.cookies {
			all = append(all, k)
		}
		j.evictOldest(all, len(j.cookies)-j.opt.MaxCookies, nil)
	}
	return nil
}
