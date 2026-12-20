package csp

import (
	"time"

	"git.radon.win/radon/radgo/radlib/net/url"
)

// ResourceKind is the kind of a violation's resource.
type ResourceKind uint8

// Resource kinds. The zero value, ResourceURL, uses Violation.ResourceURL.
const (
	ResourceURL                ResourceKind = iota // a fetched URL
	ResourceInline                                 // "inline": inline script, style, attribute, javascript: URL, <base>
	ResourceEval                                   // "eval": eval, Function, string timers
	ResourceWasmEval                               // "wasm-eval": WebAssembly compilation
	ResourceTrustedTypesPolicy                     // "trusted-types-policy": reserved for Trusted Types
	ResourceTrustedTypesSink                       // "trusted-types-sink": reserved for Trusted Types
)

// Violation is the spec's violation object. csp fills the fields it knows
// (policy, directive, resource, element, sample); the [Reporter] fills the
// global's fields (URL, referrer, status, source location when unset).
// Field values are not modified after Report is called.
type Violation struct {
	// URL is the global object's URL (document or worker), or nil when
	// there is no global yet (frame-ancestors on a navigation response).
	URL *url.URL
	// Referrer is the document's referrer, or nil.
	Referrer *url.URL
	// Status is the HTTP status of the global's response, 0 if unknown.
	Status int

	// Resource and ResourceURL say what violated the policy.
	Resource    ResourceKind
	ResourceURL *url.URL // for ResourceURL: the request's original URL

	// Policy is the violated policy; Disposition is its disposition.
	Policy      *Policy
	Disposition Disposition
	// EffectiveDirective names the directive whose enforcement caused the
	// violation (the effective directive, not the fallback that was used:
	// "script-src-elem" even when only default-src exists).
	EffectiveDirective DirectiveName

	// Location is the script position, or nil.
	Location *SourceLocation
	// Element is the element at fault, or nil. HTML fires the event at it
	// only while it is connected to the violation's document.
	Element Element
	// Sample is the first SampleLength code points of the inline source or
	// eval string when the directive's list has 'report-sample', else "".
	// It is never set for URL resources.
	Sample string
}

// SampleLength is the number of code points kept in Violation.Sample.
const SampleLength = 40

// BlockedURI implements "obtain the blockedURI of a violation's resource":
// [StripURL] of ResourceURL, or "inline", "eval", "wasm-eval",
// "trusted-types-policy" or "trusted-types-sink".
func (v *Violation) BlockedURI() string { panic("unimplemented") }

// Body returns the CSPViolationReportBody for report-to and for the
// securitypolicyviolation event, with URLs stripped by [StripURL].
func (v *Violation) Body() ReportBody { panic("unimplemented") }

// DeprecatedJSON implements "obtain the deprecated serialization of
// violation": the application/csp-report body for report-uri,
// {"csp-report": {"document-uri": ..., "blocked-uri": ..., ...}}.
func (v *Violation) DeprecatedJSON() []byte { panic("unimplemented") }

// ReportBody is a CSPViolationReportBody. JSON field names are the IDL
// member names, which is what Chrome sends in application/reports+json.
// Nullable members are pointers or omitted.
type ReportBody struct {
	DocumentURL        string  `json:"documentURL"`
	Referrer           *string `json:"referrer"`
	BlockedURL         *string `json:"blockedURL"`
	EffectiveDirective string  `json:"effectiveDirective"`
	OriginalPolicy     string  `json:"originalPolicy"`
	SourceFile         *string `json:"sourceFile"`
	Sample             *string `json:"sample"`
	Disposition        string  `json:"disposition"` // "enforce" or "report"
	StatusCode         int     `json:"statusCode"`
	LineNumber         *int    `json:"lineNumber"`
	ColumnNumber       *int    `json:"columnNumber"`
}

// StripURL implements "strip URL for use in reports": the scheme alone for
// non-HTTP(S) URLs, otherwise the URL without fragment, username and
// password. A nil URL gives "".
func StripURL(u *url.URL) string { panic("unimplemented") }

// Report is one outgoing violation report, handed to [Sink.Deliver] after
// rate limiting.
type Report struct {
	// Violation is the source of the report.
	Violation *Violation
	// Group is the report-to endpoint name. When it is set the report goes
	// to the Reporting API ("generate and queue a report" with type
	// "csp-violation" and Violation.Body()) and URIs is nil.
	Group string
	// URIs are the report-uri endpoints resolved against Violation.URL,
	// invalid ones skipped; set only when the policy has no report-to.
	// Each gets one POST of Violation.DeprecatedJSON() with Content-Type
	// application/csp-report, destination report, credentials same-origin,
	// keepalive and redirect mode error.
	URIs []*url.URL
}

// Sink delivers what CSP produces for one global. Its methods may be
// called from any goroutine, must not block, and must bound their own
// queues.
type Sink interface {
	// Event queues a task to fire securitypolicyviolation for v (at the
	// element if connected, else at the document or worker global). It is
	// called for every violation, without rate limiting, because pages
	// observe the count.
	Event(v *Violation)
	// Deliver sends a report. It is called only for violations of policies
	// with report-to or report-uri, after deduplication and rate limiting
	// ([ReportLimits]).
	Deliver(r *Report)
}

// ReportLimits rate-limits outgoing reports per global. Events are not
// limited. Each zero field means its default.
type ReportLimits struct {
	// Burst and PerMinute form a token bucket: Burst reports at once, then
	// PerMinute per minute. Zero means DefaultReportBurst and
	// DefaultReportsPerMinute.
	Burst     int
	PerMinute int
	// MaxTotal bounds the reports of one global over its lifetime. Zero
	// means DefaultMaxReports.
	MaxTotal int
	// Dedup is the number of recent report fingerprints kept; a report
	// whose fingerprint (policy, effective directive, blocked URI, source
	// location, sample, disposition) was seen is not sent again. Zero means
	// DefaultReportDedup.
	Dedup int
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
}

// Default report limits.
const (
	DefaultReportBurst      = 20
	DefaultReportsPerMinute = 60
	DefaultMaxReports       = 500
	DefaultReportDedup      = 256
)

// ReportStats counts a global's violations and reports, for devtools and
// tests.
type ReportStats struct {
	Violations int // violations reported to the Global
	Delivered  int // reports passed to Sink.Deliver
	Duplicates int // reports suppressed as duplicates
	Limited    int // reports suppressed by the bucket or MaxTotal
}
