package csp

import (
	"net/http"
)

// Disposition says whether a policy is enforced or only reported.
type Disposition uint8

// Dispositions. The zero value is Enforce, so a Policy built without a
// disposition blocks rather than only reports.
const (
	Enforce    Disposition = iota // "enforce": violations block and are reported
	ReportOnly                    // "report": violations are reported only (Content-Security-Policy-Report-Only)
)

// String returns "enforce" or "report", the values of the violation
// report's disposition field.
func (d Disposition) String() string {
	if d == ReportOnly {
		return "report"
	}
	return "enforce"
}

// Source says how a policy was delivered.
type Source uint8

// Policy sources. The zero value is SourceHeader. A header policy honours
// frame-ancestors, sandbox and report-uri, which [ParseMeta] strips, so the
// zero value never loses a restriction.
const (
	SourceHeader Source = iota // an HTTP response header
	SourceMeta                 // a <meta http-equiv="Content-Security-Policy"> element
)

// Origin is the origin CSP compares URLs against: the CSP list's
// self-origin for 'self' and schemeless host sources, and the ancestor
// origins for frame-ancestors.
//
// Its method set is a subset of web/origin.Origin's (branch
// sketch/fetch-origin), so an origin.Origin value is passed as is: Scheme
// and Host are "" for opaque and invalid origins, Host is the serialized
// host ("[::1]" for IPv6), and Port is -1 for the scheme's default port.
// The interface exists only because web/origin is not on main yet; once it
// is, the implementation switches to origin.Origin (DESIGN.md, open
// question 1).
//
// A nil Origin, an opaque one and one with an empty scheme match nothing:
// 'self' and schemeless host sources then fail closed.
type Origin interface {
	IsOpaque() bool
	Scheme() string
	Host() string
	Port() int
}

// Policy is one parsed policy: an ordered set of directives with a
// disposition and a source. A Policy is immutable after parsing and safe
// for concurrent use; share the pointer freely. Obtain one from
// [ParsePolicy], [ParsePolicyList], [ParseMeta] or [ParseResponse]; the
// zero Policy is not usable.
type Policy struct {
	disposition Disposition
	source      Source
	directives  []Directive          // in header order, duplicates dropped
	index       [numDirectives]int16 // position+1 of each known directive in directives, 0 if absent
	raw         string               // the serialized input, for devtools
	denyAll     bool                 // a limit was exceeded; every check blocks
}

// Disposition returns the policy's disposition.
func (p *Policy) Disposition() Disposition { return p.disposition }

// Source returns how the policy was delivered.
func (p *Policy) Source() Source { return p.source }

// Directives returns a copy of the policy's directive set, in order.
// Unknown directives are included with [DirectiveUnknown] as their name.
func (p *Policy) Directives() []Directive { panic("unimplemented") }

// Directive returns the directive with the given name and true, or the
// zero Directive and false if the policy has none. It cannot look up
// unknown directives; use [Policy.Directives] for those.
func (p *Policy) Directive(name DirectiveName) (Directive, bool) { panic("unimplemented") }

// Has reports whether the policy contains the directive.
func (p *Policy) Has(name DirectiveName) bool { panic("unimplemented") }

// IsEmpty reports whether the directive set is empty, which is what
// parsing an unparseable policy yields. [ParseResponse] and
// [ParsePolicyList] drop empty policies; [ParsePolicy] returns them.
func (p *Policy) IsEmpty() bool { panic("unimplemented") }

// DenyAll reports whether the policy is a deny-all policy: parsing went
// over a [Limits] bound, so every pre-request, post-request, inline,
// navigation, base-uri and compilation check of this policy blocks
// (or, for ReportOnly, reports), frame-ancestors behaves as 'none' and sandbox
// as an empty token list. Its directive set is empty.
func (p *Policy) DenyAll() bool { return p.denyAll }

// ReportTo returns the report-to endpoint name and true, or "" and false
// when the policy has no valid report-to directive (the value must be one
// token).
func (p *Policy) ReportTo() (string, bool) { panic("unimplemented") }

// ReportURIs returns the raw report-uri tokens, unresolved, or nil. They are
// resolved against the violation's URL when a report is made, and ignored
// when report-to is present.
func (p *Policy) ReportURIs() []string { panic("unimplemented") }

// String returns the serialization of the policy as the spec defines it
// for the original-policy field of reports: each directive's name and
// value tokens joined by U+0020, directives joined by "; ". It is not the
// raw header text. A deny-all policy serializes as the first
// [MaxReportedPolicyBytes] bytes of its raw input.
func (p *Policy) String() string { panic("unimplemented") }

// MaxReportedPolicyBytes bounds the original-policy text of a deny-all
// policy in reports.
const MaxReportedPolicyBytes = 1024

// List is a CSP list: the policies of one policy container and the
// self-origin used for 'self'. It is a small immutable value, safe to copy
// and to use from any goroutine; the policies it holds are shared, not
// copied.
//
// The zero List has no policies and a nil self-origin. With no policies
// every check is [Allowed], which is the spec's meaning of "no CSP", not a
// failure: callers that cannot find a list must not substitute the zero
// List but fail the request (DESIGN.md, "Fail closed").
type List struct {
	policies []*Policy
	self     Origin
}

// NewList returns a list of the given policies with self as its
// self-origin. It retains the policy pointers. A nil policy is a
// programmer error and panics.
func NewList(self Origin, policies ...*Policy) List { panic("unimplemented") }

// With returns a new list with policies appended, as the HTML <meta>
// processing does ("enforce the policy"). l is not modified. A nil policy
// panics. Appending can only add restrictions, so a list snapshot taken
// before With is never more permissive than one taken after.
func (l List) With(policies ...*Policy) List { panic("unimplemented") }

// Self returns the list's self-origin, or nil.
func (l List) Self() Origin { return l.self }

// Policies returns a copy of the list's policies in order.
func (l List) Policies() []*Policy { panic("unimplemented") }

// Len returns the number of policies.
func (l List) Len() int { return len(l.policies) }

// HasHeaderPolicy reports whether the list "contains a header-delivered
// Content Security Policy" (any disposition). HTML uses it for nonce
// hiding: when it is true, a connected element's nonce content attribute
// is set to "" after the internal nonce slot is filled.
func (l List) HasHeaderPolicy() bool { panic("unimplemented") }

// ParsePolicy implements "parse a serialized CSP" for one policy. The
// input is the serialized policy as a Go string holding the header bytes;
// a token with a byte at or above 0x80 is not ASCII and is skipped, which is
// what isomorphic decoding followed by the spec's ASCII test gives. It
// strictly splits on ';', lowercases directive names, ignores duplicates
// (with a warning) and splits values on ASCII whitespace (TAB, LF, FF, CR,
// SPACE; not VT or NBSP).
//
// It always returns a non-nil policy, possibly with an empty directive
// set. It does not apply the <meta> restrictions; use [ParseMeta] for meta
// content. opt may be nil.
func ParsePolicy(serialized string, src Source, d Disposition, opt *Options) *Policy {
	panic("unimplemented")
}

// ParsePolicyList parses one header field value that may hold several
// policies separated by commas (the header's 1#serialized-policy grammar).
// Policies with an empty directive set are dropped. Over-limit input is
// handled as described in [Limits]. opt may be nil.
func ParsePolicyList(value string, src Source, d Disposition, opt *Options) []*Policy {
	panic("unimplemented")
}

// ParseResponse implements "parse a response's Content Security Policies":
// every Content-Security-Policy value of h as enforced policies, then every
// Content-Security-Policy-Report-Only value as report-only policies, all
// with source header, in header order. self is the self-origin of the
// result, normally the origin of the response URL (web/origin's
// Resolver.FromURL). h is read, not retained. opt may be nil.
//
// The total header bytes, the policy count and each policy are bounded by
// opt.Limits; see [Limits] for what happens above a bound.
func ParseResponse(h http.Header, self Origin, opt *Options) List { panic("unimplemented") }

// ParseMeta parses the content attribute of a <meta
// http-equiv="Content-Security-Policy"> element: one serialized policy with
// source meta and disposition enforce, with the report-uri,
// frame-ancestors and sandbox directives removed (each with a
// [WarnIgnoredInMeta] warning). The caller (HTML) checks that the element
// is a child of <head> and that content is present, and appends the result
// with [Global.AddPolicy]. Commas are not policy separators here; a token
// containing one is an invalid source expression. opt may be nil.
func ParseMeta(content string, opt *Options) *Policy { panic("unimplemented") }

// Options configures parsing. The zero value, and a nil *Options, mean the
// default limits and no warning callback.
type Options struct {
	// Limits bounds untrusted input. Zero fields mean the defaults.
	Limits Limits
	// OnWarning, if set, receives one call per ignored or questionable
	// construct, for the devtools console. It is called synchronously on
	// the parsing goroutine and must not retain the policy being parsed.
	OnWarning func(Warning)
}

// Limits bounds the size of policies parsed from untrusted input. Each zero
// field means its default. Real policies are far below the defaults; the
// largest seen in the wild are a few kilobytes with a few hundred sources.
//
// Going over a bound never drops an enforced policy, because a dropped
// policy enforces nothing. Instead:
//
//   - an enforced policy over MaxPolicyBytes, MaxDirectives, MaxSources or
//     MaxTokenBytes becomes a deny-all policy ([Policy.DenyAll]);
//   - enforced policies beyond MaxPolicies, or beyond MaxHeaderBytes in
//     total, are replaced by one deny-all policy;
//   - report-only policies over any bound are dropped.
//
// Each case raises a [WarnTooLarge] warning.
type Limits struct {
	// MaxHeaderBytes bounds all CSP header values of one response
	// together. Zero means DefaultMaxHeaderBytes.
	MaxHeaderBytes int
	// MaxPolicyBytes bounds one serialized policy. Zero means
	// DefaultMaxPolicyBytes.
	MaxPolicyBytes int
	// MaxPolicies bounds the policies of one list, counting both
	// dispositions and meta policies added later. Zero means
	// DefaultMaxPolicies.
	MaxPolicies int
	// MaxDirectives bounds the directives of one policy, counting unknown
	// and duplicate ones. Zero means DefaultMaxDirectives.
	MaxDirectives int
	// MaxSources bounds the value tokens of one directive. Zero means
	// DefaultMaxSources.
	MaxSources int
	// MaxTokenBytes bounds one value token (a URL, a nonce, a hash). Zero
	// means DefaultMaxTokenBytes.
	MaxTokenBytes int
}

// Default limits.
const (
	DefaultMaxHeaderBytes = 256 << 10 // the same as web/fetch's MaxHeaderBytes default
	DefaultMaxPolicyBytes = 64 << 10
	DefaultMaxPolicies    = 32
	DefaultMaxDirectives  = 64
	DefaultMaxSources     = 512
	DefaultMaxTokenBytes  = 2048
)

// Warning is a parse diagnostic for the console. Warnings never change a
// check's result beyond what the spec says.
type Warning struct {
	Kind WarningKind
	// Directive is the directive name as written (lowercased), or "".
	Directive string
	// Token is the offending value token or directive text, truncated to
	// 256 bytes, or "".
	Token string
}

// String returns a one-line English message.
func (w Warning) String() string { panic("unimplemented") }

// WarningKind classifies a [Warning].
type WarningKind uint8

// Warning kinds.
const (
	WarnUnknownDirective    WarningKind = iota // not a CSP3 directive (includes removed ones: navigate-to, prefetch-src, plugin-types)
	WarnDuplicateDirective                     // a second directive with the same name; ignored
	WarnNonASCII                               // a directive with a non-ASCII byte; ignored
	WarnInvalidSource                          // a token that matches no source-expression grammar; ignored
	WarnSourceQuery                            // a host-source with "?" or "#"; the rest of the token is ignored, as in Chrome
	WarnNoneWithOthers                         // 'none' beside other sources has no effect
	WarnIgnoredInMeta                          // report-uri, frame-ancestors or sandbox in <meta>; removed
	WarnIgnoredInReportOnly                    // sandbox or upgrade-insecure-requests in a report-only policy; inert
	WarnDeprecated                             // report-uri without report-to, block-all-mixed-content
	WarnInvalidValue                           // a directive value of the wrong shape (report-to with two tokens, a value on upgrade-insecure-requests)
	WarnNotSupported                           // recognised but not implemented here (trusted types, webrtc, report-sha*)
	WarnTooLarge                               // a Limits bound was exceeded; see Limits
)
