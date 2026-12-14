// Package altsvc parses the Alt-Svc header field (RFC 7838) and keeps the
// alternative services a client has learned, such as an HTTP/3 endpoint
// for an origin first reached over HTTP/1.1 or HTTP/2.
//
// # Quick start
//
//	var c altsvc.Cache
//	c.Store("https://example.com:443", `h3=":443"; ma=86400`, time.Now())
//	for _, e := range c.Lookup("https://example.com:443", "h3", time.Now()) {
//		fmt.Println(e.Protocol, e.Port) // h3 443
//	}
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package altsvc

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultMaxAge is the freshness lifetime when "ma" is absent.
const DefaultMaxAge = 24 * time.Hour

// Service is one alternative.
type Service struct {
	Protocol string        // ALPN protocol ID, percent-decoded (e.g. "h3")
	Host     string        // empty means the origin's host
	Port     int           // 1-65535
	MaxAge   time.Duration // "ma"
	Persist  bool          // "persist=1"
}

// Parse parses an Alt-Svc field value. It reports clear=true for the
// special value "clear". Alternatives with errors are skipped, as RFC 7838
// asks; err is set only when nothing in the value could be used.
func Parse(v string) (services []Service, clear bool, err error) {
	p := parser{s: v}
	p.ows()
	if strings.EqualFold(strings.TrimSpace(v), "clear") {
		return nil, true, nil
	}
	any := false
	for {
		p.ows()
		if p.done() {
			break
		}
		if p.peek() == ',' {
			p.i++
			continue
		}
		svc, ok := p.altValue()
		if ok {
			services = append(services, svc)
			any = true
		}
		// Skip to the next comma outside quotes.
		p.skipToComma()
	}
	if !any && strings.TrimSpace(v) != "" {
		return nil, false, errors.New("altsvc: no valid alternative in " + strconv.Quote(trunc(v)))
	}
	return services, false, nil
}

func trunc(s string) string {
	if len(s) > 80 {
		return s[:80] + "..."
	}
	return s
}

type parser struct {
	s string
	i int
}

func (p *parser) done() bool { return p.i >= len(p.s) }
func (p *parser) peek() byte { return p.s[p.i] }

func (p *parser) ows() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t') {
		p.i++
	}
}

func isTchar(c byte) bool {
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		return true
	}
	return strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
}

func (p *parser) token() string {
	start := p.i
	for p.i < len(p.s) && isTchar(p.s[p.i]) {
		p.i++
	}
	return p.s[start:p.i]
}

func (p *parser) quoted() (string, bool) {
	if p.done() || p.peek() != '"' {
		return "", false
	}
	p.i++
	var b strings.Builder
	for p.i < len(p.s) {
		c := p.s[p.i]
		p.i++
		switch c {
		case '"':
			return b.String(), true
		case '\\':
			if p.i >= len(p.s) {
				return "", false
			}
			b.WriteByte(p.s[p.i])
			p.i++
		default:
			b.WriteByte(c)
		}
	}
	return "", false
}

func (p *parser) skipToComma() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ',':
			return
		case '"':
			if _, ok := p.quoted(); !ok {
				p.i = len(p.s)
			}
			continue
		}
		p.i++
	}
}

func (p *parser) altValue() (Service, bool) {
	var svc Service
	proto := p.token()
	if proto == "" || p.done() || p.peek() != '=' {
		return svc, false
	}
	p.i++
	dec, ok := pctDecode(proto)
	if !ok {
		return svc, false
	}
	svc.Protocol = dec
	auth, ok := p.quoted()
	if !ok {
		return svc, false
	}
	colon := strings.LastIndexByte(auth, ':')
	if colon < 0 {
		return svc, false
	}
	host, port := auth[:colon], auth[colon+1:]
	if strings.HasPrefix(host, "[") {
		if !strings.HasSuffix(host, "]") {
			return svc, false
		}
	} else if strings.ContainsAny(host, ":[]") {
		return svc, false
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || port[0] == '+' {
		return svc, false
	}
	svc.Host, svc.Port = host, n
	svc.MaxAge = DefaultMaxAge
	for {
		p.ows()
		if p.done() || p.peek() != ';' {
			break
		}
		p.i++
		p.ows()
		name := strings.ToLower(p.token())
		if name == "" || p.done() || p.peek() != '=' {
			return svc, false
		}
		p.i++
		var val string
		if !p.done() && p.peek() == '"' {
			if val, ok = p.quoted(); !ok {
				return svc, false
			}
		} else {
			val = p.token()
		}
		switch name {
		case "ma":
			n, err := strconv.ParseUint(val, 10, 63)
			if err != nil {
				return svc, false
			}
			if n > uint64(1<<62/time.Second) {
				n = uint64(1 << 62 / time.Second)
			}
			svc.MaxAge = time.Duration(n) * time.Second
		case "persist":
			svc.Persist = val == "1"
		}
	}
	return svc, true
}

func pctDecode(s string) (string, bool) {
	if strings.IndexByte(s, '%') < 0 {
		return s, true
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b.WriteByte(s[i])
			continue
		}
		if i+2 >= len(s) {
			return "", false
		}
		v, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
		if err != nil {
			return "", false
		}
		b.WriteByte(byte(v))
		i += 2
	}
	return b.String(), true
}

// Format serializes services as an Alt-Svc field value.
func Format(services []Service) string {
	if len(services) == 0 {
		return "clear"
	}
	var b strings.Builder
	for i, s := range services {
		if i > 0 {
			b.WriteString(", ")
		}
		for j := 0; j < len(s.Protocol); j++ {
			c := s.Protocol[j]
			if isTchar(c) && c != '%' {
				b.WriteByte(c)
			} else {
				b.WriteString("%" + strings.ToUpper(strconv.FormatUint(uint64(c)|0x100, 16)[1:]))
			}
		}
		b.WriteString(`="`)
		b.WriteString(strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s.Host))
		b.WriteString(":" + strconv.Itoa(s.Port) + `"`)
		if s.MaxAge != DefaultMaxAge {
			b.WriteString("; ma=" + strconv.FormatInt(int64(s.MaxAge/time.Second), 10))
		}
		if s.Persist {
			b.WriteString("; persist=1")
		}
	}
	return b.String()
}

// Entry is a cached alternative.
type Entry struct {
	Service
	Expires time.Time
}

// Cache remembers alternatives per origin. Origins are strings such as
// "https://example.com:443"; callers should normalize them. It is safe for
// concurrent use. The zero value is ready to use.
type Cache struct {
	mu      sync.Mutex
	entries map[string][]Entry
	broken  map[string]brokenInfo
	// MaxOrigins bounds the number of origins kept; the entries expiring
	// soonest are evicted first. Zero means 1000. A negative value means
	// no limit, for trusted servers only: the cache then keeps an entry
	// for every origin that sends Alt-Svc, for as long as each asks.
	MaxOrigins int
}

type brokenInfo struct {
	until time.Time
	count int
}

func brokenKey(origin string, s Service) string {
	return origin + " " + s.Protocol + " " + s.Host + ":" + strconv.Itoa(s.Port)
}

// Store records an Alt-Svc field value received from origin at time now.
// A new value replaces what was known for the origin; "clear" forgets it.
func (c *Cache) Store(origin, value string, now time.Time) error {
	services, clear, err := Parse(value)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string][]Entry{}
	}
	if clear {
		delete(c.entries, origin)
		return nil
	}
	var es []Entry
	for _, s := range services {
		if s.MaxAge <= 0 {
			continue
		}
		es = append(es, Entry{Service: s, Expires: now.Add(s.MaxAge)})
	}
	if len(es) == 0 {
		delete(c.entries, origin)
		return nil
	}
	c.entries[origin] = es
	c.evictLocked()
	return nil
}

func (c *Cache) evictLocked() {
	max := c.MaxOrigins
	switch {
	case max == 0:
		max = 1000
	case max < 0:
		return // no limit
	}
	for len(c.entries) > max {
		var victim string
		var soonest time.Time
		for o, es := range c.entries {
			last := es[0].Expires
			for _, e := range es[1:] {
				if e.Expires.After(last) {
					last = e.Expires
				}
			}
			if victim == "" || last.Before(soonest) {
				victim, soonest = o, last
			}
		}
		delete(c.entries, victim)
	}
}

// Lookup returns the fresh, non-broken alternatives for origin, in the
// server's order of preference, optionally only those with the given
// protocol ("" for all).
func (c *Cache) Lookup(origin, protocol string, now time.Time) []Entry {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []Entry
	live := c.entries[origin][:0:0]
	for _, e := range c.entries[origin] {
		if !now.Before(e.Expires) {
			continue
		}
		live = append(live, e)
		if protocol != "" && e.Protocol != protocol {
			continue
		}
		if b, ok := c.broken[brokenKey(origin, e.Service)]; ok && now.Before(b.until) {
			continue
		}
		out = append(out, e)
	}
	if len(live) == 0 {
		delete(c.entries, origin)
	} else if c.entries != nil {
		c.entries[origin] = live
	}
	return out
}

// MarkBroken records that an alternative failed. It is skipped for 5
// minutes, doubling with each further failure up to 48 hours, as browsers
// do.
func (c *Cache) MarkBroken(origin string, s Service, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.broken == nil {
		c.broken = map[string]brokenInfo{}
	}
	k := brokenKey(origin, s)
	b := c.broken[k]
	d := 5 * time.Minute << b.count
	if d > 48*time.Hour || b.count > 20 {
		d = 48 * time.Hour
	}
	b.count++
	b.until = now.Add(d)
	c.broken[k] = b
	if len(c.broken) > 4096 {
		for k, v := range c.broken {
			if now.After(v.until) {
				delete(c.broken, k)
			}
		}
	}
}

// MarkWorking clears the failure record of an alternative.
func (c *Cache) MarkWorking(origin string, s Service) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.broken, brokenKey(origin, s))
}

// Clear forgets everything learned for origin, for example when the user
// clears site data.
func (c *Cache) Clear(origin string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, origin)
}
