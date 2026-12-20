// Package httpcache is a private HTTP cache (RFC 9111) as an
// http.RoundTripper. It stores responses to GET requests, serves them while
// fresh, revalidates stale ones with conditional requests, honours Vary,
// stale-while-revalidate and stale-if-error (RFC 5861), invalidates on
// unsafe methods, and supports the Fetch Standard's cache modes per
// request.
//
// # When to use it
//
// Use it to give an http.Client the cache a single user agent keeps: a
// browser, a crawler, or a command-line tool that fetches the same URLs
// again. It is a private cache: it stores responses marked private and
// responses to requests with credentials, so do not put one Transport in
// front of several users, as a shared proxy or CDN cache would need
// (RFC 9111 "shared cache" rules are not applied). It caches only GET (HEAD
// is answered from GET entries); other methods pass through and invalidate.
// It does not decode bodies: what is stored and returned is the body as
// the Base transport returned it.
//
// # Quick start
//
// Wrap a transport and use the client as usual:
//
//	client := &http.Client{Transport: &httpcache.Transport{}}
//	resp, err := client.Get("https://example.com/")
//
// The zero Transport sends requests with http.DefaultTransport and keeps
// up to 64 MiB in memory (MemoryStore); set Store to a DiskStore to keep
// entries across runs. Set the Transport's fields before its first use and
// do not change them afterwards; RoundTrip may then be called from many
// goroutines at once. To choose a Fetch cache mode for one request, pass
// its context through WithMode; to keep sites apart, through WithPartition.
// Call Close when done with a Transport to stop its background
// revalidations and release its default store.
// Each response says how it was answered in its Cache-Status field: read
// it with CacheStatusMember(resp.Header, CacheStatusName), which gives,
// for example, "radlib; hit" or "radlib; fwd=miss; stored".
//
// A response is stored only once the caller has read its body to the end
// (io.EOF) and only if the Store accepts it. "stored" in Cache-Status
// therefore means "will be stored if the body is read fully": a body that
// is closed early, grows past MaxEntryBytes, or that the Store refuses
// (MemoryStore and DiskStore refuse entries over an eighth of their
// MaxBytes) leaves nothing stored, and the response still says "stored".
// Store errors are never reported to the caller; a failed Get is a miss.
//
// # An HTTP client for an application
//
// Most programs that fetch from the web (a feed reader, an API client, a
// downloader) want net/http's client with this cache and a cookie jar.
// This is the recipe; it is not a browser loader (web/fetch is the
// browser's, with page origins, CORS and Referrer-Policy):
//
//	client := &http.Client{
//		Transport: &httpcache.Transport{
//			Store: &httpcache.DiskStore{Dir: cacheDir}, // e.g. under os.UserCacheDir()
//		},
//		Jar:     cookiejar.New(nil), // radlib's net/cookiejar (RFC 6265bis)
//		Timeout: 30 * time.Second,
//	}
//	req, err := http.NewRequestWithContext(ctx, "GET", feedURL, nil)
//	...
//	resp, err := client.Do(req)
//
// Read each body to the end (or the response is not stored) and close it.
// Use MemoryStore, or the zero Transport, for a cache that does not
// outlive the process. To keep cookies across runs, save and load the
// Jar (see net/cookiejar). The Transport's Base is http.DefaultTransport
// unless set, so proxy settings from the environment apply.
//
// # Cache-Status
//
// Every response the Transport returns carries a Cache-Status field
// (RFC 9211), a structured-field List (RFC 9651) with one member per cache
// that handled the response, the cache closest to the user last. The
// Transport combines the field lines the origin server and upstream caches
// sent into one line (RFC 9110 5.3) and appends its own member, named
// CacheStatusName, such as "Upstream; hit, radlib; fwd=miss; stored".
// CacheStatusMember reads a member by name and CutCacheStatus removes one.
//
// A stored response keeps the Cache-Status it arrived with. The
// Transport's member is added to each response it returns and never
// stored, so every returned response has exactly one member from this
// Transport, at the end, describing that response. A 304 that validates a
// stored response replaces the stored Cache-Status if it carries one, as
// it does any other field (RFC 9111 3.2).
//
// Upstream members are not re-serialized or validated: a malformed
// upstream value is kept byte for byte (field lines that are empty or only
// whitespace are skipped) and the member is still appended, so a strict
// parser rejects the combined field just as it would the upstream one. The
// exception is an upstream value that ends inside an unterminated
// sf-string: any list parser, CutCacheStatus included, would read the
// Transport's member as part of that string, so a caller could neither see
// nor remove it. That value is dropped and the Transport's member is the
// whole field.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package httpcache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Mode is a Fetch Standard request cache mode.
type Mode int

// Cache modes, as in the Fetch Standard. ModeDefault uses fresh entries,
// revalidates stale ones and stores what may be stored.
const (
	ModeDefault      Mode = iota
	ModeNoStore           // bypass the cache entirely
	ModeReload            // don't use the cache, but store the response
	ModeNoCache           // always revalidate a stored response
	ModeForceCache        // use a stored response however stale
	ModeOnlyIfCached      // use a stored response or fail with ErrOnlyIfCached
)

type modeKey struct{}

// WithMode returns a context that makes requests use mode.
func WithMode(ctx context.Context, mode Mode) context.Context {
	return context.WithValue(ctx, modeKey{}, mode)
}

func modeOf(req *http.Request) Mode {
	if m, ok := req.Context().Value(modeKey{}).(Mode); ok {
		return m
	}
	return ModeDefault
}

// CacheStatusName is the cache identifier, an sf-token, of the member a
// Transport appends to the Cache-Status field of every response it returns
// (see the package documentation). Pass it to CacheStatusMember or
// CutCacheStatus to find that member. An origin server or another cache
// may send a member with the same name; the Transport's own is the last.
const CacheStatusName = "radlib"

// Transport is a caching http.RoundTripper. The zero value is ready to use
// with the defaults below. Set its fields before the first RoundTrip and
// do not change them afterwards; RoundTrip is then safe for concurrent use
// by multiple goroutines, as long as Base and Store are. A Transport must
// not be copied after first use.
type Transport struct {
	// Base sends requests to the network. Default http.DefaultTransport.
	Base http.RoundTripper
	// Store holds entries. Default a 64 MiB MemoryStore. Close closes a
	// Store that is an io.Closer (see Close before sharing one).
	Store Store
	// MaxEntryBytes is the largest body stored, in bytes. Zero means the
	// default, 8 MiB. A larger response is passed through without being
	// stored. A negative value means no limit (the Store's own limit still
	// applies), for trusted servers only: a response body is then held in
	// memory while it streams, however large it is, before the Store sees
	// it. The first request sets the field to the value in effect
	// (math.MaxInt64 for no limit).
	MaxEntryBytes int64
	// HeuristicFraction is the share of (Date - Last-Modified) used as
	// freshness when a response has no explicit lifetime (RFC 9111
	// 4.2.2). Zero or less means the default, 0.1, so heuristic freshness
	// cannot be turned off this way.
	HeuristicFraction float64
	// HeuristicMax caps heuristic freshness. Zero or less means the
	// default, 7 days.
	HeuristicMax time.Duration
	// Now returns the current time; it is used for Age and freshness and
	// the stored request and response times. Default time.Now.
	Now func() time.Time

	once     sync.Once
	inflight sync.Map // background revalidations by key

	// closeMu guards closed and bg.Add: Store writes and new background
	// revalidations hold it for reading, Close for writing, so none
	// start after Close has set closed.
	closeMu  sync.RWMutex
	closed   bool
	bg       sync.WaitGroup
	bgCtx    context.Context
	bgCancel context.CancelFunc
	ownStore *MemoryStore // the default Store, if init made it

	// keyMu serializes this Transport's Store writes per key (by a hash
	// of it), so a 304 can check that the stored entry is still the one
	// it validated before it updates it (#456).
	keyMu [16]sync.Mutex
}

func (t *Transport) init() {
	t.once.Do(func() {
		if t.Base == nil {
			t.Base = http.DefaultTransport
		}
		if t.Store == nil {
			t.ownStore = &MemoryStore{}
			t.Store = t.ownStore
		}
		t.bgCtx, t.bgCancel = context.WithCancel(context.Background())
		switch {
		case t.MaxEntryBytes == 0:
			t.MaxEntryBytes = 8 << 20
		case t.MaxEntryBytes < 0:
			t.MaxEntryBytes = math.MaxInt64 // no limit
		}
		if t.HeuristicFraction <= 0 {
			t.HeuristicFraction = 0.1
		}
		if t.HeuristicMax <= 0 {
			t.HeuristicMax = 7 * 24 * time.Hour
		}
		if t.Now == nil {
			t.Now = time.Now
		}
	})
}

// Key returns the cache key of a request outside any partition: the URL
// without its fragment.
func Key(u *url.URL) string {
	c := *u
	c.Fragment = ""
	c.RawFragment = ""
	return c.String()
}

type partitionKey struct{}

// WithPartition returns a context whose requests read and write only the
// cache partition p. A browser passes the top-level site of the document
// that makes the request (such as "https://example.com", the Fetch
// Standard's network partition key) so that one site cannot tell from
// cache timing what another site's pages loaded. Entries in one partition
// are invisible to every other and to requests without a partition;
// unsafe methods invalidate only within their own partition. "" is the
// shared, unpartitioned cache.
func WithPartition(ctx context.Context, p string) context.Context {
	return context.WithValue(ctx, partitionKey{}, p)
}

func partitionOf(req *http.Request) string {
	p, _ := req.Context().Value(partitionKey{}).(string)
	return p
}

// PartitionKey returns the cache key of a request in partition p. It is
// Key(u) when p is "". A request with a Host override has a longer key;
// see [Transport.RoundTrip].
func PartitionKey(p string, u *url.URL) string {
	if p == "" {
		return Key(u)
	}
	// Length-prefixed, so no partition and URL pair can produce another
	// pair's key, and a leading space no URL serialization starts with.
	return " " + strconv.Itoa(len(p)) + ":" + p + " " + Key(u)
}

// hostOverride returns req.Host, in lower case, when it names another host
// than req.URL does, and "" otherwise. net/http sends req.Host as the Host
// field (:authority in HTTP/2) whatever the URL says, so such a request
// asks one server address for another site (a virtual host behind a load
// balancer, or a reverse proxy that passes the client's Host on).
func hostOverride(req *http.Request) string {
	if req.Host == "" || strings.EqualFold(req.Host, req.URL.Host) {
		return ""
	}
	return strings.ToLower(req.Host)
}

// requestKey returns the store key for u as requested by req in partition
// p: PartitionKey(p, u), and for a request with a Host override that key
// behind " h", the length of the host, ":", the host and a space. The
// entry is then apart both from other hosts asked at the same URL and from
// the entries of the URL that really has that host (#528). The prefix
// cannot be the start of another key: a partition key has a digit after
// its leading space.
func requestKey(p string, req *http.Request, u *url.URL) string {
	k := PartitionKey(p, u)
	if h := hostOverride(req); h != "" {
		k = " h" + strconv.Itoa(len(h)) + ":" + h + " " + k
	}
	return k
}

// ErrOnlyIfCached is returned by RoundTrip for an only-if-cached request
// when nothing usable is stored (the Fetch Standard's network error; an
// HTTP cache would answer 504).
var ErrOnlyIfCached = errors.New("httpcache: only-if-cached and nothing stored")

// ErrClosed is returned by RoundTrip after Close.
var ErrClosed = errors.New("httpcache: Transport closed")

// Close shuts the Transport down. It cancels background
// (stale-while-revalidate) revalidations and waits for them to return,
// stops all later writes to the Store (a response body still being read
// is no longer stored), calls CloseIdleConnections, empties the default
// MemoryStore if the Transport made one, and closes Store if it has a
// Close method (io.Closer), returning that error. After Close, RoundTrip
// returns ErrClosed; RoundTrip calls already running finish, reading the
// Store but not writing to it. A Store set by the caller is not emptied,
// so a DiskStore keeps its entries for the next run. Close is safe to
// call more than once and concurrently with RoundTrip; later calls return
// nil.
//
// Do not share a Store that has a Close method between Transports:
// closing one Transport closes the Store under the others. To share one,
// wrap it in a Store without a Close method and close it yourself after
// the last Transport.
func (t *Transport) Close() error {
	t.init()
	t.closeMu.Lock()
	if t.closed {
		t.closeMu.Unlock()
		return nil
	}
	t.closed = true
	t.bgCancel()
	t.closeMu.Unlock()
	t.bg.Wait()
	t.CloseIdleConnections()
	if t.ownStore != nil {
		t.ownStore.clear()
	}
	if c, ok := t.Store.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

// isClosed reports whether Close has been called.
func (t *Transport) isClosed() bool {
	t.closeMu.RLock()
	defer t.closeMu.RUnlock()
	return t.closed
}

// write runs f, a Store write for key, unless the Transport is closed.
// Writes for the same key do not overlap.
func (t *Transport) write(key string, f func()) {
	t.closeMu.RLock()
	defer t.closeMu.RUnlock()
	if !t.closed {
		h := fnv.New32a()
		io.WriteString(h, key)
		mu := &t.keyMu[h.Sum32()%uint32(len(t.keyMu))]
		mu.Lock()
		defer mu.Unlock()
		f()
	}
}

// CloseIdleConnections calls Base's CloseIdleConnections method, if it
// has one, so that http.Client.CloseIdleConnections reaches the network
// transport through the cache.
func (t *Transport) CloseIdleConnections() {
	t.init()
	if c, ok := t.Base.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// RoundTrip implements http.RoundTripper. It answers req from the Store
// when it may, and otherwise sends it, or a conditional request built from
// it, with Base.
//
// Only GET responses are stored. A HEAD request is answered from a stored
// GET response; a HEAD miss goes to the network and is not stored, and a
// HEAD whose revalidation gets a full response returns that response and
// leaves the stored GET response in place.
// Other methods are sent as they are; an unsafe one (not GET, HEAD,
// OPTIONS or TRACE) answered below 400 invalidates the stored entries for
// its URL and for a same-origin Location or Content-Location. A request
// with a Range field, in ModeNoStore, or with Cache-Control: no-store
// bypasses the cache: it is sent as is, nothing is read or stored, and
// Cache-Status says fwd=bypass.
//
// Entries are stored under PartitionKey of the request's partition and
// URL. A request whose Host field names another host than its URL (it
// asks one server address for another site, as a client does behind a
// load balancer) has entries of its own, apart from those of other hosts
// asked at the same URL and of the URL without the override: its key is
// " h", the length of the lower-cased Host, ":", that Host, a space, and
// then the PartitionKey.
//
// The mode comes from WithMode (ModeDefault without it). In ModeDefault
// the request's own fields can change it: Cache-Control: no-cache (or
// Pragma: no-cache with no Cache-Control) acts as ModeNoCache, and
// Cache-Control: only-if-cached as ModeOnlyIfCached. The request's
// max-age, min-fresh and max-stale directives are honoured.
//
// A stale response within its stale-while-revalidate window is returned
// at once and revalidated in the background: that request is detached
// from req's context (it is not cancelled with it, but keeps its values),
// times out after one minute, and runs at most once per key at a time.
//
// Errors: ErrOnlyIfCached in ModeOnlyIfCached (or for an only-if-cached
// request) when nothing usable is stored; otherwise Base's error, returned
// unchanged, unless a stored response may be served under
// stale-if-error. A 5xx response is not an error: it is returned (or,
// during revalidation within stale-if-error, replaced by the stored
// response). Store errors are not returned; see the package documentation.
//
// A stored response with must-revalidate is never served stale: max-stale,
// stale-while-revalidate and stale-if-error do not apply to it, and it is
// validated first (RFC 9111 5.2.2.2). Only ModeForceCache and
// ModeOnlyIfCached, which ask for the stored response whatever its age,
// still return it.
//
// As with any RoundTripper, the caller owns the returned response and must
// read and close its Body. A response marked "stored" is stored only when
// its Body is read to the end.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.init()
	if t.isClosed() {
		if req.Body != nil {
			req.Body.Close() // RoundTrip must close it, even on error
		}
		return nil, ErrClosed
	}
	if req.Method == "" {
		// net/http spells GET as an empty Method; never modify req.
		req = req.WithContext(req.Context())
		req.Method = http.MethodGet
	}
	mode := modeOf(req)
	partition := partitionOf(req)
	key := requestKey(partition, req, req.URL)
	if req.Method != "GET" && req.Method != "HEAD" {
		resp, err := t.Base.RoundTrip(req)
		if err == nil && !safeMethod(req.Method) && resp.StatusCode < 400 {
			t.invalidate(partition, req, resp)
		}
		if err == nil {
			setStatus(resp, "fwd=method")
		}
		return resp, err
	}
	reqCC := parseCacheControl(req.Header)
	if req.Header.Get("Range") != "" || mode == ModeNoStore || reqCC.has("no-store") {
		resp, err := t.Base.RoundTrip(req)
		if err == nil {
			setStatus(resp, "fwd=bypass")
		}
		return resp, err
	}
	if mode == ModeDefault {
		switch {
		case reqCC.has("no-cache"), len(reqCC) == 0 && strings.Contains(strings.ToLower(req.Header.Get("Pragma")), "no-cache"):
			mode = ModeNoCache
		case reqCC.has("only-if-cached"):
			mode = ModeOnlyIfCached
		}
	}

	var meta *Meta
	var body io.ReadCloser
	if mode != ModeReload {
		m, b, err := t.Store.Get(key)
		if err == nil {
			if varyMatches(m, req) {
				meta, body = m, b
			} else {
				b.Close()
			}
		}
	}
	if meta == nil {
		if mode == ModeOnlyIfCached {
			return nil, ErrOnlyIfCached
		}
		return t.fetch(req, key, nil, "fwd=miss")
	}

	now := t.Now()
	age := t.currentAge(meta, now)
	lifetime := t.freshness(meta)
	respCC := parseCacheControl(meta.Header)
	fresh := age < lifetime
	if fresh {
		if ma, ok := reqCC.seconds("max-age"); ok && age > ma {
			fresh = false
		}
		if mf, ok := reqCC.seconds("min-fresh"); ok && lifetime-age < mf {
			fresh = false
		}
	}
	mustValidate := respCC.has("no-cache")
	// Once stale, a must-revalidate response is not reused in any way
	// until the origin has validated it (RFC 9111 5.2.2.2): not for
	// max-stale, stale-while-revalidate or stale-if-error.
	strict := respCC.has("must-revalidate")
	staleOK := false
	if !fresh && !strict {
		if ms, ok := reqCC["max-stale"]; ok {
			if ms == "" {
				staleOK = true
			} else if d, ok := parseSeconds(ms); ok && age-lifetime <= d {
				staleOK = true
			}
		}
	}

	switch {
	case mode == ModeForceCache || mode == ModeOnlyIfCached:
		return t.serve(req, meta, body, age, "hit"), nil
	case mode == ModeNoCache || mustValidate:
		return t.revalidate(req, key, meta, body)
	case fresh || staleOK:
		return t.serve(req, meta, body, age, "hit"), nil
	}
	// Stale: within stale-while-revalidate, serve now and refresh in the
	// background.
	if swr, ok := respCC.seconds("stale-while-revalidate"); ok && !strict && age-lifetime <= swr {
		t.backgroundRevalidate(req, key, meta)
		return t.serve(req, meta, body, age, "hit; detail=stale-while-revalidate"), nil
	}
	return t.revalidate(req, key, meta, body)
}

func safeMethod(m string) bool {
	switch m {
	case "GET", "HEAD", "OPTIONS", "TRACE":
		return true
	}
	return false
}

// invalidate removes entries for the target URI and for same-origin
// Location and Content-Location (RFC 9111 4.4). With a Host override the
// server's origin has req.Host as its host, so the two fields are resolved
// and compared against that, and the entries removed are those of the
// same override. A server may also name itself by the address it was
// reached at, so with an override a field whose host is req.URL.Host is
// of the same origin too.
func (t *Transport) invalidate(partition string, req *http.Request, resp *http.Response) {
	k := requestKey(partition, req, req.URL)
	t.write(k, func() { t.Store.Delete(k) })
	target := req.URL
	if h := hostOverride(req); h != "" {
		c := *req.URL
		c.Host = req.Host
		target = &c
	}
	for _, h := range []string{"Location", "Content-Location"} {
		if v := resp.Header.Get(h); v != "" {
			if lu, err := target.Parse(v); err == nil && lu.Scheme == target.Scheme &&
				(lu.Host == target.Host || lu.Host == req.URL.Host) {
				lu.Host = req.URL.Host
				lk := requestKey(partition, req, lu)
				t.write(lk, func() { t.Store.Delete(lk) })
			}
		}
	}
}

// currentAge implements RFC 9111 4.2.3.
func (t *Transport) currentAge(m *Meta, now time.Time) time.Duration {
	ageValue := time.Duration(0)
	if v, ok := parseSeconds(m.Header.Get("Age")); ok {
		ageValue = v
	}
	date, ok := parseHTTPDate(m.Header.Get("Date"))
	if !ok {
		date = m.ResponseTime
	}
	apparent := m.ResponseTime.Sub(date)
	if apparent < 0 {
		apparent = 0
	}
	delay := m.ResponseTime.Sub(m.RequestTime)
	corrected := ageValue + delay
	initial := max(apparent, corrected)
	return initial + now.Sub(m.ResponseTime)
}

var heuristicStatus = map[int]bool{200: true, 203: true, 204: true, 206: true, 300: true, 301: true, 308: true, 404: true, 405: true, 410: true, 414: true, 501: true}

// freshness implements RFC 9111 4.2.1 and 4.2.2.
func (t *Transport) freshness(m *Meta) time.Duration {
	cc := parseCacheControl(m.Header)
	if cc.has("max-age") {
		d, ok := cc.seconds("max-age")
		if !ok {
			return 0 // invalid max-age: stale (5.2.2.1)
		}
		return d
	}
	date, ok := parseHTTPDate(m.Header.Get("Date"))
	if !ok {
		date = m.ResponseTime
	}
	if ev := m.Header.Values("Expires"); len(ev) > 0 {
		exp, ok := parseHTTPDate(ev[0])
		if !ok || len(ev) > 1 {
			return 0
		}
		return exp.Sub(date)
	}
	if heuristicStatus[m.Status] || cc.has("public") {
		if lm, ok := parseHTTPDate(m.Header.Get("Last-Modified")); ok && lm.Before(date) {
			d := time.Duration(float64(date.Sub(lm)) * t.HeuristicFraction)
			return min(d, t.HeuristicMax)
		}
	}
	return 0
}

func normalizeVary(vs []string) string {
	var parts []string
	for _, v := range vs {
		for _, p := range strings.Split(v, ",") {
			parts = append(parts, strings.Join(strings.Fields(p), " "))
		}
	}
	return strings.Join(parts, ",")
}

func varyNames(h http.Header) ([]string, bool) {
	var names []string
	for _, v := range h.Values("Vary") {
		for _, n := range strings.Split(v, ",") {
			n = strings.ToLower(strings.TrimSpace(n))
			if n == "*" {
				return nil, false
			}
			if n != "" {
				names = append(names, n)
			}
		}
	}
	sort.Strings(names)
	return names, true
}

func varyMatches(m *Meta, req *http.Request) bool {
	names, ok := varyNames(m.Header)
	if !ok {
		return false
	}
	for _, n := range names {
		if normalizeVary(req.Header.Values(n)) != m.VaryHeader[n] {
			return false
		}
	}
	return true
}

// serve builds a response from a stored entry.
func (t *Transport) serve(req *http.Request, m *Meta, body io.ReadCloser, age time.Duration, status string) *http.Response {
	h := m.Header.Clone()
	h.Set("Age", strconv.FormatInt(int64(age/time.Second), 10))
	major, minor, ok := http.ParseHTTPVersion(m.Proto)
	if !ok {
		major, minor = 1, 1
	}
	resp := &http.Response{
		Status:        fmt.Sprintf("%d %s", m.Status, http.StatusText(m.Status)),
		StatusCode:    m.Status,
		Proto:         m.Proto,
		ProtoMajor:    major,
		ProtoMinor:    minor,
		Header:        h,
		ContentLength: m.BodySize,
		Request:       req,
		Body:          body,
	}
	if req.Method == "HEAD" {
		body.Close()
		resp.Body = http.NoBody
	}
	setStatus(resp, status)
	return resp
}

// storable reports whether a response may be stored (RFC 9111 3).
func (t *Transport) storable(req *http.Request, resp *http.Response) bool {
	// A 304 here answers a conditional request the caller made itself; it
	// has no body, and storing it would answer later plain requests with
	// 304 too.
	if req.Method != "GET" || resp.StatusCode == 206 || resp.StatusCode == 304 || resp.StatusCode < 200 {
		return false
	}
	cc := parseCacheControl(resp.Header)
	if cc.has("no-store") || parseCacheControl(req.Header).has("no-store") {
		return false
	}
	if _, ok := varyNames(resp.Header); !ok {
		return false
	}
	if cc.has("max-age") || cc.has("public") || cc.has("private") || cc.has("no-cache") || resp.Header.Get("Expires") != "" {
		return true
	}
	return heuristicStatus[resp.StatusCode]
}

func (t *Transport) metaFor(req *http.Request, resp *http.Response, reqTime, respTime time.Time) *Meta {
	// Cache-Status is stored as the origin server and upstream caches sent
	// it; this cache's own member is added to each response it returns.
	h := resp.Header.Clone()
	for _, k := range []string{"Connection", "Keep-Alive", "Proxy-Connection", "Transfer-Encoding", "Upgrade", "Set-Cookie"} {
		h.Del(k)
	}
	m := &Meta{URL: Key(req.URL), Status: resp.StatusCode, Proto: resp.Proto, Header: h, RequestTime: reqTime, ResponseTime: respTime}
	if names, ok := varyNames(resp.Header); ok && len(names) > 0 {
		m.VaryHeader = map[string]string{}
		for _, n := range names {
			m.VaryHeader[n] = normalizeVary(req.Header.Values(n))
		}
	}
	return m
}

// fetch sends req to the network and stores a storable response as its
// body is read.
func (t *Transport) fetch(req *http.Request, key string, _ *Meta, status string) (*http.Response, error) {
	reqTime := t.Now()
	resp, err := t.Base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	respTime := t.Now()
	if !t.storable(req, resp) {
		setStatus(resp, status)
		return resp, nil
	}
	m := t.metaFor(req, resp, reqTime, respTime)
	if resp.ContentLength > t.MaxEntryBytes {
		setStatus(resp, status)
		return resp, nil
	}
	resp.Body = &teeBody{rc: resp.Body, t: t, key: key, meta: m, limit: t.MaxEntryBytes}
	setStatus(resp, status+"; stored")
	return resp, nil
}

// teeBody copies a response body into the store once it has been read to
// the end.
type teeBody struct {
	rc    io.ReadCloser
	t     *Transport
	key   string
	meta  *Meta
	buf   bytes.Buffer
	limit int64
	over  bool
	done  bool
}

func (b *teeBody) Read(p []byte) (int, error) {
	n, err := b.rc.Read(p)
	if n > 0 && !b.over {
		if int64(b.buf.Len()+n) > b.limit {
			b.over = true
			b.buf = bytes.Buffer{}
		} else {
			b.buf.Write(p[:n])
		}
	}
	if err == io.EOF && !b.done && !b.over {
		b.done = true
		b.meta.BodySize = int64(b.buf.Len())
		b.t.write(b.key, func() { b.t.Store.Put(b.key, b.meta, b.buf.Bytes()) })
	}
	return n, err
}

func (b *teeBody) Close() error { return b.rc.Close() }

// conditional returns a copy of req with validators from m.
func conditional(req *http.Request, m *Meta) *http.Request {
	r := req.Clone(req.Context())
	if et := m.Header.Get("ETag"); et != "" {
		r.Header.Set("If-None-Match", et)
	}
	if lm := m.Header.Get("Last-Modified"); lm != "" {
		r.Header.Set("If-Modified-Since", lm)
	}
	return r
}

// revalidate sends a conditional request and updates the stored entry
// with a 304 (RFC 9111 4.3).
func (t *Transport) revalidate(req *http.Request, key string, m *Meta, body io.ReadCloser) (*http.Response, error) {
	hasValidator := m.Header.Get("ETag") != "" || m.Header.Get("Last-Modified") != ""
	if !hasValidator {
		body.Close()
		return t.fetch(req, key, nil, "fwd=stale")
	}
	creq := conditional(req, m)
	reqTime := t.Now()
	resp, err := t.Base.RoundTrip(creq)
	respCC := parseCacheControl(m.Header)
	if err != nil || resp.StatusCode >= 500 {
		// stale-if-error (RFC 5861 4), which must-revalidate overrides
		// (RFC 9111 5.2.2.2): the caller then gets the error or the 5xx.
		if sie, ok := respCC.seconds("stale-if-error"); ok && !respCC.has("must-revalidate") {
			age := t.currentAge(m, t.Now())
			if age-t.freshness(m) <= sie {
				if resp != nil {
					resp.Body.Close()
				}
				return t.serve(req, m, body, age, "hit; detail=stale-if-error"), nil
			}
		}
		body.Close()
		if err != nil {
			return nil, err
		}
		setStatus(resp, "fwd=stale")
		return resp, nil
	}
	respTime := t.Now()
	if resp.StatusCode != http.StatusNotModified {
		body.Close()
		if !t.storable(req, resp) {
			// A HEAD's 200 is never stored; it must not throw away the
			// stored GET response either.
			if req.Method == http.MethodGet {
				t.write(key, func() { t.Store.Delete(key) })
			}
			setStatus(resp, "fwd=stale")
			return resp, nil
		}
		nm := t.metaFor(req, resp, reqTime, respTime)
		if resp.ContentLength > t.MaxEntryBytes {
			setStatus(resp, "fwd=stale")
			return resp, nil
		}
		resp.Body = &teeBody{rc: resp.Body, t: t, key: key, meta: nm, limit: t.MaxEntryBytes}
		setStatus(resp, "fwd=stale; stored")
		return resp, nil
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if !validates(resp.Header, m.Header) {
		// The 304 is about some other representation (RFC 9111 4.3.4):
		// it must not update this one, and says nothing about its body.
		body.Close()
		return t.fetch(req, key, nil, "fwd=stale")
	}
	nm := updateHeaders(m, resp.Header)
	nm.RequestTime, nm.ResponseTime = reqTime, respTime
	t.write(key, func() {
		// Another request may have stored a different response under key
		// (another Vary variant, or a reload) since m was read: the 304
		// validated m, so it must not land on that one's body (#456).
		cur, cb, err := t.Store.Get(key)
		if err != nil {
			return
		}
		cb.Close()
		if sameEntry(cur, m) {
			t.Store.UpdateMeta(key, nm)
		}
	})
	return t.serve(req, nm, body, t.currentAge(nm, t.Now()), "fwd=stale; fwd-status=304"), nil
}

// sameEntry reports whether stored entries a and b are the same stored
// response: same status, times, body size, selecting request fields and
// validators.
func sameEntry(a, b *Meta) bool {
	if a.Status != b.Status || a.BodySize != b.BodySize ||
		!a.RequestTime.Equal(b.RequestTime) || !a.ResponseTime.Equal(b.ResponseTime) ||
		len(a.VaryHeader) != len(b.VaryHeader) ||
		a.Header.Get("ETag") != b.Header.Get("ETag") ||
		a.Header.Get("Last-Modified") != b.Header.Get("Last-Modified") {
		return false
	}
	for k, v := range a.VaryHeader {
		if w, ok := b.VaryHeader[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// validates reports whether a 304 with header h may update the stored
// response with header stored (RFC 9111 4.3.4). A strong ETag in the 304
// selects only a stored response with the same strong ETag; a weak one
// matches by weak comparison; with no ETag, a Last-Modified must equal the
// stored one. A 304 with no validator at all answers the validators this
// cache sent, which all came from the stored response, so it is accepted.
func validates(h, stored http.Header) bool {
	if et := h.Get("ETag"); et != "" {
		st := stored.Get("ETag")
		if st == "" {
			return false
		}
		if !strings.HasPrefix(et, "W/") {
			return st == et
		}
		return strings.TrimPrefix(st, "W/") == strings.TrimPrefix(et, "W/")
	}
	if lm := h.Get("Last-Modified"); lm != "" {
		return lm == stored.Get("Last-Modified")
	}
	return true
}

// updateHeaders updates a stored response with a 304's fields (RFC 9111
// 3.2): each field in the 304 replaces the stored one, except framing
// fields. That includes Cache-Status, which then describes how the
// upstream caches handled this validation.
func updateHeaders(m *Meta, h http.Header) *Meta {
	nm := cloneMeta(m)
	for k, vs := range h {
		switch k {
		case "Content-Length", "Content-Encoding", "Transfer-Encoding", "Content-Range", "Connection", "Keep-Alive", "Set-Cookie":
			continue
		}
		nm.Header[k] = append([]string(nil), vs...)
	}
	return &nm
}

func (t *Transport) backgroundRevalidate(req *http.Request, key string, m *Meta) {
	t.closeMu.RLock()
	defer t.closeMu.RUnlock()
	if t.closed {
		return
	}
	if _, busy := t.inflight.LoadOrStore(key, true); busy {
		return
	}
	t.bg.Add(1)
	r := req.Clone(context.WithoutCancel(req.Context()))
	go func() {
		defer t.bg.Done()
		defer t.inflight.Delete(key)
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		stop := context.AfterFunc(t.bgCtx, cancel) // Close cancels it
		defer stop()
		r = r.WithContext(ctx)
		_, body, err := t.Store.Get(key)
		if err != nil {
			return
		}
		resp, err := t.revalidate(r, key, m, body)
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()
}
