package csp

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"git.radon.win/radon/radlib-go/v2/net/url"
)

// Errors returned by the compilation checks. The JavaScript engine throws
// EvalError for ErrEvalBlocked and WebAssembly.CompileError for
// ErrWasmBlocked; the violation has already been reported.
var (
	ErrEvalBlocked = errors.New("csp: string compilation blocked by Content Security Policy")
	ErrWasmBlocked = errors.New("csp: WebAssembly compilation blocked by Content Security Policy")
)

// CompilationType is the compilationType of
// EnsureCSPDoesNotBlockStringCompilation. It only matters to Trusted
// Types, which is out of scope; CSP's own check is the same for all three.
type CompilationType uint8

// Compilation types. The zero value is CompileEval.
const (
	CompileEval     CompilationType = iota // direct or indirect eval
	CompileFunction                        // Function, AsyncFunction, GeneratorFunction constructors
	CompileTimer                           // setTimeout or setInterval with a string handler
)

// EnsureCanCompileStrings implements EnsureCSPDoesNotBlockStringCompilation
// without the Trusted Types steps: for each policy, the script-src
// directive, else default-src, must contain 'unsafe-eval'; otherwise a
// violation with resource "eval" and effective directive script-src is
// reported to rep (with a sample of code if 'report-sample' is present),
// and an enforced one makes the result ErrEvalBlocked. code is the source
// text to be compiled (for Function, the assembled source). It returns nil
// when compilation may proceed.
func (l List) EnsureCanCompileStrings(kind CompilationType, code string, rep Reporter) error {
	panic("unimplemented")
}

// EnsureCanCompileWasm implements EnsureCSPDoesNotBlockWasmByteCompilation:
// script-src, else default-src, must contain 'unsafe-eval' or
// 'wasm-unsafe-eval'; otherwise a violation with resource "wasm-eval" is
// reported to rep and an enforced one returns ErrWasmBlocked.
func (l List) EnsureCanCompileWasm(rep Reporter) error { panic("unimplemented") }

// Global is the CSP state of one global object (a Document, a worker or a
// worklet global): its live CSP list and the environment its violations
// are reported in. It implements [Reporter].
//
// A Global is safe for concurrent use. The list is held as an atomically
// replaced snapshot: [Global.AddPolicy] (the HTML parser goroutine) never
// changes a list another goroutine is reading, and a request keeps the
// snapshot it was given. The zero Global is not usable; use [NewGlobal].
type Global struct {
	list   atomic.Pointer[List]
	docURL *url.URL
	opt    GlobalOptions

	mu    sync.Mutex // guards the limiter state and stats
	stats ReportStats
}

// GlobalOptions configures a Global. The zero value and nil mean the
// defaults below.
type GlobalOptions struct {
	// Referrer is the document's referrer, or nil (workers, no referrer).
	Referrer *url.URL
	// Status is the HTTP status of the response the global was created
	// from. Zero means unknown and is reported as 0.
	Status int
	// Sink receives events and reports. Nil drops both; checks still block.
	Sink Sink
	// Reports rate-limits Sink.Deliver.
	Reports ReportLimits
	// Location, if set, returns the currently executing script position.
	// It is called on the goroutine that runs a check (the event loop's,
	// for inline and compilation checks) when a violation has no
	// Location. Nil means no source positions.
	Location func() (SourceLocation, bool)
	// Parse configures [Global.AddMetaPolicy]. Its Limits.MaxPolicies also
	// bounds the list as policies are added.
	Parse Options
}

// NewGlobal returns the CSP state for a global with the given list and
// URL. docURL is the violation url (the document's or worker's URL) and is
// retained; it must not be modified. A nil docURL panics. opt is copied;
// nil means the defaults.
func NewGlobal(list List, docURL *url.URL, opt *GlobalOptions) *Global { panic("unimplemented") }

// List returns the current list snapshot. Fetch glue copies it into the
// policy container of requests the global makes.
func (g *Global) List() List { return *g.list.Load() }

// AddPolicy appends a policy to the live list, as HTML's "enforce the
// policy" does for <meta>. Lists already handed out are not changed. Past
// the MaxPolicies bound the policy is replaced by a deny-all one (Limits).
// A nil policy panics.
func (g *Global) AddPolicy(p *Policy) { panic("unimplemented") }

// AddMetaPolicy parses content with [ParseMeta] using the global's parse
// options and appends the result if its directive set is not empty.
func (g *Global) AddMetaPolicy(content string) { panic("unimplemented") }

// Report implements [Reporter]: it fills the global's fields that v leaves
// unset (URL, Referrer, Status, Location), counts the violation, calls
// Sink.Event, and, for a policy with report-to or report-uri, builds a
// [Report] and passes it to Sink.Deliver if deduplication and the rate
// limit allow. It never calls the Sink while holding its lock.
func (g *Global) Report(v *Violation) { panic("unimplemented") }

// Stats returns the counters so far.
func (g *Global) Stats() ReportStats { panic("unimplemented") }

// ShouldBlockInline runs [List.ShouldBlockInline] on the current list,
// reporting to g. HTML calls it from "prepare the script element" (type
// InlineScript, the child text), "update a style block" (InlineStyle), when
// compiling an event handler content attribute (InlineScriptAttribute, the
// attribute value) and when applying a style attribute
// (InlineStyleAttribute).
func (g *Global) ShouldBlockInline(el Element, t InlineType, source string) Verdict {
	panic("unimplemented")
}

// IsBaseAllowed runs [List.IsBaseAllowed] on the current list, reporting
// to g. HTML calls it from "set the frozen base URL".
func (g *Global) IsBaseAllowed(base *url.URL) Verdict { panic("unimplemented") }

// EnsureCanCompileStrings runs [List.EnsureCanCompileStrings] on the
// current list, reporting to g. It is the CSP half of the JavaScript
// engine's HostEnsureCanCompileStrings hook and of HTML's string timers;
// it runs on the event loop's goroutine.
func (g *Global) EnsureCanCompileStrings(kind CompilationType, code string) error {
	panic("unimplemented")
}

// EnsureCanCompileWasm runs [List.EnsureCanCompileWasm] on the current
// list, reporting to g: the CSP half of HostEnsureCanCompileWasmBytes.
func (g *Global) EnsureCanCompileWasm() error { panic("unimplemented") }

type reporterKey struct{}

// WithReporter returns a copy of ctx that carries rep, the reporter of the
// global that starts a fetch. The web/fetch hooks receive the context of
// Fetcher.Fetch, so the loader attaches its document's *Global here and the
// fetch glue reads it back with [ReporterFrom]; web/fetch needs no field
// for it.
func WithReporter(ctx context.Context, rep Reporter) context.Context {
	return context.WithValue(ctx, reporterKey{}, rep)
}

// ReporterFrom returns the reporter stored by [WithReporter], or nil.
func ReporterFrom(ctx context.Context) Reporter {
	rep, _ := ctx.Value(reporterKey{}).(Reporter)
	return rep
}
