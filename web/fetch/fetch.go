// Package fetch is a Go implementation sketch of the WHATWG Fetch Standard
// for a browser: requests with modes, credentials, redirect and cache
// modes, response tainting, CORS (including the preflight and its cache),
// Referrer-Policy, Sec-Fetch-* metadata, mixed content, a simplified ORB,
// and the COOP/COEP/CORP headers as data. It runs on Go's net/http
// (HTTP/1.1 and HTTP/2) and radlib's net/http3, and uses net/cookiejar,
// net/httpcache, net/mimesniff, net/dataurl, net/bloburl and the
// compress/brotli and compress/zstd decoders.
//
// STATUS: API SKETCH. Bodies panic with "sketch"; DESIGN.md in this
// directory is the specification of intent and the review target.
//
// Fetch is the "main fetch" algorithm. It is not a drop-in
// http.RoundTripper: a browser request carries an initiator origin,
// destination and policy state that http.Request cannot express, and the
// result is a filtered response whose visible parts depend on tainting.
// net/http is used only below the [Network] seam.
//
// # Concurrency
//
// [Fetcher] is safe for concurrent use, and its [Hooks] run concurrently
// across fetches, so hook functions must be goroutine-safe. A [Client]'s
// fields are fixed after construction; its policy container is replaced
// atomically (see [Client.SetPolicy]). [Request], [Response], [Body] and
// [Header] values are not goroutine-safe: one goroutine owns each.
// [Fetcher.Fetch] never mutates the Request it is given; it works on a copy.
// The same Request may be fetched again only if its Body is nil or has a
// Source (otherwise the first fetch consumed it); [Request.Clone] has the
// same condition. Callbacks.ProcessRedirect and ProcessResponse run on the
// goroutine that called Fetch; ProcessEndOfBody runs on the goroutine that
// reads the body to EOF, which may be another one.
package fetch

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	neturl "net/url"
	"sync/atomic"
	"time"

	"git.radon.win/radon/radlib-go/net/cookiejar"
	"git.radon.win/radon/radlib-go/net/httpcache"
	"git.radon.win/radon/radlib-go/net/url"
	"git.radon.win/radon/radlib-go/web/origin"
)

// Mode is the request mode.
type Mode uint8

// Request modes. The zero value is ModeNoCORS, as in the Fetch Standard
// default; use [NewRequest], which sets the mode explicitly.
const (
	ModeNoCORS     Mode = iota // cross-origin allowed, response opaque; needs RedirectFollow
	ModeCORS                   // cross-origin allowed only with CORS headers
	ModeSameOrigin             // cross-origin fails
	ModeNavigate               // document navigation
	ModeWebSocket              // WebSocket handshake
)

// CredentialsMode says whether cookies, HTTP auth and client certificates
// are sent and stored.
type CredentialsMode uint8

// Credentials modes. The zero value is the safest, CredentialsOmit.
const (
	CredentialsOmit CredentialsMode = iota
	CredentialsSameOrigin
	CredentialsInclude
)

// RedirectMode says what to do with 3xx responses. The zero value follows.
type RedirectMode uint8

// Redirect modes.
const (
	RedirectFollow RedirectMode = iota
	RedirectError
	RedirectManual // return an opaque-redirect filtered response
)

// Tainting is the response tainting of a request. It only escalates:
// basic to cors to opaque, never back.
type Tainting uint8

// Response tainting values.
const (
	TaintBasic  Tainting = iota // same-origin, and data: URLs: everything visible
	TaintCORS                   // cross-origin allowed by CORS: safelisted and exposed headers only
	TaintOpaque                 // cross-origin no-cors: status 0, no headers, no body
)

// Escalate returns the greater of t and next.
func (t Tainting) Escalate(next Tainting) Tainting { panic("sketch") }

// Destination is the request destination (what the response will be used
// for). It drives Sec-Fetch-Dest, Accept defaults, mixed-content class and
// ORB. The empty Destination is fetch() and XHR.
type Destination string

// Common destinations.
const (
	DestEmpty         Destination = ""
	DestDocument      Destination = "document"
	DestIframe        Destination = "iframe"
	DestScript        Destination = "script"
	DestStyle         Destination = "style"
	DestImage         Destination = "image"
	DestFont          Destination = "font"
	DestAudio         Destination = "audio"
	DestVideo         Destination = "video"
	DestWorker        Destination = "worker"
	DestManifest      Destination = "manifest"
	DestReport        Destination = "report"
	DestServiceWorker Destination = "serviceworker"
)

// CacheMode is the Fetch cache mode. It is net/httpcache's enum, so it is
// passed through unchanged.
type CacheMode = httpcache.Mode

// Cache modes of the Fetch Standard.
const (
	CacheDefault      = httpcache.ModeDefault
	CacheNoStore      = httpcache.ModeNoStore
	CacheReload       = httpcache.ModeReload
	CacheNoCache      = httpcache.ModeNoCache
	CacheForceCache   = httpcache.ModeForceCache
	CacheOnlyIfCached = httpcache.ModeOnlyIfCached
)

// Client is the environment a request is made from: the "environment
// settings object" reduced to what fetch needs. A Client is built once per
// document or worker and not mutated afterwards.
type Client struct {
	// Origin is the client's origin; it becomes the request origin.
	Origin origin.Origin
	// TopLevelSite is the site of the top-level traversable; with
	// CrossSiteAncestor it forms the partition key (section 16 of
	// DESIGN.md).
	TopLevelSite origin.Site
	// SiteForCookies is the first-party site for SameSite cookie
	// decisions: the top-level site, or an opaque Site when any ancestor
	// frame is cross-site to it.
	SiteForCookies origin.Site
	// CrossSiteAncestor is true when any ancestor frame is cross-site with
	// the top-level site. It feeds the partition key and the cookie
	// context.
	CrossSiteAncestor bool
	// URL is the client's URL, the base for the client referrer.
	URL *url.URL
	// Secure reports a secure context.
	Secure bool
	// ProhibitsMixedContent is true when mixed content must be blocked: the
	// "prohibits mixed security contexts" algorithm, true if the client or
	// any ancestor is potentially trustworthy. It is not the same as
	// Secure: an http iframe inside an https page prohibits mixed content
	// but is not a secure context.
	ProhibitsMixedContent bool
	policy                atomic.Pointer[PolicyContainer]
	// StorageKey keys blob URL access and storage.
	StorageKey origin.StorageKey
}

// Policy returns the client's current policy container. The container it
// returns is immutable.
func (c *Client) Policy() *PolicyContainer { panic("sketch") }

// SetPolicy publishes a new policy container, copy-on-write: callers build
// a modified copy (a <meta> CSP, a <meta name=referrer>) and publish it. A
// request already in flight keeps the container it started with. A Client
// must not be copied after first use because it holds an atomic pointer.
func (c *Client) SetPolicy(p *PolicyContainer) { panic("sketch") }

// PolicyContainer carries the response-derived policies that apply to a
// client. A published container is immutable. The CSP list is opaque here;
// web/csp supplies its type later.
type PolicyContainer struct {
	COEP                 COEP
	COOP                 COOP
	ReferrerPolicy       ReferrerPolicy
	UpgradeInsecure      bool  // upgrade-insecure-requests in force
	BlockAllMixedContent bool  // legacy block-all-mixed-content
	CSP                  []any // parsed policies; type owned by web/csp
}

// ReferrerKind says where a request's referrer comes from. The zero value
// is ReferrerNone, so a forgotten field sends no referrer.
type ReferrerKind uint8

// Referrer kinds.
const (
	ReferrerNone   ReferrerKind = iota // "no-referrer"
	ReferrerClient                     // explicit sentinel: use Client.URL
	ReferrerURL                        // a specific URL
)

// Referrer is a request's referrer. After the first determination it is
// always ReferrerNone or ReferrerURL; a redirect recomputes it from that
// value, never from the client again, so it cannot grow back.
type Referrer struct {
	Kind ReferrerKind
	URL  *url.URL // for ReferrerURL
}

// Header returns the Referer header value, or "" for ReferrerNone.
func (r Referrer) Header() string { panic("sketch") }

// Request is a Fetch request. Fields are the Fetch Standard's, in Go
// naming. Create one with [NewRequest] or [NewPotentialCORSRequest] so
// defaults are applied. [Fetcher.Fetch] does not modify it.
type Request struct {
	Method string
	// URL is the current URL; URLList[0] is the original and URL is the last
	// entry.
	URL     *url.URL
	URLList []*url.URL

	Header Header

	// Body is the request body, or nil. A Body with no Source cannot be
	// replayed, so a 307/308 redirect or an auth retry fails for it.
	Body *Body

	// Client is nil only for requests the browser itself starts; those also
	// set BrowserInitiated.
	Client *Client
	// Origin is the request origin: the initiator's origin, or the zero
	// (invalid) Origin, which fails closed. There is no "client" sentinel
	// here; NewRequest copies Client.Origin.
	Origin origin.Origin
	// OriginTainted is the spec's "tainted origin flag": set on a redirect
	// only when the location's origin differs from the current URL's
	// origin AND the request origin differs from the current URL's origin.
	// A -> B still sends Origin: A; A -> B -> C sends null once B differs
	// from A and C from B. Once set it stays set. Fetch ignores any value
	// the caller sets: it starts false on its copy and computes the flag.
	OriginTainted bool

	Mode        Mode
	Credentials CredentialsMode
	Redirect    RedirectMode
	Cache       CacheMode
	Destination Destination

	Referrer       Referrer
	ReferrerPolicy ReferrerPolicy // empty: the client's policy

	// Integrity is the SRI metadata, checked by web/sri over the body.
	Integrity string

	// UnsafeRequest is true for requests from fetch() and XHR (script).
	// Only unsafe cors requests may preflight; HTML element loads and
	// navigations never preflight.
	UnsafeRequest bool
	// UseCORSPreflight forces a preflight (an upload listener on an XHR).
	UseCORSPreflight bool
	// BrowserInitiated is true for address bar, reload and other requests
	// with no initiator. It survives redirects and gives Sec-Fetch-Site:
	// none.
	BrowserInitiated bool
	// UserActivated is Sec-Fetch-User, navigations only.
	UserActivated bool
	// TopLevelNav is true for a main-frame navigation (cookie context).
	TopLevelNav bool
	// Reload marks a user reload, which must revalidate.
	Reload bool

	Keepalive bool
	// Urgency is the RFC 9218 urgency and Incremental the incremental
	// flag, sent in the Priority header and passed to transports.
	Urgency     Urgency
	Incremental bool
	// FetchPriority is the HTML fetchpriority attribute hint. It is an
	// input to choosing Urgency (resource type, hint and position), not a
	// wire value.
	FetchPriority FetchPriority

	// CSP is the per-request state web/csp needs.
	CSP RequestCSP
	// Initiator is for devtools only.
	Initiator Initiator

	// Callbacks are per-request, for navigation: see [Callbacks].
	Callbacks *Callbacks

	// BlobEntry is the blob URL entry resolved when the URL was parsed, so
	// revoking the URL after fetch() was called still works. nil for other
	// schemes.
	BlobEntry *BlobEntry
	// ResponseTainting is the current tainting, maintained by Fetch on its
	// copy and exposed here for hooks. Fetch ignores any value the caller
	// sets: it starts at basic and only escalates.
	ResponseTainting Tainting
}

// RequestCSP is the CSP-related request state, typed so CSP does not hide
// in a map.
type RequestCSP struct {
	Nonce          string
	ParserMetadata ParserMetadata
	// RenderBlocking and similar flags are added when web/csp is designed.
}

// ParserMetadata says whether the parser inserted the element that made the
// request.
type ParserMetadata uint8

// Parser metadata values.
const (
	ParserNone ParserMetadata = iota
	ParserInserted
	ParserNotInserted
)

// Urgency is the RFC 9218 urgency. The zero value means "default" (3), not
// the highest urgency 0: it is stored as urgency+1. Build one with
// [NewUrgency] and read it with [Urgency.Value].
type Urgency uint8

// NewUrgency returns the Urgency for an RFC 9218 value 0 (highest) to 7;
// out of range values are clamped.
func NewUrgency(u int) Urgency { panic("sketch") }

// Value returns the RFC 9218 urgency 0 to 7; the zero Urgency gives 3.
func (u Urgency) Value() int { panic("sketch") }

// FetchPriority is the fetchpriority attribute hint.
type FetchPriority uint8

// Fetch priority hints.
const (
	FetchPriorityAuto FetchPriority = iota
	FetchPriorityHigh
	FetchPriorityLow
)

// Initiator describes who started a request, for devtools.
type Initiator string

// NewRequest returns a request for rawURL with Fetch defaults: GET,
// mode no-cors, credentials same-origin, redirect follow, default cache,
// referrer ReferrerClient, origin Client.Origin. If the URL is a blob: URL
// the entry is resolved now through Options.ResolveBlob, which the caller
// passes via f. It returns an error if the URL does not parse.
func (f *Fetcher) NewRequest(rawURL string, client *Client) (*Request, error) { panic("sketch") }

// CORSSetting is the HTML crossorigin attribute state.
type CORSSetting uint8

// CORS settings.
const (
	CORSNone           CORSSetting = iota // no attribute
	CORSAnonymous                         // crossorigin="" or "anonymous"
	CORSUseCredentials                    // crossorigin="use-credentials"
)

// NewPotentialCORSRequest is the HTML "create a potential-CORS request":
// no attribute gives mode no-cors with credentials include (element loads
// send cookies cross-origin); anonymous gives cors with same-origin
// credentials; use-credentials gives cors with include. UnsafeRequest is
// false, so these never preflight.
func (f *Fetcher) NewPotentialCORSRequest(rawURL string, client *Client, dest Destination, setting CORSSetting) (*Request, error) {
	panic("sketch")
}

// Validate reports an invalid combination: ModeNoCORS with a redirect mode
// other than RedirectFollow, ModeNavigate with a non-GET body, ModeWebSocket
// with a non-GET method, forbidden methods and headers.
func (r *Request) Validate() error { panic("sketch") }

// Clone returns a deep copy that can be sent independently; the body is
// teed.
func (r *Request) Clone() *Request { panic("sketch") }

// HTTPRequest builds the net/http request for one hop, the only place the
// seam is crossed. Go re-escapes URL.Path ("/a%2fb|c" would go out as
// "/a/b%7Cc"), so the result sets URL.Opaque to the WHATWG serialized path
// plus "?" and query, leaves Path and RawQuery empty, and sets Host. Special
// cases:
//
//   - A path that starts with "//" (http://x//evil.example/p) would be
//     re-read by Go as authority evil.example, so for that case Opaque is
//     "//" + authority + path, which RequestURI() renders as an absolute
//     URL with the right authority.
//   - Through a plain-http proxy the request line must be absolute-form;
//     the builder leaves Opaque in origin-form and the Network (or the
//     proxy-aware transport) emits absolute-form, which a seam test checks.
//     https targets use CONNECT and origin-form.
//   - It returns an error if the target contains SP or any CTL byte (0x00
//     to 0x20, 0x7F), which would split the request line.
//
// The context carries the values read by [PartitionFrom], [CredentialsFrom],
// [UrgencyFrom] and the cache mode.
func (r *Request) HTTPRequest(ctx context.Context) (*http.Request, error) { panic("sketch") }

// Partition is the network isolation key of a request. It keys the cache
// and, together with the credentials mode, the connection pool.
type Partition struct {
	TopLevelSite      origin.Site
	CrossSiteAncestor bool
}

// Key returns a stable string for use as a cache or map key.
func (p Partition) Key() string { panic("sketch") }

// PartitionFrom returns the partition stored in a request context by
// [Request.HTTPRequest].
func PartitionFrom(ctx context.Context) (Partition, bool) { panic("sketch") }

// CredentialsFrom returns the effective credentials flag for this hop
// (after same-origin and redirect evaluation): true when cookies, auth and
// client certificates may be used. It is part of the pool key: a connection
// that carried credentials must not serve an anonymous request.
func CredentialsFrom(ctx context.Context) bool { panic("sketch") }

// UrgencyFrom returns the RFC 9218 urgency and incremental flag.
func UrgencyFrom(ctx context.Context) (Urgency, bool, bool) { panic("sketch") }

// Header is a header list; Fetch rules (forbidden request headers, combining
// values) are functions in this package over http.Header.
type Header = http.Header

// Body is a streaming body, read once. Source, if set, lets it be replayed
// for redirects and auth retries.
type Body struct {
	Stream io.ReadCloser
	Length int64 // -1 when unknown
	// Source returns a fresh stream of the same bytes, or nil if the body
	// cannot be replayed (a ReadableStream).
	Source func() (io.ReadCloser, error)
	// ContentType is the type implied by the body source.
	ContentType string
}

// FormEntry is one name/value pair of a form submission. File parts set
// Filename and Reader.
type FormEntry struct {
	Name, Value string
	Filename    string
	ContentType string
	Reader      io.Reader
}

// NewURLEncodedBody builds an application/x-www-form-urlencoded body.
// encode converts a string to the bytes of the document's character
// encoding (not always UTF-8) before percent-encoding; unmappable runes
// become &#NNNN; per the HTML form encoding algorithm.
func NewURLEncodedBody(entries []FormEntry, encode func(string) []byte) *Body {
	panic("sketch")
}

// NewMultipartBody builds a multipart/form-data body with HTML's escaping,
// not Go's mime/multipart: in names and filenames HTML percent-encodes
// 0x22 ("), CR and LF (%22, %0D, %0A), where mime/multipart backslash-
// escapes quotes. The boundary is random per body. The body is replayable
// when every file Reader is an io.ReadSeeker.
func NewMultipartBody(entries []FormEntry, encode func(string) []byte) *Body {
	panic("sketch")
}

// BlobEntry is a blob URL entry captured at URL-parse time.
type BlobEntry struct {
	Key         origin.StorageKey // creator; checked with Resolver.BlobAccessible
	ContentType string
	Length      int64
	Open        func() (io.ReadCloser, error)
}

// Type is the response type, i.e. which filtered view the caller has.
type Type uint8

// Response types. The zero value is TypeError.
const (
	TypeError Type = iota
	TypeBasic
	TypeCORS
	TypeDefault
	TypeOpaque
	TypeOpaqueRedirect
)

// Response is a Fetch response, already filtered according to the request
// tainting: an opaque response has Status 0, no headers and no body. Page
// bindings wrap only this filtered view. Loaders (image decoder, script
// executor) read [Response.Internal]. ORB is the guard that decides what an
// opaque Internal.Body may deliver.
type Response struct {
	Type       Type
	Status     int
	StatusText string
	Header     Header
	Body       io.ReadCloser // decoded body of the filtered view; nil for opaque types
	URL        *url.URL
	URLList    []*url.URL
	Redirected bool

	// Internal is the unfiltered response. Always set by Fetch.
	Internal *InternalResponse

	Timing Timing
	// Cache says how the HTTP cache was involved. It carries the data of
	// the Cache-Status header that net/httpcache added, which fetch removes
	// from Header and Internal.Header.
	Cache CacheInfo
}

// Close releases the connection and every layer of the body (decoder,
// cache tee, network) whether or not the body was read, and whether Body
// or Internal.Body is the one in use. It is idempotent and safe to call
// after cancel.
func (r *Response) Close() error { panic("sketch") }

// InternalResponse is the network-level response before filtering.
type InternalResponse struct {
	Status int
	Header Header
	Proto  string // "HTTP/1.1", "HTTP/2.0", "HTTP/3.0"
	// Body is the decoded body (Content-Encoding removed), streaming.
	// Raw is the wire body, still encoded; only the cache and devtools
	// read it. Reading one consumes the other.
	Body io.ReadCloser
	Raw  io.ReadCloser

	Conn ConnInfo

	COOP COOP
	COEP COEP
	CORP CORP
	// ReferrerPolicy from the Referrer-Policy header, empty if none.
	ReferrerPolicy ReferrerPolicy
	// CSPHeaders holds raw Content-Security-Policy and -Report-Only values.
	CSPHeaders []string
	// Disposition is the parsed Content-Disposition, for the download
	// decision made by navigation.
	Disposition Disposition
	// Sniffed is the MIME type after net/mimesniff when sniffing applies.
	Sniffed string
}

// Disposition is a parsed Content-Disposition header.
type Disposition struct {
	Present    bool
	Attachment bool
	Filename   string // filename* preferred, sanitized, "" if none
}

// ConnInfo is connection metadata for the TLS UI and mixed-content logic.
// net/http3 leaves http.Response.TLS nil, so for HTTP/3 the value comes
// from the [ConnStateSource] a Network may implement.
type ConnInfo struct {
	TLS        *tls.ConnectionState // nil for plain http
	ALPN       string
	RemoteAddr string
	Reused     bool
}

// ConnStateSource is implemented by a Network that can report the TLS
// state http.Response.TLS cannot carry (HTTP/3).
type ConnStateSource interface {
	ConnState(resp *http.Response) (ConnInfo, bool)
}

// CacheInfo says how the HTTP cache was involved.
type CacheInfo struct {
	Status CacheStatus
	// Detail is the parameters of net/httpcache's Cache-Status field.
	Detail string
}

// CacheStatus is the cache outcome.
type CacheStatus uint8

// Cache statuses.
const (
	CacheMiss CacheStatus = iota
	CacheHit
	CacheRevalidated
	CacheBypass
)

// Timing is a per-fetch timeline (Resource Timing subset).
type Timing struct {
	Start, DNSStart, ConnectStart, SecureStart, RequestStart, ResponseStart, ResponseEnd time.Time
	TransferSize, EncodedSize, DecodedSize                                               int64
}

// NetworkError is a Fetch "network error": every failure the spec collapses
// into one opaque type error for script. Reason and Detail are for devtools
// and console messages and must not reach page script.
type NetworkError struct {
	Reason Reason
	Detail string
	Err    error
	// Cert is set when Reason is ReasonCertificate.
	Cert *CertificateError
}

// Reason classifies a [NetworkError].
type Reason uint8

// Network error reasons.
const (
	ReasonOther        Reason = iota
	ReasonCORS                // CORS check or preflight failed
	ReasonMixedContent        // blocked as mixed content
	ReasonCSP                 // blocked by CSP
	ReasonORB                 // blocked by opaque response blocking
	ReasonCORP                // blocked by Cross-Origin-Resource-Policy
	ReasonCOEP                // blocked by COEP
	ReasonRedirect            // redirect error (mode error, limit, bad scheme)
	ReasonBadScheme           // scheme not fetchable
	ReasonPort                // blocked port
	ReasonAborted             // context canceled or deadline
	ReasonDecode              // Content-Encoding failure or limit exceeded
	ReasonIntegrity           // SRI mismatch
	ReasonNetwork             // DNS, connection
	ReasonCertificate         // TLS certificate failure; see NetworkError.Cert
	ReasonBlob                // blob URL missing, revoked or not accessible
)

func (e *NetworkError) Error() string { panic("sketch") }

// Unwrap returns the underlying error.
func (e *NetworkError) Unwrap() error { return e.Err }

// CertificateError describes a failed certificate verification with enough
// data for an interstitial: the host, the presented chain and the cause.
type CertificateError struct {
	Host  string
	Chain []*x509.Certificate
	Err   error // an x509 error such as x509.UnknownAuthorityError
	// HSTS is true when the host is under HSTS; the user cannot override.
	HSTS bool
}

// CertExceptionStore records per-host, per-certificate user exceptions. It
// is consulted only for non-HSTS hosts: for an HSTS host Fetch never calls
// Allowed, so an exception cannot override a certificate error there.
type CertExceptionStore interface {
	// Allowed reports whether the user has accepted this exact leaf
	// certificate (by SHA-256) for host.
	Allowed(host string, leafSHA256 [32]byte) bool
	// Add records an exception, called by the UI after consent.
	Add(host string, leafSHA256 [32]byte, expires time.Time)
}

// AuthChallenge is a 401 or 407 challenge.
type AuthChallenge struct {
	Proxy   bool   // 407
	Scheme  string // "Basic", "Digest", "Negotiate", "NTLM"
	Realm   string
	URL     *url.URL
	Header  []string // the raw WWW-Authenticate or Proxy-Authenticate values
	Retries int
}

// AuthCredentials answers a challenge.
type AuthCredentials struct {
	Username, Password string
}

// AuthCache stores credentials by (scheme, host, realm, partition) and by
// path prefix for preemptive sending (RFC 7617). Credentials in a URL's
// userinfo seed it for that origin only, are never sent preemptively to
// another origin after a redirect, and are stripped from Referer and
// serialized origins.
type AuthCache interface {
	Lookup(p Partition, u *url.URL, scheme, realm string) (AuthCredentials, bool)
	Store(p Partition, u *url.URL, scheme, realm string, c AuthCredentials)
	Forget(p Partition, u *url.URL, scheme, realm string)
}

// Fetcher runs requests. Safe for concurrent use. Use [New].
type Fetcher struct {
	opt Options
}

// Options configures a Fetcher. All fields are optional.
type Options struct {
	// Network sends one HTTP request (no redirects, cookies, cache or
	// decompression). Default: net/http with HTTP/2, plus net/http3 through
	// Alt-Svc, a transport per partition (see DESIGN.md section 16).
	Network Network
	// Cookies is the cookie jar; *cookiejar.Jar satisfies it directly.
	Cookies CookieStore
	// Cache wraps Network with net/httpcache; nil disables caching.
	Cache CacheStore
	// HSTS is the HSTS store. nil disables HSTS upgrades.
	HSTS HSTSStore
	// Certs is the certificate exception store. nil means no exceptions.
	Certs CertExceptionStore
	// Auth is the HTTP authentication cache. nil disables preemptive auth.
	Auth  AuthCache
	Hooks Hooks
	// Limits bounds redirects, preflight cache and decoded sizes.
	Limits Limits
	// ResolveBlob looks a blob: URL up when a request is created, so that
	// revocation after that point does not matter. net/bloburl.Store needs a
	// small adapter that also returns the creator's StorageKey.
	ResolveBlob func(u *url.URL) (*BlobEntry, bool)
	// Resolver derives origins (file policy, blob store).
	Resolver origin.Resolver
	// UserAgent and AcceptLanguage are the default header values. Both are
	// settable per profile; the empty value omits the header.
	UserAgent      string
	AcceptLanguage string
	// Now is a clock for tests. Default time.Now.
	Now func() time.Time
}

// Limits are the resource limits of a Fetcher.
type Limits struct {
	MaxRedirects      int           // default 20
	MaxDecodedBytes   int64         // per response, default 1 GiB
	MaxExpansion      int           // decoded/encoded ratio cap, default 1000
	MaxHeaderBytes    int           // default 256 KiB
	PreflightCacheMax int           // entries, default 2048
	PreflightMaxAge   time.Duration // cap, default 2 h
	// MaxSockets is the cap on sockets across all partition transports,
	// default 256, with MaxPerHost (default 6) per host per partition. At
	// the cap, idle sockets in other partitions' transports are closed to
	// make room. WebSockets are not counted.
	MaxSockets    int
	MaxPerHost    int
	MaxTransports int // partition transports kept (LRU), default 64
}

// Network is the narrow seam to the wire. It must not follow redirects,
// add cookies, read the cache or decompress. Implementations choose a
// connection pool from the context accessors [PartitionFrom] and
// [CredentialsFrom].
type Network interface {
	RoundTrip(req *http.Request) (*http.Response, error)
}

// CookieStore is the part of net/cookiejar fetch uses. Its method names and
// types are *cookiejar.Jar's, so a Jar fits with no adapter. u is the
// standard library URL fetch derives from its WHATWG URL for each hop.
type CookieStore interface {
	CookieHeader(u *neturl.URL, ctx cookiejar.Context) string
	SetCookieHeaders(u *neturl.URL, values []string, ctx cookiejar.Context)
}

var _ CookieStore = (*cookiejar.Jar)(nil)

// CacheStore is the HTTP cache: a net/httpcache.Transport built over the
// Network satisfies the wire side.
type CacheStore interface {
	Wrap(next Network) Network
}

// HSTSStore is the HSTS policy store (RFC 6797) with preload list.
type HSTSStore interface {
	// Upgrade reports whether http to host must be sent over https.
	Upgrade(host string) bool
	// Note records a Strict-Transport-Security header received over a
	// secure transport. noCertErrors is true only if the connection had no
	// certificate errors (an excepted certificate must not create a
	// policy). sameSiteWithTop is true when the response's site equals the
	// top-level site, so a third-party embed cannot pin a host.
	Note(host string, header string, noCertErrors, sameSiteWithTop bool)
}

// Hooks are the extension points. Every field may be nil. Hooks run
// synchronously on the fetch goroutine.
type Hooks struct {
	// BeforeRequest runs after URL, referrer and header setup: the CSP
	// "should request be blocked" check. A non-nil error blocks.
	BeforeRequest func(ctx context.Context, r *Request) error
	// AfterResponse runs when headers arrive, before the body is handed
	// out: CSP response checks, reporting.
	AfterResponse func(ctx context.Context, r *Request, resp *Response) error
	// ServiceWorker may answer before the network. (nil, nil) falls through.
	ServiceWorker func(ctx context.Context, r *Request) (*Response, error)
	// Authenticate answers a 401/407 challenge, usually by UI. nil, false
	// declines and the 401/407 response is returned to the caller. It
	// receives every scheme's challenge, Negotiate included, which Stage 1
	// does not implement: the hook can decline it.
	Authenticate func(ctx context.Context, ch *AuthChallenge) (*AuthCredentials, bool)
	// ORBScript is the later JS-parse step of ORB (Chromium v0.1 defers
	// it): given the first bytes of a cross-origin script response, report
	// whether they parse as JavaScript.
	ORBScript func(prefix []byte) bool
	// Observe receives devtools events. Must not block.
	Observe func(ev Event)
}

// Callbacks are per-request, for navigation, where the caller must act
// between steps: update the pending document URL and check COOP/CSP at
// every redirect hop, and decide what to do with the final response before
// the body streams (render, download, error page). They run in order on
// the fetch goroutine.
type Callbacks struct {
	// ProcessRedirect is called for each redirect response before it is
	// followed. Return RedirectStop to end the fetch and deliver the
	// redirect response to the caller.
	ProcessRedirect func(ctx context.Context, hop *RedirectHop) (RedirectDecision, error)
	// ProcessResponse is called once with the final (non-redirect)
	// response headers. A non-nil error becomes a network error and the
	// body is closed.
	ProcessResponse func(ctx context.Context, resp *Response) error
	// ProcessEndOfBody is called after the body reached EOF without error.
	ProcessEndOfBody func(ctx context.Context, resp *Response)
}

// RedirectHop describes one redirect.
type RedirectHop struct {
	From     *url.URL
	To       *url.URL
	Status   int
	Response *Response // the redirect response, body discarded
}

// RedirectDecision is the result of ProcessRedirect.
type RedirectDecision uint8

// Redirect decisions.
const (
	RedirectContinue RedirectDecision = iota
	RedirectStop
)

// Event is a devtools observation.
type Event struct {
	Kind string // "request", "response", "redirect", "error", "blocked"
	Req  *Request
	Resp *Response
	Err  error
}

// New returns a Fetcher.
func New(opt Options) *Fetcher { panic("sketch") }

// Fetch runs the main fetch algorithm for req and returns when response
// headers are available; the body streams from Response.Body or
// Response.Internal.Body. req is not modified. Canceling ctx aborts at any
// stage, including mid-body. A failed fetch returns a *NetworkError; there
// are no partial results. The caller must Close the Response.
func (f *Fetcher) Fetch(ctx context.Context, req *Request) (*Response, error) { panic("sketch") }

// ReferrerPolicy is a Referrer-Policy value.
type ReferrerPolicy string

// Referrer policies. The empty policy means "unset".
const (
	ReferrerDefault                     ReferrerPolicy = ""
	ReferrerPolicyNone                  ReferrerPolicy = "no-referrer"
	ReferrerNoDowngrade                 ReferrerPolicy = "no-referrer-when-downgrade"
	ReferrerSameOrigin                  ReferrerPolicy = "same-origin"
	ReferrerOrigin                      ReferrerPolicy = "origin"
	ReferrerStrictOrigin                ReferrerPolicy = "strict-origin"
	ReferrerOriginWhenCrossOrigin       ReferrerPolicy = "origin-when-cross-origin"
	ReferrerStrictOriginWhenCrossOrigin ReferrerPolicy = "strict-origin-when-cross-origin"
	ReferrerUnsafeURL                   ReferrerPolicy = "unsafe-url"
)

// ParseReferrerPolicy parses a Referrer-Policy header value: the last
// recognized token wins.
func ParseReferrerPolicy(header string) ReferrerPolicy { panic("sketch") }

// DetermineReferrer implements Referrer Policy 8.3 "determine the request's
// referrer". current is the request's present referrer: on the first call
// ReferrerClient (resolved against clientURL) or a URL, on a redirect the
// value computed for the previous hop. Computing from the previous result
// means a stripped referrer (origin only) can never grow back to the full
// URL. The result is ReferrerNone or ReferrerURL, with credentials and
// fragment removed and, above 4096 bytes, reduced to the origin.
func DetermineReferrer(current Referrer, clientURL, target *url.URL, policy ReferrerPolicy) Referrer {
	panic("sketch")
}

// COEP is a parsed Cross-Origin-Embedder-Policy header.
type COEP struct {
	Value    string // "unsafe-none" (default), "require-corp", "credentialless"
	ReportTo string
}

// COOP is a parsed Cross-Origin-Opener-Policy header.
type COOP struct {
	Value    string // "unsafe-none", "same-origin", "same-origin-allow-popups", "noopener-allow-popups"
	ReportTo string
}

// CORP is a parsed Cross-Origin-Resource-Policy header.
type CORP string

// CORP values.
const (
	CORPNone        CORP = ""
	CORPSameOrigin  CORP = "same-origin"
	CORPSameSite    CORP = "same-site"
	CORPCrossOrigin CORP = "cross-origin"
)

// ParseCOEP parses Cross-Origin-Embedder-Policy.
func ParseCOEP(header string) COEP { panic("sketch") }

// ParseCOOP parses Cross-Origin-Opener-Policy.
func ParseCOOP(header string) COOP { panic("sketch") }

// ParseCORP parses Cross-Origin-Resource-Policy.
func ParseCORP(header string) CORP { panic("sketch") }

// CORPBlocked implements the CORP check for a response to a request
// from requestOrigin. It applies only to opaque responses (the caller
// checks); it also applies under COEP. same-origin blocks unless
// same-origin; same-site blocks unless requestOrigin is schemelessly
// same-site with the response URL's origin and not (requestOrigin is http
// and the response URL is https), the https-downgrade rule. Unknown values
// and CORPNone never block here; COEP require-corp treats CORPNone as
// blocking and the caller handles that.
func CORPBlocked(c CORP, requestOrigin origin.Origin, responseURL *url.URL) bool {
	panic("sketch")
}

// OriginHeader returns the value of the Origin request header for req, and
// false if none is sent. It is sent when tainting is cors or the mode is
// websocket; otherwise for methods other than GET and HEAD, subject to the
// referrer-policy rules of the Fetch Standard. A same-origin cors GET sends no Origin. In
// a non-cors mode with a non-GET/HEAD method the header is not omitted by
// those rules: under no-referrer, the downgrade rule (https origin to http
// URL) and same-origin with a cross-origin target the spec sends
// "Origin: null". The value is also "null" when OriginTainted is set or
// the origin is opaque.
func OriginHeader(req *Request) (string, bool) { panic("sketch") }
