package origin

import "testing"

// The tables below are the specification and WPT examples the
// implementation must satisfy. Each row is documented in a comment so a
// reviewer can check the sketch against the sources before code exists.
// Tests skip until the sketch is implemented.

func skipSketch(t *testing.T) {
	t.Helper()
	t.Skip("sketch: not implemented")
}

// TestSerialize: URL Standard 4.7 and HTML 7.1.1. Input is a URL, want is
// the ASCII serialization.
//
//	https://example.com/path?q#f      https://example.com
//	http://example.com:80/            http://example.com        (default port dropped)
//	http://example.com:8080/          http://example.com:8080
//	https://EXAMPLE.com./             https://example.com.      (host normalized, trailing dot kept)
//	http://[::1]:3000/                http://[::1]:3000
//	ws://example.com/                 ws://example.com
//	wss://example.com:443/            wss://example.com
//	ftp://example.com/                ftp://example.com
//	https://user:pw@example.com/      https://example.com      (credentials never serialized)
//	http://例え.jp/                    http://xn--r8jz45g.jp
//	data:text/html,hi                 null
//	about:blank                       null
//	javascript:alert(1)               null
//	mailto:a@b.example                null
//	file:///etc/passwd                null                     (FileOpaque policy)
//	blob:https://example.com/uuid     https://example.com      (embedded URL; FromBlobURL needs a store entry)
//	blob:null/uuid                    null
//	blob:ftp://example.com/uuid       null                     (only http(s) inner)
//	blob:blob:https://a.example/u/u   null
func TestSerialize(t *testing.T) { skipSketch(t) }

// TestSameOrigin: HTML 7.1.1 "same origin". WPT html/browsers/origin
// and url/origin tests.
//
//	https://a.example/ vs https://a.example:443/         same
//	https://a.example/ vs http://a.example/              different (scheme)
//	https://a.example/ vs https://a.example:8443/        different (port)
//	https://a.example/ vs https://www.a.example/         different (host)
//	https://a.example/ vs https://A.EXAMPLE/             same (host lowercased by URL parser)
//	data:, vs data:,                                     different (distinct opaque origins)
//	NewOpaque(zero, ReasonUnique) vs its copy            same (nonce identity)
//	NewOpaque() vs NewOpaque()                           different
//	zero Origin vs zero Origin                           DIFFERENT: SameOrigin is false (fail closed)
//	opaque copy with a different precursor/reason, same nonce   same; Key() equal; == may differ (do not use ==)
//	NewOpaqueFromNonce([16]byte{}, ...)                  invalid zero Origin
//	zero Origin vs a tuple origin                        different
//	opaque origin after MarshalBinary/UnmarshalBinary    same as the original
//	file:///a vs file:///b                               different under Resolver{File: FileOpaque}, same under FileSameHost
func TestSameOrigin(t *testing.T) { skipSketch(t) }

// TestSameSite: HTML 7.1.1 "schemelessly same site" / "same site", RFC
// 6265bis 5.2, web-platform-tests cookies/samesite and fetch/metadata
// (sec-fetch-site).
//
//	https://a.example.com vs https://b.example.com       same-site (eTLD+1 example.com)
//	https://a.example.com vs http://a.example.com        cross-site (scheme), same-site schemeless
//	https://a.example.com:8443 vs https://a.example.com  same-site (port ignored)
//	https://foo.github.io vs https://bar.github.io       cross-site (github.io is a public suffix)
//	https://a.co.uk vs https://b.co.uk                   cross-site (co.uk is a public suffix)
//	https://x.a.co.uk vs https://y.a.co.uk               same-site
//	https://localhost vs https://localhost:3000          same-site (host itself)
//	https://127.0.0.1 vs https://127.0.0.1:8080          same-site
//	https://127.0.0.1 vs https://127.0.0.2               cross-site (IPs: whole address)
//	https://[::1] vs https://[::1]:1                     same-site
//	https://com vs https://com                           same-site (public suffix itself: host compared)
//	https://example.com vs https://example.com.          cross-site (trailing dot differs; PSL does not strip it)
//	https://xn--r8jz45g.jp vs http://例え.jp              scheme differs: cross-site
//	data:, vs https://example.com                        cross-site (opaque)
func TestSameSite(t *testing.T) { skipSketch(t) }

// TestSiteKey: Site is comparable and stable.
//
//	https://a.example.com.Site() == https://b.example.com.Site()
//	Serialize: "https://example.com"
//	opaque.Site().Serialize() == "null"; two opaque sites unequal
func TestSiteKey(t *testing.T) { skipSketch(t) }

// TestInherit: HTML 7.1.2 and 7.3.1 (navigating) / about:blank handling.
//
//	about:blank created by https://a.example     https://a.example
//	about:srcdoc created by https://a.example    https://a.example
//	about:blank with zero creator                opaque (ReasonAboutBlank)
//	data: URL navigated from https://a.example   opaque, NOT a.example
//	javascript: URL                              keeps creator origin (handled by navigation, documented)
//	blob:https://a.example/uuid created by a.example    a.example when store has entry
//	same blob URL, store empty (revoked)         opaque (ReasonBlobUnknown)
//	blob:https://victim.example/forged, no entry opaque (the forged-URL case)
func TestInherit(t *testing.T) { skipSketch(t) }

// TestSandbox: HTML 7.5 sandboxing. WPT html/browsers/sandboxing.
//
//	no flags                                     origin unchanged
//	SandboxOrigin                                new opaque origin, ReasonSandbox
//	SandboxOrigin, same doc loaded twice         two different opaque origins
//	SandboxScripts only                          origin unchanged
//	sandboxed origin vs its parent               cross-origin and cross-site
func TestSandbox(t *testing.T) { skipSketch(t) }

// TestFromHeader: Origin request header grammar (RFC 6454 7.1, Fetch
// "serializing a request origin").
//
//	"null"                      opaque, ok
//	"https://a.example"         ok
//	"https://a.example:8443"    ok
//	"https://a.example/"        not ok (path)
//	"https://u@a.example"       not ok (userinfo)
//	"a.example"                 not ok (no scheme)
//	"https://a.example https://b.example"  not ok (list)
//	""                          not ok
func TestFromHeader(t *testing.T) { skipSketch(t) }

// TestPotentiallyTrustworthy: Secure Contexts 3.1.
//
//	https://a.example, wss://a.example           yes
//	http://localhost, http://foo.localhost       yes
//	http://127.0.0.1, http://[::1]               yes
//	http://127.1.2.3                             yes (whole 127/8)
//	http://a.example, ws://a.example             no
//	http://localhost.example                     no
//	file:///x origin (ReasonFile)                yes
//	opaque from data:                            no
func TestPotentiallyTrustworthy(t *testing.T) { skipSketch(t) }

// TestRelate: Fetch Metadata 3.1 Sec-Fetch-Site; redirect folding.
//
//	same origin                                  same-origin
//	same site, different origin                  same-site
//	cross-site                                   cross-site
//	chain a.example -> a.example -> b.example    cross-site
//	chain a.example -> sub.a.example -> a.example same-site (a same-site hop caps same-origin)
//	user-initiated (browserInitiated)            none (see TestRelateChain)
func TestRelate(t *testing.T) { skipSketch(t) }

// TestZeroValues: fail-closed behaviour.
//
//	Origin{}.SameOrigin(Origin{})            false
//	Origin{}.SameSite(Origin{})              false
//	Origin{}.Serialize()                     "null"
//	Origin{}.IsPotentiallyTrustworthy()      false
//	Site{}.Same(Site{})                      false
//	Relation(0)                              RelInvalid, String() == ""
//	Relate(Origin{}, tuple)                  RelInvalid
//	RelateChain(Origin{}, false, [tuple])    RelCrossSite
func TestZeroValues(t *testing.T) { skipSketch(t) }

// TestRelateChain: Sec-Fetch-Site over the URL list, with the
// browser-initiated flag.
//
//	browserInitiated, chain a -> b                  none (flag survives the redirect)
//	initiator a, chain a                            same-origin
//	initiator a, chain a -> sub.a                   same-site
//	initiator a, chain a -> sub.a -> a              same-site (stays raised)
//	initiator a, chain a -> b -> a                  cross-site (stays raised)
//	initiator a (https), chain a -> http://a        cross-site (schemeful)
func TestRelateChain(t *testing.T) { skipSketch(t) }

// TestPotentiallyTrustworthyURL: Secure Contexts "potentially trustworthy
// URL".
//
//	about:blank, about:srcdoc                 yes
//	data:text/html,hi                         yes
//	file:///x                                 yes (also Origin with ReasonFile)
//	blob:https://a.example/uuid               yes (embedded https)
//	blob:http://a.example/uuid                no
//	https://a.example/, wss://a.example/      yes
//	http://localhost/, http://[::1]/          yes
//	http://a.example/                         no
func TestPotentiallyTrustworthyURL(t *testing.T) { skipSketch(t) }

// TestBlobStorageKey: blob URL access is keyed on storage key, not on the
// serialized origin string.
//
//	creator https://a.example top https://t.example; client the same key    accessible
//	client https://a.example under top https://other.example                not accessible (partition)
//	creator opaque O1 (serializes "null"); client opaque O2 (also "null")   not accessible
//	creator opaque O1; client O1 (copy)                                     accessible
//	entry revoked                                                           not accessible, FromBlobURL opaque ReasonBlobUnknown
func TestBlobStorageKey(t *testing.T) { skipSketch(t) }

// TestIPC: MarshalBinary round trip.
//
//	tuple, opaque with precursor, opaque without, zero    all round-trip; zero stays invalid
//	truncated or unknown version                          error, result is the zero Origin
func TestIPC(t *testing.T) { skipSketch(t) }
