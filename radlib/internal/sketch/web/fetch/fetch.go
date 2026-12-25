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

	"git.radon.win/radon/radgo/radlib/internal/sketch/web/origin"
	"git.radon.win/radon/radgo/radlib/net/cookiejar"
	"git.radon.win/radon/radgo/radlib/net/httpcache"
	"git.radon.win/radon/radgo/radlib/net/url"
)

// Mode is the request mode: how a cross-origin request is treated.
type Mode uint8

// Request modes. The zero value is ModeNoCORS, as in the Fetch Standard
// default; the planned request constructors (see the package documentation)
// will set the mode explicitly.
const (
	ModeNoCORS     Mode = iota // cross-origin allowed, the response is opaque
	ModeCORS                   // cross-origin allowed only with CORS headers
	ModeSameOrigin             // cross-origin fails before the network
	ModeNavigate               // document navigation; never opaque
	ModeWebSocket              // WebSocket handshake
)

// String returns the Sec-Fetch-Mode token: "no-cors", "cors",
// "same-origin", "navigate" or "websocket", and "" for an unknown Mode.
func (m Mode) String() string {
	switch m {
	case ModeNoCORS:
		return "no-cors"
	case ModeCORS:
		return "cors"
	case ModeSameOrigin:
		return "same-origin"
	case ModeNavigate:
		return "navigate"
	case ModeWebSocket:
		return "websocket"
	}
	return ""
}

// CredentialsMode says whether cookies are sent with a request and stored
// from its response (and, later, HTTP authentication and client
// certificates).
type CredentialsMode uint8

// Credentials modes. The zero value is the safest, CredentialsOmit.
const (
	// CredentialsOmit never sends or stores credentials; Set-Cookie is
	// ignored.
	CredentialsOmit CredentialsMode = iota
	// CredentialsSameOrigin uses credentials while the response tainting
	// is basic (same-origin so far, re-evaluated on every redirect hop).
	CredentialsSameOrigin
	// CredentialsInclude always uses credentials; a cors response must
	// then name the origin (not "*") and send
	// Access-Control-Allow-Credentials: true.
	CredentialsInclude
)

// RedirectMode says what to do with a redirect (301, 302, 303, 307, 308)
// response. The zero value follows.
type RedirectMode uint8

// Redirect modes.
const (
	// RedirectFollow follows up to Limits.MaxRedirects redirects.
	RedirectFollow RedirectMode = iota
	// RedirectError fails the fetch with ReasonRedirect on a redirect.
	RedirectError
	// RedirectManual returns the redirect as an opaque-redirect filtered
	// response (TypeOpaqueRedirect); for ModeNavigate it returns the
	// redirect response itself as TypeBasic.
	RedirectManual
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

// Escalate returns the greater of t and next, so tainting never goes back
// from opaque to cors or basic.
func (t Tainting) Escalate(next Tainting) Tainting {
	if next > t {
		return next
	}
	return t
}

// Destination is the request destination: what the response will be used
// for. It drives Sec-Fetch-Dest and the default Accept header. The empty
// Destination is fetch() and XMLHttpRequest. Other values of the Fetch
// Standard may be used as Destination("object") and so on.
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

// isNavigation reports the Fetch Standard's "navigation request":
// destination document, embed, frame, iframe or object.
func (d Destination) isNavigation() bool {
	switch d {
	case "document", "embed", "frame", "iframe", "object":
		return true
	}
	return false
}

// CacheMode is the Fetch cache mode. It is net/httpcache's enum, so it is
// passed to the cache unchanged.
type CacheMode = httpcache.Mode

// Cache modes of the Fetch Standard. They matter only when
// [Options.Cache] is set, except that no-store, reload and no-cache also
// add the request headers the Fetch Standard asks for.
const (
	CacheDefault      = httpcache.ModeDefault
	CacheNoStore      = httpcache.ModeNoStore
	CacheReload       = httpcache.ModeReload
	CacheNoCache      = httpcache.ModeNoCache
	CacheForceCache   = httpcache.ModeForceCache
	CacheOnlyIfCached = httpcache.ModeOnlyIfCached
)

// Client is the environment a request is made from: the Fetch Standard's
// "environment settings object" reduced to what fetch needs, one per
// document or worker. Build it once (by hand, or with [NewClient] for a
// top-level document) and do not change its exported fields afterwards;
// the policy container may change through [Client.SetPolicy]. A Client is
// safe for concurrent use under that rule. It must not be copied after
// first use, because it holds atomic values.
//
// The zero Client fails closed: its invalid Origin is same-origin with
// nothing and serializes as "null", and its invalid sites make every
// cookie context cross-site.
type Client struct {
	// Origin is the client's origin; it becomes the request origin.
	Origin origin.Origin
	// TopLevelSite is the site of the top-level document; with
	// CrossSiteAncestor it forms the partition key.
	TopLevelSite origin.Site
	// SiteForCookies is the first-party site for SameSite cookie
	// decisions: the top-level site, or an opaque Site when any ancestor
	// frame is cross-site to it.
	SiteForCookies origin.Site
	// CrossSiteAncestor is true when any ancestor frame is cross-site with
	// the top-level site. It feeds the partition key and the cookie
	// context.
	CrossSiteAncestor bool
	// URL is the client's URL, the referrer that ReferrerClient stands
	// for. nil sends no referrer for ReferrerClient.
	URL *url.URL
	// Secure reports a secure context.
	Secure bool
	// ProhibitsMixedContent is true when mixed content must be blocked:
	// the "prohibits mixed security contexts" algorithm, true if the
	// client or any ancestor is potentially trustworthy. It is not the
	// same as Secure: an http iframe inside an https page prohibits mixed
	// content but is not a secure context. (Mixed content blocking is not
	// implemented yet; see the package documentation.)
	ProhibitsMixedContent bool
	policy                atomic.Pointer[PolicyContainer]
	keepalive             atomic.Int64 // bytes of in-flight keepalive bodies
	// StorageKey keys blob URL access and storage.
	StorageKey origin.StorageKey
}

// NewClient returns the Client of a top-level document at u that no other
// document embeds: its origin is u's (origin.Resolver{}.FromURL), its
// top-level site and site for cookies are that origin's site, and Secure
// and ProhibitsMixedContent are true when the origin is potentially
// trustworthy. Frames, workers and sandboxed documents need a Client built
// by hand. A nil u gives the zero Client, which fails closed.
func NewClient(u *url.URL) *Client {
	c := &Client{}
	if u == nil {
		return c
	}
	o := origin.Resolver{}.FromURL(u)
	c.Origin = o
	c.URL = u
	c.TopLevelSite = o.Site()
	c.SiteForCookies = o.Site()
	c.Secure = o.IsPotentiallyTrustworthy()
	c.ProhibitsMixedContent = c.Secure
	c.StorageKey = origin.StorageKey{Origin: o, TopLevelSite: o.Site()}
	return c
}

// defaultPolicy is the container of a Client that never called SetPolicy.
var defaultPolicy = &PolicyContainer{}

// Policy returns the client's current policy container, which is
// immutable. A Client that never called SetPolicy (and a nil Client) has
// the zero container: no COEP, no COOP, the default referrer policy.
func (c *Client) Policy() *PolicyContainer {
	if c == nil {
		return defaultPolicy
	}
	if p := c.policy.Load(); p != nil {
		return p
	}
	return defaultPolicy
}

// SetPolicy publishes a new policy container, copy-on-write: callers build
// a modified copy (a <meta> CSP, a <meta name=referrer>) and publish it. A
// request already in flight keeps the container it started with. p must
// not be modified afterwards; a nil p restores the zero container. Safe
// for concurrent use.
func (c *Client) SetPolicy(p *PolicyContainer) { c.policy.Store(p) }

// PolicyContainer carries the response-derived policies that apply to a
// client. A published container is immutable. The CSP list is opaque here;
// web/csp supplies its type later.
type PolicyContainer struct {
	COEP COEP // parsed only; enforcement comes later
	COOP COOP // parsed only
	// ReferrerPolicy is the client's policy; empty means the default,
	// strict-origin-when-cross-origin.
	ReferrerPolicy       ReferrerPolicy
	UpgradeInsecure      bool  // upgrade-insecure-requests in force (not yet applied)
	BlockAllMixedContent bool  // legacy block-all-mixed-content (not yet applied)
	CSP                  []any // parsed policies; type owned by web/csp
}

// ReferrerKind says where a request's referrer comes from. The zero value
// is ReferrerNone, so a forgotten field sends nothing.
type ReferrerKind uint8

// Referrer kinds.
const (
	ReferrerNone   ReferrerKind = iota // "no-referrer"
	ReferrerClient                     // use Client.URL
	ReferrerURL                        // a specific URL
)

// Referrer is a request's referrer. After the first determination it is
// always ReferrerNone or ReferrerURL; a redirect recomputes it from that
// value, never from the client again, so it cannot grow back. The zero
// value sends no referrer.
type Referrer struct {
	Kind ReferrerKind
	URL  *url.URL // for ReferrerURL; nil sends nothing
}

// Header returns the Referer header value: the serialized URL for
// ReferrerURL, and "" for the other kinds (ReferrerClient has not been
// determined yet). It does not strip anything; the referrer policy step
// of the loader (not written yet) will.
func (r Referrer) Header() string {
	if r.Kind != ReferrerURL || r.URL == nil {
		return ""
	}
	return r.URL.String()
}

// Request is a Fetch request. Fields are the Fetch Standard's, in Go
// naming. The zero Request is a no-cors GET with no URL. The loader and
// the constructors that apply the Fetch defaults are not written yet (see
// the package documentation); the loader will work on a copy and not
// modify the Request. A Request is owned by one goroutine.
type Request struct {
	// Method is the request method, sent as given: the JavaScript
	// bindings normalize DELETE, GET, HEAD, OPTIONS, POST and PUT to
	// upper case before setting it. Empty means GET.
	Method string
	// URL is the current URL; URLList[0] is the original and URL is the
	// last entry. The loader will use URLList when its last entry is URL, and
	// otherwise start a new list with URL.
	URL     *url.URL
	URLList []*url.URL

	// Header holds the caller's request headers. Fetch adds its own on
	// its copy (Origin, Referer, Sec-Fetch-*, Cookie and so on).
	Header Header

	// Body is the request body, or nil. A Body with no Source cannot be
	// replayed, so a redirect other than 303 fails for it.
	Body *Body

	// Client is nil only for requests the browser itself starts; those
	// also set BrowserInitiated.
	Client *Client
	// Origin is the request origin: the initiator's origin, or the zero
	// (invalid) Origin, which fails closed. The planned request
	// constructors copy Client.Origin.
	Origin origin.Origin
	// OriginTainted is the Fetch Standard's tainted origin flag (its
	// "redirect-taint" is not same-origin): set on a redirect when the
	// location's origin differs from the current URL's origin and the
	// request origin differs from the current URL's origin. A -> B still
	// sends Origin: A; A -> B -> C sends null. Once set it stays set.
	// Fetch ignores any value the caller sets: it starts false on its copy
	// and computes the flag.
	OriginTainted bool

	Mode        Mode
	Credentials CredentialsMode
	Redirect    RedirectMode
	Cache       CacheMode
	Destination Destination

	Referrer Referrer
	// ReferrerPolicy is the request's policy; empty means the client's
	// policy, and then the default strict-origin-when-cross-origin.
	ReferrerPolicy ReferrerPolicy

	// Integrity is the Subresource Integrity metadata ("sha384-..."). When
	// set, reading the body to its end fails with ReasonIntegrity if the
	// bytes do not match, and a response with no body fails at once.
	Integrity string

	// UnsafeRequest is true for requests from fetch() and XHR (script).
	// Only unsafe cors requests may preflight, and only they are checked
	// for forbidden request headers; HTML element loads and navigations
	// never preflight.
	UnsafeRequest bool
	// UseCORSPreflight forces a preflight (an upload listener on an XHR).
	UseCORSPreflight bool
	// BrowserInitiated is true for address bar, reload and other requests
	// with no initiator. It survives redirects and gives Sec-Fetch-Site:
	// none.
	BrowserInitiated bool
	// UserActivated is Sec-Fetch-User, navigation requests only.
	UserActivated bool
	// TopLevelNav is true for a main-frame navigation (cookie context).
	TopLevelNav bool
	// Reload marks a user reload, which uses the reload cache mode.
	Reload bool

	// Keepalive lets the request outlive the context it was started with
	// (a page being unloaded): Fetch detaches it from cancellation. Its
	// body length must be known, and the bodies of a Client's in-flight
	// keepalive requests may total at most 64 KiB.
	Keepalive bool
	// Urgency is the RFC 9218 urgency and Incremental the incremental
	// flag, sent in the Priority header when not the default and passed
	// to transports through a context accessor (not written yet).
	Urgency     Urgency
	Incremental bool
	// FetchPriority is the HTML fetchpriority attribute hint. It is an
	// input to choosing Urgency (resource type, hint and position), not a
	// wire value; Fetch does not read it.
	FetchPriority FetchPriority

	// CSP is the per-request state web/csp needs.
	CSP RequestCSP
	// Initiator is for devtools only.
	Initiator Initiator

	// Callbacks are per-request, for navigation: see [Callbacks].
	Callbacks *Callbacks

	// BlobEntry is the blob URL entry resolved when the URL was parsed, so
	// revoking the URL after fetch() was called still works. nil for other
	// schemes, and for a blob: URL that was not found.
	BlobEntry *BlobEntry
	// ResponseTainting is the current tainting, maintained by Fetch on its
	// copy and visible to hooks. Fetch ignores any value the caller sets:
	// it starts at basic and only escalates.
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
func NewUrgency(u int) Urgency {
	if u < 0 {
		u = 0
	}
	if u > 7 {
		u = 7
	}
	return Urgency(u + 1)
}

// Value returns the RFC 9218 urgency 0 to 7; the zero Urgency gives 3.
func (u Urgency) Value() int {
	if u == 0 || u > 8 {
		return 3
	}
	return int(u) - 1
}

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

// CORSSetting is the HTML crossorigin attribute state.
type CORSSetting uint8

// CORS settings.
const (
	CORSNone           CORSSetting = iota // no attribute
	CORSAnonymous                         // crossorigin="" or "anonymous"
	CORSUseCredentials                    // crossorigin="use-credentials"
)

// Partition is the network isolation key of a request. It keys the cache
// and, together with the credentials flag, the connection pool. The zero
// Partition (invalid site) is the key of requests with no Client.
type Partition struct {
	TopLevelSite      origin.Site
	CrossSiteAncestor bool
}

// Header is a header list; the Fetch rules (forbidden request headers,
// combining values) are applied by this package over http.Header.
type Header = http.Header

// Body is a request body. Stream is read once; Source, if set, lets the
// body be replayed for redirects (and, later, authentication retries).
// Fetch reads Stream, or opens Source when Stream is nil, and closes what
// it opened. A Body is owned by one goroutine.
type Body struct {
	Stream io.ReadCloser
	// Length is the body length in bytes, or -1 when unknown (sent with
	// chunked transfer coding on HTTP/1.1). Zero with a nil Stream and
	// nil Source is an empty body.
	Length int64
	// Source returns a fresh stream of the same bytes, or is nil if the
	// body cannot be replayed (a ReadableStream).
	Source func() (io.ReadCloser, error)
	// ContentType is the type implied by the body source; the loader will
	// send it as Content-Type when the request has none.
	ContentType string
}

// FormEntry is one name/value pair of a form submission. File parts set
// Filename (and ContentType) and Reader; Value is then ignored.
type FormEntry struct {
	Name, Value string
	Filename    string
	ContentType string
	Reader      io.Reader
}

// BlobEntry is a blob URL entry captured at URL-parse time.
type BlobEntry struct {
	Key         origin.StorageKey // creator; must equal the requesting Client.StorageKey
	ContentType string
	Length      int64 // bytes; -1 when unknown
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

// String returns the Response.type token: "error", "basic", "cors",
// "default", "opaque" or "opaqueredirect".
func (t Type) String() string {
	switch t {
	case TypeBasic:
		return "basic"
	case TypeCORS:
		return "cors"
	case TypeDefault:
		return "default"
	case TypeOpaque:
		return "opaque"
	case TypeOpaqueRedirect:
		return "opaqueredirect"
	}
	return "error"
}

// Response is a Fetch response, already filtered according to the request
// tainting: an opaque response has Status 0, no headers and no body. Page
// bindings wrap only this filtered view. Loaders (image decoder, script
// executor) read [Response.Internal]. A Response is owned by one
// goroutine; the caller must call Close.
type Response struct {
	Type       Type
	Status     int    // 0 for the opaque types
	StatusText string // reason phrase, "" for the opaque types and HTTP/2 and 3
	Header     Header // filtered; never nil
	// Body is the body of the filtered view: the same stream as
	// Internal.Body for TypeBasic and TypeCORS, nil for the opaque types,
	// HEAD requests and null-body statuses (101, 103, 204, 205, 304).
	// Reading it after the fetch's context is canceled returns the
	// context's error.
	Body       io.ReadCloser
	URL        *url.URL   // final URL; nil for TypeOpaque
	URLList    []*url.URL // every URL of the fetch; nil for TypeOpaque
	Redirected bool       // len(URLList) > 1

	// Internal is the unfiltered response. Always set by Fetch.
	Internal *InternalResponse

	// Timing is filled while the fetch runs; ResponseEnd and the sizes
	// are final once the body has been read to its end.
	Timing Timing
	// Cache says how the HTTP cache was involved. It carries the data of
	// the Cache-Status member that net/httpcache added, which fetch
	// removes from Header and Internal.Header.
	Cache CacheInfo
}

// InternalResponse is the network-level response before filtering.
type InternalResponse struct {
	Status     int
	StatusText string
	Header     Header
	Proto      string // "HTTP/1.1", "HTTP/2.0", "HTTP/3.0"; "" for local schemes
	// Body is the body stream, or nil for a null body (HEAD,
	// null-body statuses). It is the decoded body once Content-Encoding
	// decoding exists (see the package documentation). Reading it
	// consumes Response.Body too.
	Body io.ReadCloser

	Conn ConnInfo

	COOP COOP
	COEP COEP
	CORP CORP
	// ReferrerPolicy from the Referrer-Policy header, empty if none.
	ReferrerPolicy ReferrerPolicy
	// CSPHeaders holds raw Content-Security-Policy and -Report-Only values.
	CSPHeaders []string
	// Disposition is the parsed Content-Disposition, for the download
	// decision made by navigation. Not parsed yet: always the zero value.
	Disposition Disposition
	// Sniffed is the MIME type after net/mimesniff when sniffing applies.
	// Not computed yet: always "".
	Sniffed string
}

// Disposition is a parsed Content-Disposition header.
type Disposition struct {
	Present    bool
	Attachment bool
	Filename   string // filename* preferred, sanitized, "" if none
}

// ConnInfo is connection metadata for the TLS UI. TLS and ALPN come from
// http.Response.TLS (net/http3 sets it too); RemoteAddr and Reused come
// from the connection the request used, which net/http3 does not report,
// so for HTTP/3 they come from the [ConnStateSource] a Network may
// implement.
type ConnInfo struct {
	TLS        *tls.ConnectionState // nil for plain http
	ALPN       string
	RemoteAddr string
	Reused     bool
}

// ConnStateSource is implemented by a Network that can report connection
// details http.Response cannot carry (HTTP/3's remote address and reuse).
// The loader will call ConnState once per response, on the fetch goroutine; a
// false result keeps what the loader learned itself.
type ConnStateSource interface {
	ConnState(resp *http.Response) (ConnInfo, bool)
}

// CacheInfo says how the HTTP cache was involved.
type CacheInfo struct {
	Status CacheStatus
	// Detail is the parameters of net/httpcache's Cache-Status member,
	// such as "fwd=miss; stored", or "" without a cache.
	Detail string
}

// CacheStatus is the cache outcome.
type CacheStatus uint8

// Cache statuses. Without Options.Cache every response is CacheMiss.
const (
	CacheMiss        CacheStatus = iota // fetched from the network
	CacheHit                            // served from the cache
	CacheRevalidated                    // stored response revalidated with a 304
	CacheBypass                         // the cache did not take part (method, Range, no-store)
)

// Timing is a per-fetch timeline (Resource Timing subset). The connection
// times are those of the last hop, zero when a connection was reused or
// the response came from the cache or a local scheme.
type Timing struct {
	Start, DNSStart, ConnectStart, SecureStart, RequestStart, ResponseStart, ResponseEnd time.Time
	// TransferSize is Resource Timing's transferSize in bytes: 0 for a
	// response served from the cache, otherwise the response's header
	// fields (counted in HTTP/1.1 form, an estimate for HTTP/2 and 3,
	// which compress them) plus EncodedSize.
	TransferSize int64
	// EncodedSize is the body bytes received, before decoding;
	// DecodedSize the body bytes delivered. Both are final at EOF.
	EncodedSize, DecodedSize int64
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
	ReasonOther        Reason = iota // invalid request and other failures
	ReasonCORS                       // CORS check or preflight failed
	ReasonMixedContent               // blocked as mixed content
	ReasonCSP                        // blocked by CSP
	ReasonORB                        // blocked by opaque response blocking
	ReasonCORP                       // blocked by Cross-Origin-Resource-Policy
	ReasonCOEP                       // blocked by COEP
	ReasonRedirect                   // redirect error (mode error, limit, bad location)
	ReasonBadScheme                  // scheme not fetchable
	ReasonPort                       // blocked port
	ReasonAborted                    // context canceled or deadline
	ReasonDecode                     // Content-Encoding failure or limit exceeded
	ReasonIntegrity                  // SRI mismatch
	ReasonNetwork                    // DNS, connection
	ReasonCertificate                // TLS certificate failure; see NetworkError.Cert
	ReasonBlob                       // blob URL missing, revoked or not accessible
)

var reasonNames = [...]string{"other", "cors", "mixed content", "csp", "orb", "corp", "coep",
	"redirect", "bad scheme", "blocked port", "aborted", "decode", "integrity", "network",
	"certificate", "blob"}

// String returns a short lower-case name such as "cors".
func (r Reason) String() string {
	if int(r) < len(reasonNames) {
		return reasonNames[r]
	}
	return "unknown"
}

// Error returns "fetch: " followed by the reason, the detail and the
// cause.
func (e *NetworkError) Error() string {
	s := "fetch: " + e.Reason.String()
	if e.Detail != "" {
		s += ": " + e.Detail
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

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

// Error returns "fetch: certificate for HOST: cause".
func (e *CertificateError) Error() string {
	return "fetch: certificate for " + e.Host + ": " + errString(e.Err)
}

// Unwrap returns the verification error.
func (e *CertificateError) Unwrap() error { return e.Err }

func errString(err error) string {
	if err == nil {
		return "invalid"
	}
	return err.Error()
}

// CertExceptionStore records per-host, per-certificate user exceptions. It
// is consulted only for non-HSTS hosts: for an HSTS host Fetch never calls
// Allowed, so an exception cannot override a certificate error there. Not
// used yet (see the package documentation). Implementations must be safe
// for concurrent use.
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
// path prefix for preemptive sending (RFC 7617). Not used yet (see the
// package documentation). Implementations must be safe for concurrent use.
type AuthCache interface {
	Lookup(p Partition, u *url.URL, scheme, realm string) (AuthCredentials, bool)
	Store(p Partition, u *url.URL, scheme, realm string, c AuthCredentials)
	Forget(p Partition, u *url.URL, scheme, realm string)
}

// Default limits, used when the matching Limits field is zero.
const (
	DefaultMaxRedirects      = 20
	DefaultMaxDecodedBytes   = 1 << 30
	DefaultMaxExpansion      = 1000
	DefaultMaxHeaderBytes    = 256 << 10
	DefaultPreflightCacheMax = 2048
	DefaultPreflightMaxAge   = 2 * time.Hour
	DefaultMaxSockets        = 256
	DefaultMaxPerHost        = 6
	DefaultMaxTransports     = 64
	// DefaultPreflightAge is the Fetch Standard's lifetime of a preflight
	// cache entry whose response has no Access-Control-Max-Age.
	DefaultPreflightAge = 5 * time.Second
	// MaxKeepaliveBytes is the Fetch Standard's cap on the bodies of a
	// client's in-flight keepalive requests.
	MaxKeepaliveBytes = 64 << 10
)

// Options configures the loader (not written yet; see the package
// documentation). All fields are optional; nil Options and
// the zero value mean all defaults.
type Options struct {
	// Network sends one HTTP request (no redirects, cookies, cache or
	// decompression). nil means the default Network: one net/http
	// transport (HTTP/1.1 and HTTP/2 by ALPN, no proxy, no compression)
	// with HTTP/3 through net/http3's Alt-Svc transport.
	Network Network
	// Cookies is the cookie jar; *cookiejar.Jar satisfies it directly. nil
	// means no cookies are sent or stored.
	Cookies CookieStore
	// BlockThirdPartyCookies hides unpartitioned cookies from cross-site
	// requests (cookiejar.Context.BlockUnpartitioned).
	BlockThirdPartyCookies bool
	// Cache wraps Network with an HTTP cache; nil disables caching.
	Cache CacheStore
	// HSTS is the HSTS store. Not used yet (see the package documentation).
	HSTS HSTSStore
	// Certs is the certificate exception store. Not used yet.
	Certs CertExceptionStore
	// Auth is the HTTP authentication cache. Not used yet.
	Auth  AuthCache
	Hooks Hooks
	// Limits bounds redirects, the preflight cache and header sizes.
	Limits Limits
	// ResolveBlob looks a blob: URL up when a request is created, so that
	// revocation after that point does not matter. nil means blob: URLs
	// fail with ReasonBlob.
	ResolveBlob func(u *url.URL) (*BlobEntry, bool)
	// Resolver derives origins (file policy, blob store). The zero
	// Resolver makes file: and blob: URLs opaque.
	Resolver origin.Resolver
	// UserAgent and AcceptLanguage are the default header values. The
	// empty value omits the header (Go's own User-Agent is never sent).
	UserAgent      string
	AcceptLanguage string
	// Now is a clock for tests (preflight cache expiry, Timing). nil means
	// time.Now.
	Now func() time.Time
}

// Limits are the resource limits of the loader. Zero fields mean the
// Default constants of the same name.
type Limits struct {
	MaxRedirects      int           // redirects followed per fetch, default 20
	MaxDecodedBytes   int64         // per response, default 1 GiB (with decoding, later)
	MaxExpansion      int           // decoded/encoded ratio cap, default 1000 (later)
	MaxHeaderBytes    int           // response header bytes (default Network), default 256 KiB
	PreflightCacheMax int           // preflight cache entries, default 2048
	PreflightMaxAge   time.Duration // cap on Access-Control-Max-Age, default 2 h
	// MaxSockets is the cap on sockets across all partition transports,
	// default 256, with MaxPerHost (default 6) per host per partition. At
	// the cap, idle sockets in other partitions' transports are closed to
	// make room. WebSockets are not counted. Not used yet.
	MaxSockets    int
	MaxPerHost    int
	MaxTransports int // partition transports kept (LRU), default 64; not used yet
}

// Network is the narrow seam to the wire. It must not follow redirects,
// add cookies, read the cache or decompress. Implementations choose a
// connection pool from the request's partition and credentials, which
// the loader will pass in the context (accessors not written yet), and
// must be safe for concurrent use.
//
// The request it receives will have URL.Opaque set (see DESIGN.md).
// A Network that sends plain-http requests through a proxy must write the
// absolute form itself (set Opaque to "//" + Host + Opaque): net/http
// writes the absolute form only when Opaque is empty.
type Network interface {
	RoundTrip(req *http.Request) (*http.Response, error)
}

// CookieStore is the part of net/cookiejar fetch uses. Its method names and
// types are *cookiejar.Jar's, so a Jar fits with no adapter. u is the
// standard library URL fetch derives from its WHATWG URL for each hop.
// Implementations must be safe for concurrent use.
type CookieStore interface {
	CookieHeader(u *neturl.URL, ctx cookiejar.Context) string
	SetCookieHeaders(u *neturl.URL, values []string, ctx cookiejar.Context)
}

var _ CookieStore = (*cookiejar.Jar)(nil)

// CacheStore is the HTTP cache: Wrap returns a Network that consults the
// cache and uses next for the network, typically a net/httpcache.Transport
// with Base set to next. The loader will call Wrap once, when it is
// created. The returned Network must add the cache's member to
// Cache-Status as net/httpcache does (httpcache.CacheStatusName), which
// the loader will remove and report in Response.Cache.
type CacheStore interface {
	Wrap(next Network) Network
}

// HSTSStore is the HSTS policy store (RFC 6797) with preload list. Not
// used yet (see the package documentation).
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
// synchronously on the fetch goroutine, concurrently across fetches.
type Hooks struct {
	// BeforeRequest runs for every hop after the URL and referrer are
	// determined, before the network: the CSP "should request be
	// blocked" check. A non-nil error blocks: a *NetworkError is returned
	// as is, anything else is wrapped with ReasonCSP.
	BeforeRequest func(ctx context.Context, r *Request) error
	// AfterResponse runs when the final response headers arrive, before
	// the response is returned: CSP response checks, reporting. A non-nil
	// error closes the response and fails the fetch like BeforeRequest.
	AfterResponse func(ctx context.Context, r *Request, resp *Response) error
	// ServiceWorker may answer an http(s) request before the network. (nil,
	// nil) falls through; a response is checked against the request mode
	// and returned as is; an error fails the fetch.
	ServiceWorker func(ctx context.Context, r *Request) (*Response, error)
	// Authenticate answers a 401/407 challenge, usually by UI. Not called
	// yet (see the package documentation).
	Authenticate func(ctx context.Context, ch *AuthChallenge) (*AuthCredentials, bool)
	// ORBScript is the later JS-parse step of ORB. Not called yet.
	ORBScript func(prefix []byte) bool
	// Observe receives devtools events ("request" before each hop is sent,
	// "redirect", "response", "error"). Must not block.
	Observe func(ev Event)
}

// Callbacks are per-request, for navigation, where the caller must act
// between steps: update the pending document URL and check COOP/CSP at
// every redirect hop, and decide what to do with the final response before
// the body streams (render, download, error page).
type Callbacks struct {
	// ProcessRedirect is called for each redirect response before it is
	// followed. Return RedirectStop to end the fetch and deliver the
	// redirect response (filtered, with its body) to the caller; a non-nil
	// error fails the fetch (wrapped with ReasonRedirect unless it is a
	// *NetworkError).
	ProcessRedirect func(ctx context.Context, hop *RedirectHop) (RedirectDecision, error)
	// ProcessResponse is called once with the final (non-redirect)
	// response headers. A non-nil error becomes a network error and the
	// body is closed.
	ProcessResponse func(ctx context.Context, resp *Response) error
	// ProcessEndOfBody is called after the body reached EOF without error,
	// or right after ProcessResponse when the response has no body.
	ProcessEndOfBody func(ctx context.Context, resp *Response)
}

// RedirectHop describes one redirect.
type RedirectHop struct {
	From     *url.URL
	To       *url.URL
	Status   int
	Response *Response // the redirect response, filtered; its body is discarded unless the hook stops
}

// RedirectDecision is the result of ProcessRedirect.
type RedirectDecision uint8

// Redirect decisions.
const (
	RedirectContinue RedirectDecision = iota
	RedirectStop
)

// Event is a devtools observation. Req is Fetch's working copy and Resp
// the response being processed; neither may be retained past the call.
type Event struct {
	Kind string // "request", "response", "redirect", "error"
	Req  *Request
	Resp *Response
	Err  error
}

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

// CORP is a parsed Cross-Origin-Resource-Policy header: CORPNone when
// absent, one of the constants, or the raw value when unrecognized (which
// never blocks).
type CORP string

// CORP values.
const (
	CORPNone        CORP = ""
	CORPSameOrigin  CORP = "same-origin"
	CORPSameSite    CORP = "same-site"
	CORPCrossOrigin CORP = "cross-origin"
)
