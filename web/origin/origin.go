// Package origin is the web origin model of the HTML Standard (7.1 "Origin")
// and the URL Standard (4.7 "origin"): tuple and opaque origins, their
// serialization, same-origin and same-site comparison, schemeful sites, the
// Sec-Fetch-Site relation, and the origin rules for blob:, data:,
// about:blank, file: and sandboxed frames.
//
// STATUS: API SKETCH. Every function body panics with "sketch". The types
// and doc comments are the proposal under review; nothing here is
// implemented yet.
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
package origin

import (
	"git.radon.win/radon/radlib-go/net/url"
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
	ReasonAboutBlank                // about:blank with no creator
	ReasonOpaqueURL                 // another scheme with no origin
	ReasonBlobUnknown               // blob: URL with no live store entry
)

// NewOpaque returns a new opaque origin with a fresh random nonce, unequal
// to every other origin. precursor may be the zero Origin; if it is a tuple
// origin its tuple is kept as the precursor.
func NewOpaque(precursor Origin, why Reason) Origin { panic("sketch") }

// NewOpaqueFromNonce is NewOpaque with a caller-chosen nonce, for tests and
// for rebuilding an origin received over IPC without [Origin.UnmarshalBinary].
// It returns the invalid zero Origin for an all-zero nonce, since a zero
// nonce means "not opaque".
func NewOpaqueFromNonce(nonce [16]byte, precursor Origin, why Reason) Origin { panic("sketch") }

// NewTuple returns the tuple origin (scheme, host, port). host is in URL
// serialized form. A port equal to the scheme's default is normalized to
// -1. It returns false if scheme is empty, or host is empty for a scheme
// that requires one.
func NewTuple(scheme, host string, port int) (Origin, bool) { panic("sketch") }

// MarshalBinary and UnmarshalBinary encode an origin for IPC (browser
// process to renderer). Opaque origins keep nonce, precursor and reason.
// The encoding is versioned; UnmarshalBinary rejects unknown versions and
// returns the invalid zero Origin on error.
func (o Origin) MarshalBinary() ([]byte, error) { panic("sketch") }

// UnmarshalBinary decodes the output of MarshalBinary.
func (o *Origin) UnmarshalBinary(b []byte) error { panic("sketch") }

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
// keys on the serialized origin string.
type StorageKey struct {
	Origin       Origin
	TopLevelSite Site
}

// Equal reports whether k and other are the same storage key: SameOrigin
// origins under the same top-level site. Invalid keys equal nothing.
func (k StorageKey) Equal(other StorageKey) bool { panic("sketch") }

// BlobStore resolves blob URLs. A blob URL entry is resolved when the URL
// is parsed (see fetch.NewRequest), so a later revocation does not affect an
// in-flight or already-created request.
type BlobStore interface {
	// BlobKey returns the storage key of the environment that created the
	// blob URL, and false if the URL is not in the store (revoked or
	// unknown).
	BlobKey(u *url.URL) (StorageKey, bool)
}

// Resolver derives origins from URLs under a fixed policy. The zero
// Resolver uses FileOpaque and has no blob store (every blob: URL is
// opaque).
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
func (r Resolver) FromURL(u *url.URL) Origin { panic("sketch") }

// FromBlobURL returns the creator's origin for a blob: URL if the store has
// the entry, otherwise a new opaque origin ([ReasonBlobUnknown]). Unlike
// url.URL.Origin and bloburl.Origin, which parse the embedded URL, this
// cannot be fooled by "blob:https://victim.example/uuid" with no entry.
func (r Resolver) FromBlobURL(u *url.URL) Origin { panic("sketch") }

// BlobAccessible reports whether a client with storage key client may
// fetch the blob URL u: the entry must exist and its creator key must
// equal client (same origin, same top-level site). Opaque creators match
// only their own nonce.
func (r Resolver) BlobAccessible(u *url.URL, client StorageKey) bool { panic("sketch") }

// FromHeader parses the value of an Origin request header: "null" gives a
// new opaque origin, otherwise a serialized tuple origin. It returns false
// for anything else, including a path, query or userinfo. The result is for
// comparing a header against an expected origin only.
func FromHeader(value string) (Origin, bool) { panic("sketch") }

// Inherit returns the origin a document with URL u gets when created by
// creator, applying the HTML rules for URLs that inherit their creator's
// origin: about:blank and about:srcdoc, and blob: documents resolved
// through r. data: URLs do not inherit. For other URLs it returns
// r.FromURL(u). A zero creator gives an inheriting URL a new opaque origin
// ([ReasonAboutBlank]).
func (r Resolver) Inherit(u *url.URL, creator Origin) Origin { panic("sketch") }

// SandboxFlags is the subset of HTML sandboxing flags that affect origins.
type SandboxFlags uint8

// Sandbox flags.
const (
	SandboxOrigin SandboxFlags = 1 << iota // "sandboxed origin browsing context flag": no allow-same-origin
	SandboxScripts
	SandboxForms
	SandboxPopups
	SandboxTopNav
	SandboxDownloads
)

// ForSandbox returns o unchanged unless flags includes [SandboxOrigin], in
// which case it returns a new opaque origin with o as precursor and
// [ReasonSandbox]. A sandboxed document's origin is unique per document
// load, not per frame element.
func ForSandbox(o Origin, flags SandboxFlags) Origin { panic("sketch") }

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
func (o Origin) Key() OriginKey { panic("sketch") }

// IsValid reports whether o is a tuple or opaque origin (not the zero
// value).
func (o Origin) IsValid() bool { panic("sketch") }

// IsOpaque reports whether o is an opaque origin.
func (o Origin) IsOpaque() bool { panic("sketch") }

// Reason returns why o is opaque, or [ReasonNone].
func (o Origin) Reason() Reason { panic("sketch") }

// Precursor returns the tuple origin an opaque origin was derived from, or
// the zero Origin. For tuple origins it returns o.
func (o Origin) Precursor() Origin { panic("sketch") }

// Scheme returns the scheme of a tuple origin, "" otherwise.
func (o Origin) Scheme() string { panic("sketch") }

// Host returns the serialized host of a tuple origin ("[::1]" for IPv6).
func (o Origin) Host() string { panic("sketch") }

// Port returns the explicit port of a tuple origin, or -1 for the default.
func (o Origin) Port() int { panic("sketch") }

// Serialize implements the HTML "ASCII serialization of an origin":
// "scheme://host" or "scheme://host:port" for tuple origins; "null" for
// opaque and invalid ones. Default ports are omitted. It is unsafe as a map
// key (all opaque origins collide); use the Origin value or [Origin.Site].
func (o Origin) Serialize() string { panic("sketch") }

// String returns [Origin.Serialize].
func (o Origin) String() string { panic("sketch") }

// SameOrigin implements "same origin": both valid and opaque with equal
// nonces, or both tuples with equal scheme, host and port. It is false when
// either origin is invalid, so o.SameOrigin(o) is false for the zero value.
func (o Origin) SameOrigin(other Origin) bool { panic("sketch") }

// SameSite implements the HTML schemeful "same site": both valid and opaque
// with equal nonces, or both tuples with equal scheme and equal registrable
// domain (net/psl; the host itself when it has none, such as IP addresses,
// "localhost" and public suffixes). Ports are ignored. False for invalid
// origins.
func (o Origin) SameSite(other Origin) bool { panic("sketch") }

// SameSiteSchemeless is like [Origin.SameSite] but ignores the scheme. It
// is the comparison CORP "same-site" and legacy cookie code use. Opaque
// origins match only an identical nonce.
func (o Origin) SameSiteSchemeless(other Origin) bool { panic("sketch") }

// Site returns the schemeful site of o: the key for cookie partitions,
// HTTP cache partitions and connection-pool partitions. For an opaque
// origin the site is opaque and unique to that origin; the invalid origin
// gives the invalid Site.
func (o Origin) Site() Site { panic("sketch") }

// IsPotentiallyTrustworthy implements the Secure Contexts "potentially
// trustworthy origin" algorithm for an origin: https and wss tuples,
// loopback IPs, "localhost" and "*.localhost" are trustworthy; plain http
// and ws to other hosts are not; opaque origins are not, except [ReasonFile]
// ones. Invalid origins are not trustworthy. For a URL, which is what mixed
// content needs, use [IsPotentiallyTrustworthyURL].
func (o Origin) IsPotentiallyTrustworthy() bool { panic("sketch") }

// IsPotentiallyTrustworthyURL implements "potentially trustworthy URL":
// about:blank, about:srcdoc, data: and file: URLs are trustworthy; blob: and
// filesystem: URLs are judged by the URL they embed; others by the origin of
// the URL.
func IsPotentiallyTrustworthyURL(u *url.URL) bool { panic("sketch") }

// Serialize returns "scheme://registrable-domain" for tuple sites, and
// "null" for opaque and invalid ones. It is stable across processes, so it
// can key on-disk partitions, but opaque sites must not be persisted.
func (s Site) Serialize() string { panic("sketch") }

// String returns [Site.Serialize].
func (s Site) String() string { panic("sketch") }

// Scheme returns the scheme of a tuple site.
func (s Site) Scheme() string { panic("sketch") }

// IsOpaque reports whether s is an opaque site.
func (s Site) IsOpaque() bool { panic("sketch") }

// IsValid reports whether s is not the zero Site.
func (s Site) IsValid() bool { panic("sketch") }

// Same reports whether s and other are the same valid site. Use it instead
// of == for decisions, because the zero Site == the zero Site.
func (s Site) Same(other Site) bool { panic("sketch") }

// SiteFromHost returns the schemeful site for a scheme and host without
// building an Origin, for callers holding only a URL host.
func SiteFromHost(scheme, host string) Site { panic("sketch") }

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
func (r Relation) String() string { panic("sketch") }

// Relate returns the relation of one target to an initiator: same-origin,
// same-site, else cross-site; RelInvalid if either origin is invalid.
func Relate(initiator, target Origin) Relation { panic("sketch") }

// RelateChain implements the Sec-Fetch-Site computation over a request's
// whole URL list: it starts at same-origin and any same-site hop raises it
// to same-site, any cross-site hop to cross-site (and stops). When
// browserInitiated is true the result is [RelNone], whatever the chain; the
// flag lives on the request, so it survives redirects, which a Worse-style
// fold over Relation values cannot do. An invalid initiator with
// browserInitiated false is cross-site (fail closed).
func RelateChain(initiator Origin, browserInitiated bool, urlList []Origin) Relation {
	panic("sketch")
}
