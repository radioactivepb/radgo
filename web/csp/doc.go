// Package csp implements Content Security Policy Level 3
// (https://w3c.github.io/webappsec-csp/, editor's draft of December 2026)
// for the niton browser: parsing the Content-Security-Policy and
// Content-Security-Policy-Report-Only headers and <meta> policies, source
// lists and their matching algorithms, the fetch directives with their
// fallback lists, the document and navigation directives (base-uri,
// sandbox, form-action, frame-ancestors), upgrade-insecure-requests, and
// violation reports with rate limiting.
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch; function bodies panic or return an error until built, so do not use it in applications.
//
// STATUS: API SKETCH. Bodies panic with "unimplemented" (field getters,
// the String methods, WithReporter and ReporterFrom work); DESIGN.md in
// this directory is the specification of intent and the review target.
//
// # Model
//
// A [Policy] is one parsed serialized policy with a [Disposition] (enforce
// or report) and a [Source] (header or meta). A [List] is the spec's "CSP
// list": the policies of one policy container plus the self-origin that
// 'self' is matched against. Both are immutable once built and safe for
// concurrent use; [List.With] returns a new list.
//
// The checks are named after the spec's algorithms. Checks the spec runs
// against a request's policy container are [List] methods, called by
// web/fetch through its hooks ([List.ShouldBlockRequest],
// [List.ShouldBlockResponse]) and by navigation
// ([List.ShouldBlockNavigationRequest], [ShouldBlockNavigationResponse]).
// Checks the spec runs against a global object's CSP list are also on
// [Global], which holds the live list of a document or worker and reports
// its violations: inline script and style ([Global.ShouldBlockInline]),
// <base> ([Global.IsBaseAllowed]), and the JavaScript and WebAssembly
// compilation hooks ([Global.EnsureCanCompileStrings],
// [Global.EnsureCanCompileWasm]).
//
// Every check returns a [Verdict]. The zero Verdict is [Blocked], so a
// check that was never run, or a caller that ignores a case, fails closed.
//
// # Parsing never fails
//
// As in the spec, parsing never returns an error: unknown directives and
// invalid source expressions are ignored and reported through
// [Options.OnWarning]. Input over a [Limits] bound does not drop the
// policy (that would fail open); an enforced policy over a limit becomes a
// deny-all policy ([Policy.DenyAll]) that blocks every check, and a
// report-only policy over a limit is dropped with a warning.
//
//	list := csp.ParseResponse(resp.Header, selfOrigin, nil)
//	if list.ShouldBlockRequest(&csp.Request{URL: u, Destination: csp.DestImage}, global) == csp.Blocked {
//		// network error
//	}
//
// # Status
//
// Experimental: API sketch only. Not implemented: Trusted Types (the
// require-trusted-types-for and trusted-types directives are recognised
// and inert; see DESIGN.md for the hook), 'report-sha256' and friends
// (csp-hash reports), the webrtc directive, 'unsafe-webtransport-hashes',
// embedded enforcement (the iframe csp attribute), nonce hiding (a web/dom
// step that uses [List.HasHeaderPolicy]), CSSOM 'unsafe-eval' gating, and
// delivery of reports (the caller's [Sink]).
package csp
