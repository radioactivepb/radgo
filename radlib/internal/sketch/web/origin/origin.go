// Package origin is the web origin model of the HTML Standard (7.1 "Origin")
// and the URL Standard (4.7 "origin"): tuple and opaque origins, their
// serialization, same-origin and same-site comparison, schemeful sites, the
// Sec-Fetch-Site relation, and the origin rules for blob:, data:,
// about:blank, file: and sandboxed frames.
//
// It is the canonical explanation of these terms for radlib-go; web/fetch,
// csp, storage and the document model link here rather than restate them.
//
// EXPERIMENTAL, WORK IN PROGRESS: see Status below.
//
// # When to use it
//
// Use it whenever code decides whether one piece of web content may see or
// act on another: CORS and Origin headers, cookies and storage partitions,
// blob URL access, mixed content, Sec-Fetch-Site, postMessage targets. Make
// decisions with [Origin.SameOrigin], [Origin.SameSite] and [Relate]; key maps
// with [Origin.Key], [Origin.Site] and [StorageKey].
//
// Do not use [Origin.Serialize] (or String) for decisions or map keys: every
// opaque origin serializes as "null", so two unrelated sandboxed documents
// would collide. Do not compare Origin values with ==. For plain URL
// parsing, or the RFC 6454 string a non-browser server wants, net/url's
// URL.Origin is enough.
//
// # Quick start
//
//	var r origin.Resolver // file: URLs opaque, no blob store
//	page, _ := url.Parse("https://shop.example.com/cart")
//	img, _ := url.Parse("https://cdn.example.com/a.png")
//	a, b := r.FromURL(page), r.FromURL(img)
//
//	a.SameOrigin(b)          // false: hosts differ
//	a.SameSite(b)            // true: both are https://example.com
//	a.Site().Serialize()     // "https://example.com", a partition key
//	origin.Relate(a, b)      // origin.RelSameSite, sent as "same-site"
//	a.Serialize()            // "https://shop.example.com", for headers only
//
// # Concepts
//
// An origin is the security principal of web content. A tuple origin is
// (scheme, host, port), from http, https, ws, wss and ftp URLs; the default
// port is stored as -1, so https://a.example and https://a.example:443 are
// the same origin. Everything else (data:, about:blank with no creator,
// javascript:, unknown schemes, sandboxed documents, and file: under the
// default policy) gets an opaque origin: a fresh random 128-bit nonce that
// is same-origin only with copies of itself. Each URL that yields an opaque
// origin yields a new one, so two data: documents never share an origin.
// The zero Origin is neither: it is invalid and matches nothing.
//
// An opaque origin may carry a precursor, the tuple origin it was derived
// from (the parent of a sandboxed frame, say), and a [Reason]. Both are
// informational, for process placement, devtools and error messages; no
// comparison looks at them.
//
// A site is coarser than an origin: a scheme plus the registrable domain
// (eTLD+1) from the Public Suffix List (net/psl), so a.example.com and
// b.example.com:8443 over https are the same site, while foo.github.io and
// bar.github.io are not, because github.io is a public suffix. A host with no
// registrable domain (an IP address, "localhost", a host that is itself a
// public suffix, or one the list cannot judge) is its own site. Same-site is
// schemeful: http://a.example and https://a.example are different sites.
// [Site] values key cookie, HTTP cache and connection-pool partitions.
//
// A [StorageKey] is an origin plus the top-level site it is embedded under:
// the key for storage partitioning and for blob URL ownership.
//
// # Design in brief
//
// An [Origin] is a small comparable value. A tuple origin holds
// (scheme, host, port). An opaque origin holds a random 128-bit nonce plus
// the tuple of its precursor (the origin it was derived from, for site
// isolation and devtools). The nonce, not a pointer, is the identity, so an
// opaque origin survives a trip over IPC ([Origin.MarshalBinary]) and still
// equals its other copies.
//
// Zero values fail closed. The zero Origin is invalid: [Origin.SameOrigin]
// and every other comparison return false for it, even against itself; it
// serializes as "null" and is not potentially trustworthy. The zero
// [Relation] is [RelInvalid], never "same-origin".
//
// "Origin" the string (the Origin request header, window.origin) is
// produced by [Origin.Serialize]. It is lossy: every opaque origin
// serializes as "null". Never parse it back for a security decision;
// [FromHeader] exists only to compare a received Origin header against an
// expected origin.
//
// Same-site uses net/psl: two tuple origins are same-site when their
// schemes are equal and their registrable domains (eTLD+1) are equal. The
// scheme-less variant is [Origin.SameSiteSchemeless], used by CORP and by
// legacy cookie logic.
//
// The package depends only on net/url and net/psl, so fetch, csp, storage
// and the document model can all import it. There is no document.domain
// support: the field is gone from the type.
//
// # Concurrency
//
// Origin, Site, OriginKey, StorageKey, Reason and Relation are immutable
// values, safe to copy and to use from any number of goroutines. A
// [Resolver] holds no state of its own and is safe for concurrent use if its
// BlobStore is.
//
// # IPC and trust
//
// [Origin.MarshalBinary] carries an origin, nonce included, to another
// process. A decoded Origin from a less privileged process (a renderer) is
// a claim, not proof: the receiving browser process must check it against
// what that process is allowed to host (its site lock) before using it as
// authority. The nonce of an opaque origin is a capability; send it only to
// processes entitled to act as that origin.
//
// # Limits
//
// Input from outside the process is bounded: [FromHeader] rejects values
// longer than 2,313 bytes, and [Origin.UnmarshalBinary] rejects encodings
// longer than 2,332 bytes, schemes longer than 256 bytes and hosts longer
// than 2,048 bytes. [NewTuple] applies the same scheme and host limits, so
// every origin it or FromHeader returns can be marshaled. Opaque origins
// drop a precursor beyond the limits, so they always marshal.
//
// # Status
//
// Experimental: EXPERIMENTAL, WORK IN PROGRESS. It is the first piece of
// the planned web/fetch, so the API may still change while fetch, csp and
// storage are built on it, and it is not ready for use in applications.
// Until then it is a sketch under internal/sketch, not public API; it
// moves to web/origin with web/fetch (API.md, "Stability and experimental
// packages").
package origin

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"strings"

	"git.radon.win/radon/radgo/radlib/net/psl"
	"git.radon.win/radon/radgo/radlib/net/url"
)

// Limits on untrusted input.
const (
	maxScheme = 256  // bytes in a scheme
	maxHost   = 2048 // bytes in a serialized host
	// maxHeader is the longest Origin header FromHeader looks at:
	// scheme "://" host ":65535".
	maxHeader = maxScheme + 3 + maxHost + 6
	// maxBinary is the longest MarshalBinary output: version, kind, nonce,
	// reason, precursor flag, and one tuple (two length prefixes, a port).
	maxBinary = 1 + 1 + 16 + 1 + 1 + 2 + maxScheme + 2 + maxHost + 4
)

// Errors returned by [Origin.MarshalBinary] and [Origin.UnmarshalBinary].
var (
	// ErrEncoding is returned for an encoding that is truncated, too long,
	// of an unknown version, or that holds a value no constructor makes.
	ErrEncoding = errors.New("origin: invalid binary encoding")
	// ErrTooLarge is returned by MarshalBinary for a tuple origin whose
	// scheme or host exceeds the package limits (possible only for an origin
	// made by [Resolver.FromURL] from an unusually long host). Opaque
	// origins never return it.
	ErrTooLarge = errors.New("origin: origin too large to encode")
)

const encodingVersion = 1

// Encoding kinds.
const (
	kindInvalid = 0
	kindTuple   = 1
	kindOpaque  = 2
)

// Origin is a web origin: a tuple origin or an opaque origin. The zero
// value is an invalid origin that matches nothing.
//
// Origin is a comparable struct, but it must NOT be compared with == or
// used as a map key: the struct also holds the precursor and reason of an
// opaque origin, which are informational, so two copies of the same opaque
// origin (same nonce) can be unequal and land in different map keys. Use
// [Origin.SameOrigin] for decisions and [Origin.Key] for map keys; Key
// depends on the tuple or the nonce alone.
type Origin struct {
	tuple     tuple    // tuple origin; zero for opaque and invalid
	nonce     [16]byte // non-zero for opaque origins
	precursor tuple    // opaque origins only: the origin it came from, if known
	reason    Reason   // informational, ignored by every comparison
}

type tuple struct {
	scheme string
	host   string // serialized host: domain, a.b.c.d, or [v6]
	port   int32  // -1 when null (the scheme's default port)
}

// Site is a schemeful site: a scheme plus a registrable domain (eTLD+1), or
// the host itself for IP addresses and hosts that are public suffixes. An
// opaque site carries the nonce of its origin and equals only itself. The
// zero Site is invalid and equals nothing in [Site.Same]. Site is comparable
// and usable as a map key (cookie, cache and connection-pool partitions).
type Site struct {
	scheme string
	host   string // registrable domain, or the host when it has none
	nonce  [16]byte
}

// Reason says why an origin is opaque. It is informational (devtools,
// errors, trustworthiness of file:) and never affects comparison.
type Reason uint8

// Opaque origin reasons.
const (
	ReasonNone        Reason = iota // not opaque (or invalid)
	ReasonUnique                    // freshly created
	ReasonData                      // data: URL
	ReasonSandbox                   // sandboxed context without allow-same-origin
	ReasonFile                      // file: URL; potentially trustworthy
	ReasonAboutBlank                // about:blank or about:srcdoc with no creator
	ReasonOpaqueURL                 // another scheme with no origin
	ReasonBlobUnknown               // blob: URL with no live store entry
)

// NewOpaque returns a new opaque origin with a fresh random nonce, unequal
// to every other origin. precursor may be the zero Origin; if it is a tuple
// origin its tuple is kept as the precursor, and if it is opaque its own
// precursor is. A why of ReasonNone or an unknown value becomes
// ReasonUnique.
func NewOpaque(precursor Origin, why Reason) Origin {
	var nonce [16]byte
	for nonce == ([16]byte{}) {
		rand.Read(nonce[:]) // never fails since Go 1.24
	}
	return NewOpaqueFromNonce(nonce, precursor, why)
}

// NewOpaqueFromNonce is NewOpaque with a caller-chosen nonce, for tests and
// for rebuilding an origin received over IPC without [Origin.UnmarshalBinary].
// It returns the invalid zero Origin for an all-zero nonce, since a zero
// nonce means "not opaque". A precursor whose scheme or host exceeds the
// package limits is dropped (it is informational), so every opaque origin
// can be marshaled.
func NewOpaqueFromNonce(nonce [16]byte, precursor Origin, why Reason) Origin {
	if nonce == ([16]byte{}) {
		return Origin{}
	}
	if why == ReasonNone || why > maxReason {
		why = ReasonUnique
	}
	p := precursor.tuple
	if precursor.IsOpaque() {
		p = precursor.precursor
	}
	if len(p.scheme) > maxScheme || len(p.host) > maxHost {
		p = tuple{}
	}
	return Origin{nonce: nonce, precursor: p, reason: why}
}

// NewTuple returns the tuple origin (scheme, host, port). host is in URL
// serialized form. A port equal to the scheme's default is normalized to
// -1. It returns false if scheme is empty, or host is empty for a scheme
// that requires one. It also returns false when the scheme is not a
// lowercase URL scheme, host is not in serialized form (the URL host parser
// would change it), port is outside -1 to 65535 or set for file:, or scheme
// or host exceed the package limits.
func NewTuple(scheme, host string, port int) (Origin, bool) {
	if port == url.DefaultPort(scheme) {
		port = -1
	}
	t := tuple{scheme: scheme, host: host, port: int32(port)}
	if port < -1 || port > 65535 || !t.valid() {
		return Origin{}, false
	}
	return Origin{tuple: t}, true
}

// MarshalBinary and UnmarshalBinary encode an origin for IPC (browser
// process to renderer). Opaque origins keep nonce, precursor and reason, so
// a decoded copy is same-origin with the original and reports the same
// [Origin.Reason]. A decoded origin from a less privileged process is a
// claim to check, not authority; see "IPC and trust" in the package doc.
// The encoding is versioned; UnmarshalBinary rejects unknown versions and
// returns the invalid zero Origin on error.
//
// MarshalBinary fails with [ErrTooLarge] only for a tuple beyond the
// package limits. UnmarshalBinary returns [ErrEncoding] for anything it did
// not produce: truncated or oversized input, unknown versions or kinds,
// trailing bytes, a zero nonce, an unknown reason, or a tuple [NewTuple]
// would reject.
func (o Origin) MarshalBinary() ([]byte, error) {
	b := make([]byte, 0, 64)
	b = append(b, encodingVersion)
	switch {
	case o.isTuple():
		b = append(b, kindTuple)
		return o.tuple.append(b)
	case o.IsOpaque():
		b = append(b, kindOpaque)
		b = append(b, o.nonce[:]...)
		b = append(b, byte(o.reason))
		if o.precursor.scheme == "" {
			return append(b, 0), nil
		}
		b = append(b, 1)
		return o.precursor.append(b)
	}
	return append(b, kindInvalid), nil
}

// UnmarshalBinary decodes the output of MarshalBinary.
func (o *Origin) UnmarshalBinary(b []byte) error {
	*o = Origin{}
	d, err := decode(b)
	if err != nil {
		return err
	}
	*o = d
	return nil
}

// FileOriginPolicy selects how file: URLs get origins; the specifications
// leave it to the implementation. It is a parameter of [Resolver], not a
// process global, so two profiles can differ.
type FileOriginPolicy uint8

// File origin policies.
const (
	FileOpaque   FileOriginPolicy = iota // each file: URL gets a fresh opaque origin (ReasonFile)
	FileSameHost                         // all file: URLs share the tuple ("file", "", -1)
)

// StorageKey is the key for storage and blob URL ownership: an origin plus
// the top-level site it is embedded under (storage partitioning). Opaque
// origins compare by nonce, so two documents with the "null" serialization
// never share a key; this is the check net/bloburl cannot do because it
// keys on the serialized origin string. The zero StorageKey, or one with an
// invalid Origin or TopLevelSite, is invalid and equal to nothing. For an
// unpartitioned (top-level) document, TopLevelSite is the document's own
// [Origin.Site].
type StorageKey struct {
	Origin       Origin
	TopLevelSite Site
}

// Equal reports whether k and other are the same storage key: SameOrigin
// origins under the same top-level site. Invalid keys equal nothing.
func (k StorageKey) Equal(other StorageKey) bool {
	return k.Origin.SameOrigin(other.Origin) && k.TopLevelSite.Same(other.TopLevelSite)
}

// BlobStore resolves blob URLs. A blob URL entry is resolved when the URL
// is parsed (see fetch.NewRequest), so a later revocation does not affect an
// in-flight or already-created request.
//
// Implementations must be safe for concurrent use when the [Resolver] that
// holds them is shared between goroutines. The returned StorageKey is a
// value; the caller owns its copy, and later revocation does not change it.
type BlobStore interface {
	// BlobKey returns the storage key of the environment that created the
	// blob URL, and false if the URL is not in the store (revoked or
	// unknown). It must not retain or modify u. A key whose Origin is
	// invalid is treated as no entry.
	BlobKey(u *url.URL) (StorageKey, bool)
}

// Resolver derives origins from URLs under a fixed policy. The zero
// Resolver uses FileOpaque and has no blob store (every blob: URL is
// opaque).
//
// A Resolver is a small value: copy it freely, typically one per browser
// profile. Copies share the BlobStore. It is safe for concurrent use if the
// BlobStore is.
type Resolver struct {
	File  FileOriginPolicy
	Blobs BlobStore
}

// FromURL implements the URL Standard "origin" algorithm for u:
//
//   - http, https, ws, wss, ftp: the tuple origin of the URL.
//   - blob: [Resolver.FromBlobURL].
//   - file: per r.File; the opaque case has [ReasonFile].
//   - anything else, including data: and about:blank: opaque.
//
// Each call that yields an opaque origin returns a new opaque origin.
func (r Resolver) FromURL(u *url.URL) Origin {
	if u == nil {
		return Origin{}
	}
	switch u.Scheme {
	case "http", "https", "ws", "wss", "ftp":
		if t, ok := tupleOf(u); ok {
			return Origin{tuple: t}
		}
		return NewOpaque(Origin{}, ReasonOpaqueURL)
	case "blob":
		return r.FromBlobURL(u)
	case "file":
		if r.File == FileSameHost {
			return Origin{tuple: tuple{scheme: "file", port: -1}}
		}
		return NewOpaque(Origin{}, ReasonFile)
	case "data":
		return NewOpaque(Origin{}, ReasonData)
	case "about":
		if isAbout(u, "blank") || isAbout(u, "srcdoc") {
			return NewOpaque(Origin{}, ReasonAboutBlank)
		}
	}
	return NewOpaque(Origin{}, ReasonOpaqueURL)
}

// FromBlobURL returns the creator's origin for a blob: URL if the store has
// the entry, otherwise a new opaque origin ([ReasonBlobUnknown]). Unlike
// url.URL.Origin and bloburl.Origin, which parse the embedded URL, this
// cannot be fooled by "blob:https://victim.example/uuid" with no entry.
func (r Resolver) FromBlobURL(u *url.URL) Origin {
	if u != nil && u.Scheme == "blob" && r.Blobs != nil {
		if k, ok := r.Blobs.BlobKey(u); ok && k.Origin.IsValid() {
			return k.Origin
		}
	}
	return NewOpaque(Origin{}, ReasonBlobUnknown)
}

// BlobAccessible reports whether a client with storage key client may
// fetch the blob URL u: the entry must exist and its creator key must
// equal client (same origin, same top-level site). Opaque creators match
// only their own nonce.
func (r Resolver) BlobAccessible(u *url.URL, client StorageKey) bool {
	if u == nil || u.Scheme != "blob" || r.Blobs == nil {
		return false
	}
	k, ok := r.Blobs.BlobKey(u)
	return ok && k.Equal(client)
}

// FromHeader parses the value of an Origin request header: "null" gives a
// new opaque origin, otherwise a serialized tuple origin. It returns false
// for anything else, including a path, query or userinfo. The result is for
// comparing a header against an expected origin only.
//
// A tuple origin must be in exact serialized form with an http, https, ws,
// wss or ftp scheme: lowercase, no default port, no trailing slash, no
// surrounding white space. Values longer than the package limit are
// rejected.
func FromHeader(value string) (Origin, bool) {
	if value == "null" {
		return NewOpaque(Origin{}, ReasonUnique), true
	}
	if value == "" || len(value) > maxHeader {
		return Origin{}, false
	}
	u, err := url.Parse(value)
	if err != nil {
		return Origin{}, false
	}
	switch u.Scheme {
	case "http", "https", "ws", "wss", "ftp":
	default:
		return Origin{}, false
	}
	t, ok := tupleOf(u)
	// Only the exact serialization is accepted: no path, query, fragment,
	// userinfo, default port, upper case or surrounding white space.
	if !ok || !t.valid() || t.serialize() != value {
		return Origin{}, false
	}
	return Origin{tuple: t}, true
}

// Inherit returns the origin a document with URL u gets when created by
// creator, applying the HTML rules for URLs that inherit their creator's
// origin: about:blank and about:srcdoc, and blob: documents resolved
// through r. data: URLs do not inherit. For other URLs it returns
// r.FromURL(u). A zero creator gives an inheriting URL a new opaque origin
// ([ReasonAboutBlank]).
func (r Resolver) Inherit(u *url.URL, creator Origin) Origin {
	if u != nil && (isAbout(u, "blank") || isAbout(u, "srcdoc")) {
		if creator.IsValid() {
			return creator
		}
		return NewOpaque(Origin{}, ReasonAboutBlank)
	}
	return r.FromURL(u)
}

// SandboxFlags is a subset of the HTML sandboxing flags (HTML 7.5), as
// parsed from an iframe sandbox attribute or a CSP sandbox directive. Only
// [SandboxOrigin] changes the origin; the others restrict what the document
// may do (run script, submit forms, open popups, navigate the top level,
// download) and are carried here so one value describes the sandbox, but
// enforcing them is the job of the document and navigation code, not of
// this package. The zero value means "not sandboxed".
type SandboxFlags uint8

// Sandbox flags.
const (
	SandboxOrigin    SandboxFlags = 1 << iota // "sandboxed origin browsing context flag": no allow-same-origin
	SandboxScripts                            // "sandboxed scripts browsing context flag": no allow-scripts
	SandboxForms                              // "sandboxed forms browsing context flag": no allow-forms
	SandboxPopups                             // "sandboxed auxiliary navigation browsing context flag": no allow-popups
	SandboxTopNav                             // "sandboxed top-level navigation without user activation browsing context flag": no allow-top-navigation
	SandboxDownloads                          // "sandboxed downloads browsing context flag": no allow-downloads
)

// ForSandbox returns o unchanged unless flags includes [SandboxOrigin], in
// which case it returns a new opaque origin with o as precursor and
// [ReasonSandbox]. The other flags are ignored: they do not affect the
// origin, only what the document may do. A sandboxed document's origin is unique per document
// load, not per frame element.
func ForSandbox(o Origin, flags SandboxFlags) Origin {
	if flags&SandboxOrigin != 0 {
		return NewOpaque(o, ReasonSandbox)
	}
	return o
}

// OriginKey identifies an origin for map keys and equality: the tuple for
// tuple origins, the nonce alone for opaque ones, and the zero OriginKey
// for the invalid Origin. Precursor and reason are excluded, so every copy
// of an origin has the same Key.
type OriginKey struct {
	scheme, host string
	port         int32
	nonce        [16]byte
}

// Key returns the map key of o. Invalid origins return the zero OriginKey,
// which callers must not treat as matching anything; use [Origin.IsValid].
// Every invalid origin has that same zero key, so a map keyed on Key puts
// all invalid origins in one entry: check IsValid before inserting or
// looking up.
func (o Origin) Key() OriginKey {
	switch {
	case o.isTuple():
		return OriginKey{scheme: o.tuple.scheme, host: o.tuple.host, port: o.tuple.port}
	case o.IsOpaque():
		return OriginKey{nonce: o.nonce}
	}
	return OriginKey{}
}

// IsValid reports whether o is a tuple or opaque origin (not the zero
// value).
func (o Origin) IsValid() bool {
	return o.isTuple() || o.IsOpaque()
}

// IsOpaque reports whether o is an opaque origin.
func (o Origin) IsOpaque() bool {
	return o.nonce != [16]byte{}
}

// Reason returns why o is opaque, or [ReasonNone].
func (o Origin) Reason() Reason {
	if !o.IsOpaque() {
		return ReasonNone
	}
	return o.reason
}

// Precursor returns the tuple origin an opaque origin was derived from, or
// the zero Origin. For tuple origins it returns o.
func (o Origin) Precursor() Origin {
	switch {
	case o.isTuple():
		return o
	case o.IsOpaque():
		return Origin{tuple: o.precursor}
	}
	return Origin{}
}

// Scheme returns the scheme of a tuple origin, "" for opaque and invalid
// origins.
func (o Origin) Scheme() string {
	return o.tuple.scheme
}

// Host returns the serialized host of a tuple origin ("[::1]" for IPv6,
// Punycode for IDN), "" for opaque and invalid origins. A file: tuple has
// the empty host too.
func (o Origin) Host() string {
	return o.tuple.host
}

// Port returns the explicit port of a tuple origin, or -1 for the default
// port and for opaque and invalid origins.
func (o Origin) Port() int {
	if !o.isTuple() {
		return -1
	}
	return int(o.tuple.port)
}

// Serialize implements the HTML "ASCII serialization of an origin":
// "scheme://host" or "scheme://host:port" for tuple origins; "null" for
// opaque and invalid ones. Default ports are omitted. It is unsafe as a map
// key (all opaque origins collide); use the Origin value or [Origin.Site].
func (o Origin) Serialize() string {
	if !o.isTuple() {
		return "null"
	}
	return o.tuple.serialize()
}

// String returns [Origin.Serialize].
func (o Origin) String() string {
	return o.Serialize()
}

// SameOrigin implements "same origin": both valid and opaque with equal
// nonces, or both tuples with equal scheme, host and port. It is false when
// either origin is invalid, so o.SameOrigin(o) is false for the zero value.
func (o Origin) SameOrigin(other Origin) bool {
	switch {
	case o.IsOpaque():
		return o.nonce == other.nonce
	case o.isTuple():
		return !other.IsOpaque() && o.tuple == other.tuple
	}
	return false
}

// SameSite implements the HTML schemeful "same site": both valid and opaque
// with equal nonces, or both tuples with equal scheme and equal registrable
// domain (net/psl; the host itself when it has none, such as IP addresses,
// "localhost" and public suffixes). Ports are ignored. False for invalid
// origins. A host the list cannot judge, such as one with an empty label
// ("x..example.com"), is its own site: it is same-site only with the same
// host, the safe direction.
func (o Origin) SameSite(other Origin) bool {
	return o.Site().Same(other.Site())
}

// SameSiteSchemeless is like [Origin.SameSite] but ignores the scheme. It
// is the comparison CORP "same-site" and legacy cookie code use. Opaque
// origins match only an identical nonce. Tuples with an empty host (file:
// under [FileSameHost], some non-special schemes) are schemelessly same-site
// only with an empty-host tuple of the same scheme.
func (o Origin) SameSiteSchemeless(other Origin) bool {
	switch {
	case o.IsOpaque():
		return o.nonce == other.nonce
	case o.isTuple() && other.isTuple():
		if o.tuple.host == "" || other.tuple.host == "" {
			return o.tuple.host == other.tuple.host && o.tuple.scheme == other.tuple.scheme
		}
		return siteHost(o.tuple.host) == siteHost(other.tuple.host)
	}
	return false
}

// Site returns the schemeful site of o: the key for cookie partitions,
// HTTP cache partitions and connection-pool partitions. For an opaque
// origin the site is opaque and unique to that origin; the invalid origin
// gives the invalid Site.
func (o Origin) Site() Site {
	switch {
	case o.IsOpaque():
		return Site{nonce: o.nonce}
	case o.isTuple():
		return Site{scheme: o.tuple.scheme, host: siteHost(o.tuple.host)}
	}
	return Site{}
}

// IsPotentiallyTrustworthy implements the Secure Contexts "potentially
// trustworthy origin" algorithm for an origin: https and wss tuples,
// loopback IPs, "localhost" and "*.localhost" are trustworthy; plain http
// and ws to other hosts are not; opaque origins are not, except [ReasonFile]
// ones. Invalid origins are not trustworthy. For a URL, which is what mixed
// content needs, use [IsPotentiallyTrustworthyURL].
func (o Origin) IsPotentiallyTrustworthy() bool {
	switch {
	case o.IsOpaque():
		return o.reason == ReasonFile
	case o.isTuple():
		return o.tuple.trustworthy()
	}
	return false
}

// IsPotentiallyTrustworthyURL implements "potentially trustworthy URL":
// about:blank, about:srcdoc, data: and file: URLs are trustworthy; blob: and
// filesystem: URLs are judged by the URL they embed; others by the origin of
// the URL.
func IsPotentiallyTrustworthyURL(u *url.URL) bool {
	if u == nil {
		return false
	}
	switch u.Scheme {
	case "about":
		return isAbout(u, "blank") || isAbout(u, "srcdoc")
	case "data", "file":
		return true
	case "blob", "filesystem":
		// The origin of the embedded URL: http(s) gives its tuple, file:
		// is trustworthy, anything else (blob: in blob:, data:, garbage)
		// is an opaque origin and is not.
		inner, err := url.Parse(u.Pathname())
		if err != nil {
			return false
		}
		switch inner.Scheme {
		case "http", "https":
			t, ok := tupleOf(inner)
			return ok && t.trustworthy()
		case "file":
			return true
		}
		return false
	case "http", "https", "ws", "wss", "ftp":
		t, ok := tupleOf(u)
		return ok && t.trustworthy()
	}
	return false
}

// Serialize returns "scheme://registrable-domain" for tuple sites, and
// "null" for opaque and invalid ones. It is stable across processes, so it
// can key on-disk partitions, but opaque sites must not be persisted.
func (s Site) Serialize() string {
	if s.scheme == "" || s.nonce != ([16]byte{}) {
		return "null"
	}
	return s.scheme + "://" + s.host
}

// String returns [Site.Serialize].
func (s Site) String() string {
	return s.Serialize()
}

// Scheme returns the scheme of a tuple site, "" for opaque and invalid
// sites.
func (s Site) Scheme() string {
	return s.scheme
}

// IsOpaque reports whether s is an opaque site.
func (s Site) IsOpaque() bool {
	return s.nonce != [16]byte{}
}

// IsValid reports whether s is not the zero Site.
func (s Site) IsValid() bool {
	return s.scheme != "" || s.IsOpaque()
}

// Same reports whether s and other are the same valid site. Use it instead
// of == for decisions, because the zero Site == the zero Site.
func (s Site) Same(other Site) bool {
	return s.IsValid() && s == other
}

// SiteFromHost returns the schemeful site for a scheme and host without
// building an Origin, for callers holding only a URL host. A host not in
// serialized form is run through the URL host parser first (so Unicode
// becomes Punycode); one it rejects, or an invalid scheme, gives the
// invalid Site.
func SiteFromHost(scheme, host string) Site {
	t := tuple{scheme: scheme, host: host, port: -1}
	if !t.valid() {
		// Not in serialized form: run the host parser, which also turns
		// Unicode into Punycode and upper case into lower case.
		special := url.IsSpecialScheme(scheme)
		h, err := url.ParseHost(host, !special)
		if err != nil {
			return Site{}
		}
		t.host = h.String()
		if !t.valid() {
			return Site{}
		}
	}
	return Site{scheme: t.scheme, host: siteHost(t.host)}
}

// Relation is the Sec-Fetch-Site relation between initiator and target. The
// zero value is [RelInvalid], which is never sent and never means
// same-origin.
type Relation uint8

// Relations, ordered from most to least trusted (RelNone aside).
const (
	RelInvalid    Relation = iota // zero value: not computed
	RelSameOrigin                 // "same-origin"
	RelSameSite                   // "same-site"
	RelCrossSite                  // "cross-site"
	RelNone                       // "none": browser-initiated
)

// String returns the Sec-Fetch-Site token, and "" for [RelInvalid].
func (r Relation) String() string {
	switch r {
	case RelSameOrigin:
		return "same-origin"
	case RelSameSite:
		return "same-site"
	case RelCrossSite:
		return "cross-site"
	case RelNone:
		return "none"
	}
	return ""
}

// Relate returns the relation of one target to an initiator: same-origin,
// same-site, else cross-site; RelInvalid if either origin is invalid.
func Relate(initiator, target Origin) Relation {
	switch {
	case !initiator.IsValid() || !target.IsValid():
		return RelInvalid
	case initiator.SameOrigin(target):
		return RelSameOrigin
	case initiator.SameSite(target):
		return RelSameSite
	}
	return RelCrossSite
}

// RelateChain implements the Sec-Fetch-Site computation over a request's
// whole URL list: it starts at same-origin and any same-site hop raises it
// to same-site, any cross-site hop to cross-site (and stops). When
// browserInitiated is true the result is [RelNone], whatever the chain; the
// flag lives on the request, so it survives redirects, which a Worse-style
// fold over Relation values cannot do. An invalid initiator with
// browserInitiated false is cross-site (fail closed), and so are an empty
// urlList and any invalid origin in it.
func RelateChain(initiator Origin, browserInitiated bool, urlList []Origin) Relation {
	if browserInitiated {
		return RelNone
	}
	if !initiator.IsValid() || len(urlList) == 0 {
		return RelCrossSite
	}
	rel := RelSameOrigin
	for _, target := range urlList {
		switch Relate(initiator, target) {
		case RelSameOrigin:
		case RelSameSite:
			rel = RelSameSite
		default: // cross-site, or an invalid target (fail closed)
			return RelCrossSite
		}
	}
	return rel
}

// maxReason is the largest defined Reason.
const maxReason = ReasonBlobUnknown

func (o Origin) isTuple() bool { return o.tuple.scheme != "" }

// tupleOf returns the tuple origin of a URL with a special non-file scheme.
func tupleOf(u *url.URL) (tuple, bool) {
	if u.Host == nil {
		return tuple{}, false
	}
	port := u.Port
	if port == url.DefaultPort(u.Scheme) {
		port = -1
	}
	return tuple{scheme: u.Scheme, host: u.Host.String(), port: int32(port)}, true
}

// isAbout reports whether u "matches about:blank" (or about:srcdoc, per
// path): scheme about, the given path, no credentials and no host. The query
// and fragment are ignored.
func isAbout(u *url.URL, path string) bool {
	return u.Scheme == "about" && u.Host == nil && u.Username == "" && u.Password == "" &&
		u.Pathname() == path
}

func (t tuple) serialize() string {
	if t.port < 0 {
		return t.scheme + "://" + t.host
	}
	var b [5]byte
	i := len(b)
	for p := t.port; ; p /= 10 {
		i--
		b[i] = byte('0' + p%10)
		if p < 10 {
			break
		}
	}
	return t.scheme + "://" + t.host + ":" + string(b[i:])
}

// valid reports whether t is what NewTuple accepts: a lowercase URL scheme,
// a host in serialized form (required for special schemes other than file),
// a port in range and not the scheme's default, and the length limits.
func (t tuple) valid() bool {
	if t.scheme == "" || len(t.scheme) > maxScheme || len(t.host) > maxHost ||
		t.port < -1 || t.port > 65535 || (t.port != -1 && int(t.port) == url.DefaultPort(t.scheme)) {
		return false
	}
	for i := 0; i < len(t.scheme); i++ {
		c := t.scheme[i]
		switch {
		case c >= 'a' && c <= 'z':
		case i > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'):
		default:
			return false
		}
	}
	special := url.IsSpecialScheme(t.scheme)
	if t.scheme == "file" && t.port != -1 {
		return false
	}
	if t.host == "" {
		return !special || t.scheme == "file"
	}
	h, err := url.ParseHost(t.host, !special)
	return err == nil && h.String() == t.host
}

// trustworthy is Secure Contexts 3.1 for a tuple origin.
func (t tuple) trustworthy() bool {
	switch t.scheme {
	case "https", "wss", "file":
		return true
	}
	h := t.host
	if h == "[::1]" {
		return true
	}
	if a, ok := parseIPv4(h); ok {
		return a[0] == 127
	}
	h = strings.TrimSuffix(h, ".")
	return h == "localhost" || strings.HasSuffix(h, ".localhost")
}

// append appends the encoding of t: scheme and host with 16-bit lengths,
// then the port as a 32-bit two's complement integer.
func (t tuple) append(b []byte) ([]byte, error) {
	if len(t.scheme) > maxScheme || len(t.host) > maxHost {
		return nil, ErrTooLarge
	}
	b = binary.BigEndian.AppendUint16(b, uint16(len(t.scheme)))
	b = append(b, t.scheme...)
	b = binary.BigEndian.AppendUint16(b, uint16(len(t.host)))
	b = append(b, t.host...)
	return binary.BigEndian.AppendUint32(b, uint32(t.port)), nil
}

// decode parses the MarshalBinary encoding. Every field is checked against
// the invariants the constructors keep, so a decoded Origin is one this
// package could have built.
func decode(b []byte) (Origin, error) {
	if len(b) < 2 || len(b) > maxBinary || b[0] != encodingVersion {
		return Origin{}, ErrEncoding
	}
	kind, b := b[1], b[2:]
	var o Origin
	var err error
	switch kind {
	case kindInvalid:
	case kindTuple:
		o.tuple, b, err = decodeTuple(b)
	case kindOpaque:
		if len(b) < 18 {
			return Origin{}, ErrEncoding
		}
		copy(o.nonce[:], b)
		o.reason = Reason(b[16])
		flag := b[17]
		b = b[18:]
		if o.nonce == ([16]byte{}) || o.reason == ReasonNone || o.reason > maxReason || flag > 1 {
			return Origin{}, ErrEncoding
		}
		if flag == 1 {
			o.precursor, b, err = decodeTuple(b)
		}
	default:
		return Origin{}, ErrEncoding
	}
	if err != nil || len(b) != 0 {
		return Origin{}, ErrEncoding
	}
	return o, nil
}

func decodeTuple(b []byte) (tuple, []byte, error) {
	var t tuple
	var ok bool
	if t.scheme, b, ok = decodeString(b); !ok {
		return tuple{}, nil, ErrEncoding
	}
	if t.host, b, ok = decodeString(b); !ok || len(b) < 4 {
		return tuple{}, nil, ErrEncoding
	}
	t.port = int32(binary.BigEndian.Uint32(b))
	if !t.valid() {
		return tuple{}, nil, ErrEncoding
	}
	return t, b[4:], nil
}

func decodeString(b []byte) (string, []byte, bool) {
	if len(b) < 2 {
		return "", nil, false
	}
	n := int(binary.BigEndian.Uint16(b))
	b = b[2:]
	if n > len(b) {
		return "", nil, false
	}
	return string(b[:n]), b[n:], true
}

// siteHost returns the registrable domain of a serialized host, or the host
// itself for IP addresses, hosts that are public suffixes, and hosts the
// list cannot judge. A trailing dot is kept, so "example.com." and
// "example.com" are different sites.
func siteHost(h string) string {
	if h == "" || strings.HasPrefix(h, "[") {
		return h
	}
	if _, ok := parseIPv4(h); ok {
		return h
	}
	d, err := psl.RegistrableDomain(h)
	if err != nil || d == "" {
		return h
	}
	if strings.HasSuffix(h, ".") && !strings.HasSuffix(d, ".") {
		d += "."
	}
	return d
}

// parseIPv4 parses the serialized form of an IPv4 host: four decimal
// numbers 0-255 without leading zeros.
func parseIPv4(h string) ([4]byte, bool) {
	var a [4]byte
	for i := range 4 {
		if i > 0 {
			if h == "" || h[0] != '.' {
				return a, false
			}
			h = h[1:]
		}
		n, digits := 0, 0
		for digits < len(h) && h[digits] >= '0' && h[digits] <= '9' {
			n = n*10 + int(h[digits]-'0')
			digits++
			if n > 255 {
				return a, false
			}
		}
		if digits == 0 || digits > 1 && h[0] == '0' {
			return a, false
		}
		a[i] = byte(n)
		h = h[digits:]
	}
	return a, h == ""
}
