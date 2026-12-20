package csp

import (
	"git.radon.win/radon/radlib-go/v2/net/url"
)

// Verdict is the result of a check.
type Verdict uint8

// Verdicts. The zero value is Blocked, so an unset or unchecked result
// fails closed.
const (
	Blocked Verdict = iota
	Allowed
)

// String returns "Blocked" or "Allowed".
func (v Verdict) String() string {
	if v == Allowed {
		return "Allowed"
	}
	return "Blocked"
}

// ParserMetadata is a request's or element's parser metadata. Its values
// match web/fetch's ParserMetadata.
type ParserMetadata uint8

// Parser metadata values. The zero value is the Fetch default "" (neither),
// which 'strict-dynamic' treats like not-parser-inserted, as the spec
// does.
const (
	ParserNone        ParserMetadata = iota // ""
	ParserInserted                          // "parser-inserted"
	ParserNotInserted                       // "not-parser-inserted"
)

// SourceLocation is the script position that caused a violation, for the
// sourceFile, lineNumber and columnNumber report fields. URL must be the
// script's URL before redirects; Line and Column are 1-based.
type SourceLocation struct {
	URL    *url.URL
	Line   int
	Column int
}

// Request is the part of a Fetch request that CSP reads. The fetch glue
// fills it from a web/fetch Request (DESIGN.md, "Plugging into web/fetch"):
// URL from Request.URL, OriginalURL from URLList[0], RedirectCount from
// len(URLList)-1, and the rest from Request.Destination, Initiator,
// Integrity and the RequestCSP fields. A Request is read, not retained.
//
// A nil URL fails every check that needs it (Blocked).
type Request struct {
	// URL is the request's current URL (the last of its URL list).
	URL *url.URL
	// OriginalURL is the request's URL (the first of its URL list). It is
	// the violation's resource, so reports never reveal redirect targets.
	// Nil means URL.
	OriginalURL *url.URL
	// RedirectCount is the request's redirect count. Above 0, path parts
	// of source expressions are ignored.
	RedirectCount int
	// Destination selects the effective directive.
	Destination Destination
	// Initiator is read for prefetch and prerender.
	Initiator Initiator
	// Nonce is the cryptographic nonce metadata (the element's nonce slot).
	Nonce string
	// Integrity is the integrity metadata, for hash-source matching.
	Integrity string
	// Parser is the parser metadata, for 'strict-dynamic'.
	Parser ParserMetadata
	// Location is the script position that started the request, captured
	// on the script's goroutine when the request was made, or nil.
	Location *SourceLocation
}

// Response is the part of a Fetch response that CSP reads in the
// post-request checks. Fields are added, never changed, when csp-hash
// reports need the body.
type Response struct {
	// URL is the response's URL (the final URL, which a service worker may
	// have chosen). Nil blocks.
	URL *url.URL
}

// InlineType is the type of an inline check.
type InlineType uint8

// Inline check types. The zero value is invalid and every check given it
// returns Blocked.
const (
	InlineScript          InlineType = iota + 1 // "script": an inline <script> block
	InlineScriptAttribute                       // "script attribute": an event handler content attribute
	InlineStyle                                 // "style": a <style> block
	InlineStyleAttribute                        // "style attribute": a style content attribute
	InlineNavigation                            // "navigation": a javascript: URL navigation (no element)
)

// String returns the spec's type string ("script attribute"), or "".
func (t InlineType) String() string { panic("unimplemented") }

// Element is the view of a DOM element that inline checks need. web/dom
// elements implement it (DESIGN.md, open question 4); [HTMLElement] adapts
// a web/html node for tests and for documents without a DOM. Methods are
// called on the goroutine that runs the check.
type Element interface {
	// LocalName and Namespace identify the element ("script" in the HTML
	// namespace).
	LocalName() string
	Namespace() string
	// EachAttr calls fn for each content attribute in order until fn
	// returns false, with the same contract as web/css/selector.Element.
	EachAttr(fn func(namespace, name, value string) bool)
	// Nonce returns the element's [[CryptographicNonce]] slot and whether
	// the element has a nonce content attribute. After nonce hiding the
	// attribute is present with the value "" while the slot keeps the
	// nonce, so both are needed.
	Nonce() (slot string, hasAttr bool)
	// Parser returns ParserInserted for elements the HTML parser created,
	// for 'strict-dynamic'.
	Parser() ParserMetadata
	// DuplicateAttribute reports whether the tokenizer saw a
	// duplicate-attribute parse error for this element.
	DuplicateAttribute() bool
}

// IsNonceable implements "is element nonceable": the element has a nonce
// attribute; if it is a <script>, no attribute name or value contains
// "<script", "<style" or "<link" (ASCII case-insensitive); and it had no
// duplicate-attribute parse error. A nil element is not nonceable.
func IsNonceable(el Element) bool { panic("unimplemented") }

// NavigationType is the navigation type of navigation checks.
type NavigationType uint8

// Navigation types. The zero value is invalid and blocks.
const (
	NavigationOther          NavigationType = iota + 1 // "other"
	NavigationFormSubmission                           // "form-submission": form-action applies
)

// Reporter receives violations. *Global implements it. A nil Reporter
// drops violations; the verdict is the same either way. Report may be
// called from any goroutine (fetch hooks run on fetch goroutines) and must
// not block. The Violation is not modified after the call and may be kept.
type Reporter interface {
	Report(v *Violation)
}

// ShouldBlockRequest implements "should request be blocked by Content
// Security Policy?": for each enforced policy, "does request violate
// policy" runs every directive's pre-request check (fetch directives with
// their fallback lists, nonces, integrity metadata and 'strict-dynamic' for
// script-like destinations; the resource-hint rule for prefetch); a
// violation is reported to rep and blocks. Report-only policies are not
// consulted here; see [List.ReportRequestViolations].
//
// web/fetch calls it from its BeforeRequest hook for every hop, after
// upgrade-insecure-requests and mixed-content upgrades and before HSTS. r
// with a nil URL is Blocked.
func (l List) ShouldBlockRequest(r *Request, rep Reporter) Verdict { panic("unimplemented") }

// ReportRequestViolations implements "report Content Security Policy
// violations for request": the same checks for report-only policies, each
// violation reported to rep. It never blocks. Fetch runs it before the
// upgrades of main fetch, so reports see the URL as the page wrote it.
func (l List) ReportRequestViolations(r *Request, rep Reporter) { panic("unimplemented") }

// ShouldBlockResponse implements "should response to request be blocked
// by Content Security Policy?": every directive's post-request check for
// every policy, matching resp.URL with the request's redirect count (so a
// service worker cannot substitute a disallowed URL). Violations are
// reported to rep; enforced ones block. web/fetch calls it from its
// AfterResponse hook before the body is handed out.
func (l List) ShouldBlockResponse(r *Request, resp *Response, rep Reporter) Verdict {
	panic("unimplemented")
}

// ShouldBlockNavigationRequest implements "should navigation request of
// type be blocked by Content Security Policy?" against the source
// document's list l: form-action for NavigationFormSubmission (matching
// r.URL with r.RedirectCount), then, if still allowed and r.URL is a
// javascript: URL, the inline check of type navigation with the URL's
// serialization as source. Violations are reported to rep. The zero
// NavigationType is Blocked.
func (l List) ShouldBlockNavigationRequest(r *Request, t NavigationType, rep Reporter) Verdict {
	panic("unimplemented")
}

// NavigationResponse is the input of [ShouldBlockNavigationResponse].
type NavigationResponse struct {
	// Request is the navigation request; Type its navigation type.
	Request *Request
	Type    NavigationType
	// URL is the navigation response's URL. A local URL (about:, blob:,
	// data:) is never blocked by frame-ancestors.
	URL *url.URL
	// ResponseList is the list parsed from the navigation response, whose
	// frame-ancestors directives apply.
	ResponseList List
	// SourceList is the navigation request's policy container's list. No
	// CSP3 directive blocks in this "source" pass; it is run for
	// extensions.
	SourceList List
	// Ancestors are the origins of the container documents of the target
	// navigable, from the parent up to the top-level document. Nil or empty
	// means the target is a top-level navigable. An opaque ancestor
	// serializes as "null", which does not parse as a URL and so matches
	// no source, "*" included: under any frame-ancestors directive it
	// blocks.
	Ancestors []Origin
	// ResponseReporter receives violations of ResponseList's policies. No
	// document exists yet, so the caller builds it for the response URL
	// (DESIGN.md, "Reporting"). SourceReporter receives violations of
	// SourceList's policies. Either may be nil.
	ResponseReporter Reporter
	SourceReporter   Reporter
}

// ShouldBlockNavigationResponse implements "should navigation response to
// navigation request of type in target be blocked by Content Security
// Policy?": frame-ancestors of every policy in ResponseList is matched
// against each ancestor origin's serialization with redirect count 0 and
// the response list's self-origin. Enforced violations block.
func ShouldBlockNavigationResponse(n *NavigationResponse) Verdict { panic("unimplemented") }

// HasEnforcedFrameAncestors reports whether an enforced policy has a
// frame-ancestors directive, in which case HTML ignores X-Frame-Options.
func (l List) HasEnforcedFrameAncestors() bool { panic("unimplemented") }

// UpgradeInsecureRequests reports whether an enforced policy has the
// upgrade-insecure-requests directive. The caller copies it into web/fetch's
// PolicyContainer.UpgradeInsecure; fetch performs the upgrade. Report-only
// policies never upgrade.
func (l List) UpgradeInsecureRequests() bool { panic("unimplemented") }

// BlockAllMixedContent reports whether an enforced policy has the
// deprecated block-all-mixed-content directive (fetch's
// PolicyContainer.BlockAllMixedContent).
func (l List) BlockAllMixedContent() bool { panic("unimplemented") }

// Sandbox returns the CSP-derived sandboxing input: the allow-* tokens
// permitted by every enforced header policy that has a sandbox directive,
// and true if any has one. Each sandbox directive sets every flag its
// tokens do not allow, so combining policies intersects their allow sets.
// Meta and report-only policies never sandbox. HTML turns the result into
// its sandboxing flag set and unions it with the iframe's.
func (l List) Sandbox() (allow SandboxAllow, sandboxed bool) { panic("unimplemented") }

// AllowsWorker implements the sandbox directive's initialization for a
// worker global: Blocked when an enforced policy's sandbox lacks
// allow-scripts or allow-same-origin, Allowed otherwise. HTML calls it in
// "run a worker" through "run global object CSP initialization".
func (l List) AllowsWorker() Verdict { panic("unimplemented") }

// ShouldBlockInline implements "should element's inline type behavior be
// blocked by Content Security Policy?" for l, reporting to rep. Most
// callers use [Global.ShouldBlockInline], which passes the global's list
// and itself. source is the script or style text, or the attribute value.
// For InlineNavigation use [List.ShouldBlockNavigationRequest].
func (l List) ShouldBlockInline(el Element, t InlineType, source string, rep Reporter) Verdict {
	panic("unimplemented")
}

// IsBaseAllowed implements "is base allowed for document?": base must
// match every base-uri directive (redirect count 0, the list's
// self-origin). Violations have resource "inline" and are reported to rep.
func (l List) IsBaseAllowed(base *url.URL, rep Reporter) Verdict { panic("unimplemented") }
