package csp

import (
	"git.radon.win/radon/radgo/radlib/net/url"
)

// ExprKind is the grammar a source expression matched.
type ExprKind uint8

// Source expression kinds. The zero value, ExprInvalid, matches nothing.
const (
	ExprInvalid ExprKind = iota // matched no grammar; kept only in Directive.Value
	ExprStar                    // exactly "*": any http(s) URL, or the self-origin's scheme
	ExprScheme                  // scheme-source: "https:", "data:"
	ExprHost                    // host-source: "example.com", "*.example.com:*", "https://a.example/p/"
	ExprKeyword                 // keyword-source, including 'none'
	ExprNonce                   // nonce-source: 'nonce-...'
	ExprHash                    // hash-source: 'sha256-...'
)

// Keyword is a keyword-source.
type Keyword uint8

// Keywords, matched ASCII case-insensitively. The zero value means "not a
// keyword".
const (
	KeywordNone                     Keyword = iota + 1 // 'none'
	KeywordSelf                                        // 'self'
	KeywordUnsafeInline                                // 'unsafe-inline'
	KeywordUnsafeEval                                  // 'unsafe-eval'
	KeywordStrictDynamic                               // 'strict-dynamic'
	KeywordUnsafeHashes                                // 'unsafe-hashes'
	KeywordReportSample                                // 'report-sample'
	KeywordWasmUnsafeEval                              // 'wasm-unsafe-eval'
	KeywordUnsafeAllowRedirects                        // 'unsafe-allow-redirects': parsed, inert (navigate-to is gone)
	KeywordTrustedTypesEval                            // 'trusted-types-eval': parsed, inert (Trusted Types out of scope)
	KeywordReportSHA256                                // 'report-sha256': parsed, inert (csp-hash reports deferred)
	KeywordReportSHA384                                // 'report-sha384': parsed, inert
	KeywordReportSHA512                                // 'report-sha512': parsed, inert
	KeywordUnsafeWebTransportHashes                    // 'unsafe-webtransport-hashes': parsed, inert
)

// String returns the keyword with its quotes ("'self'"), or "" for zero.
func (k Keyword) String() string { panic("unimplemented") }

// SourceExpression is one parsed source expression. It is plain data; the
// zero value is ExprInvalid and matches nothing. Text fields are as
// written except where noted.
type SourceExpression struct {
	Kind ExprKind
	// Raw is the token as written.
	Raw string

	// Scheme is the scheme-part, lowercased, for ExprScheme and for an
	// ExprHost with an explicit scheme; "" otherwise.
	Scheme string
	// Host is the host-part of an ExprHost, lowercased, without a leading
	// "*." (HostWildcard says whether it had one). It is "*" for a host
	// part that is exactly "*" (as in "*:*" or "https://*"), and may end
	// in "." (trailing dots are kept and matched literally).
	Host string
	// HostWildcard is true for a "*." prefix: subdomains match, the bare
	// domain does not.
	HostWildcard bool
	// HasPort is true when a port-part was written. PortWildcard is true
	// for ":*"; otherwise Port is the decimal value, 0 to 65535 (a larger
	// value makes the expression invalid).
	HasPort      bool
	PortWildcard bool
	Port         int
	// Path is the path-part as written (percent-encoded), or "". It is
	// compared segment by segment after percent-decoding, and only when
	// the redirect count is 0.
	Path string

	// Keyword is set for ExprKeyword.
	Keyword Keyword

	// Nonce is the base64-value of an ExprNonce, compared byte for byte
	// (nonces are not decoded).
	Nonce string

	// HashAlgorithm is web/sri's sri.SHA256, sri.SHA384 or sri.SHA512 for
	// an ExprHash (the algorithm is matched case-insensitively).
	HashAlgorithm string
	// HashValue is the base64-value of an ExprHash as written. For inline
	// matching it is compared with '-' read as '+' and '_' as '/' (base64url
	// to base64), and padding significant, as the spec says; for integrity
	// metadata it is compared exactly.
	HashValue string
}

// ParseSourceExpression parses one token of a source list. It returns false
// and an ExprInvalid expression with Raw set when the token matches no
// grammar. Hosts must be ASCII (punycode for IDNs). A host-source may not
// contain ';' or ','; a "?" or "#" ends the path and the rest is ignored
// (as in Chrome; the caller of ParseSourceList gets a WarnSourceQuery).
func ParseSourceExpression(token string) (SourceExpression, bool) { panic("unimplemented") }

// MatchesURL implements "does url match expression in origin with redirect
// count": "*", scheme-part matching with secure upgrades (http: matches
// https, ws: matches wss/http/https, wss: matches https), host-part
// matching (domains case-insensitively; "*." for subdomains), port-part
// matching (default ports), path-part matching (skipped when redirectCount
// is above 0), and 'self' (same origin with self, or the same host with an
// upgrade from http to https or ws to wss on the same or default port;
// never for blob: URLs). Other kinds never match a URL. A nil URL or a nil
// self matches nothing that needs them.
//
// IP-address hosts match only an expression whose host is the same literal
// address, never a wildcard (DESIGN.md, open question 6).
func (e SourceExpression) MatchesURL(u *url.URL, self Origin, redirectCount int) bool {
	panic("unimplemented")
}

// String returns Raw.
func (e SourceExpression) String() string { return e.Raw }

// SourceList is a parsed source list. It is immutable and safe for
// concurrent use. The zero SourceList is the empty list, which matches no
// URL, nonce, hash or element (the spec treats an empty value like
// 'none').
type SourceList struct {
	exprs       []SourceExpression // valid expressions only, in order
	keywords    uint16             // bit k set when Keyword k is present
	nonceOrHash bool               // a nonce-source or hash-source is present
	onlyNone    bool               // the list is exactly « 'none' »
}

// ParseSourceList parses the value tokens of a directive. Invalid tokens
// are dropped with a WarnInvalidSource warning; 'none' beside other
// expressions gets WarnNoneWithOthers. Dropping invalid tokens never
// changes a result: they match nothing and do not count as nonces or
// hashes. tokens is not retained. opt may be nil; only its OnWarning and
// Limits.MaxTokenBytes are used here.
func ParseSourceList(tokens []string, opt *Options) SourceList { panic("unimplemented") }

// Expressions returns a copy of the valid expressions in order.
func (l SourceList) Expressions() []SourceExpression { panic("unimplemented") }

// Len returns the number of valid expressions.
func (l SourceList) Len() int { return len(l.exprs) }

// Has reports whether the list contains keyword k.
func (l SourceList) Has(k Keyword) bool { panic("unimplemented") }

// MatchesURL implements "does url match source list in origin with
// redirect count": false for an empty list and for « 'none' », otherwise
// true if any expression matches (see [SourceExpression.MatchesURL]).
func (l SourceList) MatchesURL(u *url.URL, self Origin, redirectCount int) bool {
	panic("unimplemented")
}

// MatchesNonce implements "does nonce match source list": a non-empty nonce
// identical to some nonce-source's value.
func (l SourceList) MatchesNonce(nonce string) bool { panic("unimplemented") }

// MatchesIntegrity implements "does integrity metadata match source list":
// the list has hash-sources, the integrity metadata parsed with web/sri's
// sri.Parse is non-empty, and every parsed entry has a hash-source with the
// same algorithm and an identical base64 value. A mismatching body is
// caught later by SRI itself.
func (l SourceList) MatchesIntegrity(integrity string) bool { panic("unimplemented") }

// AllowsAllInline implements "does a source list allow all inline behavior
// for type": 'unsafe-inline' is present, no nonce-source or hash-source is,
// and, for script, script attribute and navigation, 'strict-dynamic' is not.
// It returns false for the zero InlineType.
func (l SourceList) AllowsAllInline(t InlineType) bool { panic("unimplemented") }

// MatchesElement implements "does element match source list for type and
// source": all inline allowed; or, for script and style, a nonceable
// element ([IsNonceable]) whose nonce slot equals a nonce-source; or, for
// script and style (and for attributes and navigation when 'unsafe-hashes'
// is present), a hash-source whose digest of source matches, computed with
// web/sri's sri.Sum over source with lone surrogates replaced by U+FFFD
// (source may be UTF-8 or WTF-8); or, for script, 'strict-dynamic' with an
// element that is not parser-inserted. el may be nil only for
// InlineNavigation. It returns false for the zero InlineType.
func (l SourceList) MatchesElement(el Element, t InlineType, source string) bool {
	panic("unimplemented")
}
