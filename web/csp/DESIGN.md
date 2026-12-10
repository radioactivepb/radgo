# web/csp design (API sketch, 2026-12-08 9:30 PM CST)

Status: sketch for independent review. The Go files in this directory hold
the documented API; bodies panic with "unimplemented". The package was
paused on 2026-12-08 (PLAN.md "Round 4: web platform"); this is a fresh
design, not a pick-up of any earlier draft.

Spec: Content Security Policy Level 3, editor's draft
(https://w3c.github.io/webappsec-csp/, `index.bs` from w3c/webappsec-csp
main, fetched 2026-12-08). Also: Upgrade Insecure Requests
(https://w3c.github.io/webappsec-upgrade-insecure-requests/), HTML
(`http-equiv` CSP, sandboxing, nonce attributes), Fetch (main fetch steps
that call CSP), SRI.

## 1. Goals and non-goals

Goal: the CSP engine niton uses for documents and workers. It parses
policies, answers every CSP3 check the platform calls, and produces
violation reports. It decides; it does not fetch, fire events or send
reports (the caller's `Sink` does).

Stage 1 ("start simpler": static HTML, CSS and images, no JS yet) needs,
and this sketch implements:

- Header and `<meta>` delivery, enforce and report-only, serialized policy
  lists.
- Source lists: schemes, hosts with `*.` wildcards, ports with `*`, paths,
  `*`, `'self'`, `'none'`, nonces, hashes, `'strict-dynamic'`,
  `'unsafe-inline'`, `'unsafe-eval'`, `'wasm-unsafe-eval'`,
  `'unsafe-hashes'`, `'report-sample'`.
- All fetch directives with the fallback lists; `base-uri`, `sandbox`,
  `form-action`, `frame-ancestors`, `upgrade-insecure-requests`,
  `report-uri`, `report-to` (and the deprecated `block-all-mixed-content`
  as a flag).
- The Fetch hooks (request and response blocking), the HTML hooks (inline
  script and style, event-handler and style attributes, `javascript:`
  navigation, `<base>`, form submission, frame-ancestors, sandbox, worker
  initialization), and the JS hooks (string compilation, WebAssembly).
  The JS hooks are tiny and are implemented now; they are exercised by WPT
  only once script/js runs.
- Violations, samples, report bodies (report-to and report-uri formats),
  deduplication and rate limiting.

Non-goals for Stage 1 (recognised in the parser where the grammar has them,
inert, with a `WarnNotSupported` warning):

- Trusted Types (`require-trusted-types-for`, `trusted-types`,
  `'trusted-types-eval'`). Hook only, section 9.
- `'report-sha256'`/`384`/`512` and csp-hash reports (WPT `report-hash/`).
- The `webrtc` directive and `'unsafe-webtransport-hashes'`.
- `'unsafe-allow-redirects'` (its directive, navigate-to, is gone).
- Embedded enforcement (iframe `csp` attribute, `Sec-Required-CSP`).
- URL hashes (WPT `url-hashes/`, tentative).
- CSSOM gating on `'unsafe-eval'` (no CSSOM in Stage 1).
- Dispatching `securitypolicyviolation` events (web/dom), nonce hiding
  (web/dom, using `List.HasHeaderPolicy`), Reporting API delivery
  (`Reporting-Endpoints`, batching; a later package, open question 10).

## 2. Spec sections implemented

| CSP3 section | API |
|---|---|
| 2.2 Policies, 2.2.1 parse a serialized CSP, 2.2.2 parse a response's CSPs | `ParsePolicy`, `ParsePolicyList`, `ParseResponse`, `Policy`, `List` |
| 2.3 Directives, 2.3.1 source lists (grammar) | `Directive`, `ParseSourceList`, `ParseSourceExpression` |
| 2.4 Violations, 2.4.1/2.4.2 create a violation | `Violation` |
| 3.1-3.3 headers, `<meta>` | `ParseResponse`, `ParseMeta` |
| 4.1 Fetch integration (report for request, should request / response be blocked) | `List.ReportRequestViolations`, `List.ShouldBlockRequest`, `List.ShouldBlockResponse` |
| 4.2 HTML integration (inline, navigation request and response, global initialization) | `List.ShouldBlockInline`, `Global.ShouldBlockInline`, `List.ShouldBlockNavigationRequest`, `ShouldBlockNavigationResponse`, `List.AllowsWorker` |
| 4.4 ECMAScript, 4.5 WebAssembly | `EnsureCanCompileStrings`, `EnsureCanCompileWasm` (List and Global) |
| 5 Reporting (report body, blocked URI, deprecated serialization, strip URL, report a violation) | `ReportBody`, `Violation.BlockedURI`, `Violation.DeprecatedJSON`, `StripURL`, `Global.Report`, `Sink` |
| 6.1 Fetch directives, 6.3 document, 6.4 navigation, 6.5 reporting directives | `DirectiveName` constants and the checks above |
| 6.7 Matching algorithms (URL, nonce, integrity, element, nonceable, allow all inline) | `SourceList.MatchesURL`, `MatchesNonce`, `MatchesIntegrity`, `MatchesElement`, `AllowsAllInline`, `SourceExpression.MatchesURL`, `IsNonceable` |
| 6.8 Directive algorithms (effective directive, fallback list, should directive execute) | `EffectiveDirective`, `EffectiveDirectiveForInline`, `FallbackList` |
| 6.3.1 is base allowed | `List.IsBaseAllowed`, `Global.IsBaseAllowed` |
| 6.3.2 sandbox initialization; HTML parse a sandboxing directive | `List.Sandbox`, `List.AllowsWorker`, `ParseSandboxTokens` |
| Upgrade Insecure Requests 3.1 (the directive) | `List.UpgradeInsecureRequests` (fetch does the upgrade) |

## 3. Data model

- **`Policy`** (pointer, immutable): disposition (`Enforce` is the zero
  value), source (`SourceHeader` is the zero value), the ordered directive
  set with duplicates dropped, a fixed index from `DirectiveName` to
  position (O(1) lookup, no map), the raw text, and a deny-all flag
  (section 5). Unknown directives stay in the set with
  `DirectiveUnknown` and their lowercased raw name, so serialization
  round-trips.
- **`Directive`** (value): name, raw name, value tokens as written, and the
  parsed `SourceList` for fetch directives, `base-uri`, `form-action` and
  `frame-ancestors` (ancestor grammar: schemes, hosts, `'self'`, `'none'`;
  keywords, nonces and hashes are invalid there).
- **`SourceList`** (value, immutable): valid expressions in order plus
  precomputed facts: a keyword bit set, "has a nonce or hash", "is exactly
  `'none'`". Invalid tokens are dropped from the list but kept in
  `Directive.Value`; dropping cannot change a result because invalid
  tokens match nothing and do not count as nonces or hashes.
- **`SourceExpression`** (plain data): kind (`ExprInvalid` is zero and
  matches nothing), lowercased scheme and host, host wildcard, port with
  explicit `HasPort` and `PortWildcard` flags (no -1 sentinel), raw path,
  keyword, nonce, hash algorithm (web/sri names) and hash value.
- **`List`** (value, immutable): the policies of one policy container and
  the self-origin. `With` appends (meta). Zero `List` = no policies =
  everything allowed, the spec's meaning; see "Fail closed".
- **`Global`** (pointer, concurrent): the live list of one document or
  worker as an atomic snapshot, the violation environment (URL, referrer,
  status, source-location callback), the `Sink`, the report limiter and
  counters. Implements `Reporter`.
- **`Request`, `Response`**: CSP's view of a fetch request and response
  (the fields CSP reads), so csp builds on main today and the matching
  tables test without web/fetch. The glue in section 7 fills them.
- **`Element`**: the view of a DOM element inline checks need (local name,
  namespace, attributes, nonce slot and attribute presence, parser
  metadata, duplicate-attribute flag).
- **Enums with fail-closed zeros**: `Verdict` (zero `Blocked`),
  `InlineType` and `NavigationType` (zero invalid, blocks),
  `Disposition` (zero `Enforce`), `Source` (zero header, which keeps
  frame-ancestors and sandbox), `SandboxAllow` (zero allows nothing).
  `ParserMetadata` zero is Fetch's own default `""`, which
  `'strict-dynamic'` treats as not parser-inserted per the spec.
- **`Violation`, `ReportBody`, `Report`, `ReportLimits`, `ReportStats`**:
  section 8.

### Fail closed

- Every check returns `Blocked` for nil URLs, the zero `InlineType` or
  `NavigationType`, a nil or opaque or schemeless self-origin (for
  `'self'` and schemeless hosts only), and opaque frame ancestors.
- Parsing never fails and never drops an enforced policy (section 5).
- The zero `List` means "no CSP", which is correct for a context that has
  none. The glue must therefore never substitute it for a missing one: a
  request whose client has a policy container whose CSP slot is non-nil
  but not a `csp.List` is blocked; only a request with no client
  (browser-initiated) gets the empty list.
- A nil `Reporter` or `Sink` loses reports, never changes a verdict.

## 4. Concurrency and ownership

- `Policy`, `List`, `SourceList`, `SourceExpression`, `Directive`: immutable
  after construction, safe for concurrent use, shared by pointer or copied
  by value freely. Accessors that return slices return copies.
- `Global`: safe for concurrent use. The list is an `atomic.Pointer[List]`
  snapshot; `AddPolicy` builds a new list and swaps it, so a fetch running
  on another goroutine keeps the snapshot it took. Report limiting and
  counters sit behind a mutex that is never held while calling the `Sink`.
- Callers: fetch hooks run on fetch goroutines (`ShouldBlockRequest`,
  `ShouldBlockResponse`, reports into `Global.Report`); HTML and the JS
  engine run on the event loop goroutine (`ShouldBlockInline`,
  `IsBaseAllowed`, `EnsureCanCompile*`, `AddPolicy`). `Element` methods
  and `GlobalOptions.Location` are called only on the goroutine running
  the check.
- `Sink` methods may be called from any goroutine and must not block;
  `Sink.Event` must queue a task on the global's event loop (the spec
  says "queue a task").
- Inputs are read, not retained, except `NewList` and `With` (policy
  pointers), `NewGlobal` (the document URL) and `HTMLElement` (the node).
  A `Violation` passed to `Report` is not modified afterwards and may be
  kept by the sink.
- Nothing starts goroutines. No package-level mutable state.

## 5. Limits for untrusted input

Policies come from response headers and `<meta>` of any site, and a page
can trigger violations at will.

| Bound | Default | Over the bound |
|---|---|---|
| `MaxHeaderBytes`: all CSP header values of one response | 256 KiB (fetch's header cap) | enforced policies beyond it: one deny-all policy; report-only: dropped |
| `MaxPolicyBytes`: one serialized policy | 64 KiB | enforced: deny-all; report-only: dropped |
| `MaxPolicies`: policies in one list (headers plus meta) | 32 | as above |
| `MaxDirectives`: directives per policy, unknown and duplicate included | 64 | as above |
| `MaxSources`: tokens per directive | 512 | as above |
| `MaxTokenBytes`: one token | 2 KiB | as above |
| Report sample | 40 code points (`SampleLength`) | truncated |
| Original policy in a deny-all report | 1 KiB (`MaxReportedPolicyBytes`) | truncated |
| Reports per global | burst 20, 60/min, 500 total, 256 dedup fingerprints | dropped and counted (`ReportStats`) |

Why deny-all rather than an error: CSP's parser cannot fail by spec, and an
error return invites callers to continue without the policy, which fails
open. Truncating is not safe either: dropping a nonce or hash re-enables
`'unsafe-inline'`, and dropping `'strict-dynamic'` re-enables host lists.
A deny-all policy (every check blocks, frame-ancestors `'none'`, sandbox
with no tokens) is the only bounded result that cannot weaken a policy. The
defaults are far above real policies (the largest seen are a few KiB); a
site that crosses them is broken, visibly, rather than silently
unprotected.

Work: parsing is linear in the input. A request check visits, per policy,
only the directives in its fallback list (fixed index), and in each at most
`MaxSources` expressions: at most 32 x 512 comparisons, each O(token). Path
matching splits at most the token's and the URL's segments. Hashing inline
content is one SHA-2 pass per hash algorithm present (at most three per
check, cached per algorithm within one `MatchesElement` call). Nothing is
quadratic. No recursion.

## 6. How it plugs into existing radlib packages

| Package | Real API used | How |
|---|---|---|
| `net/url` | `URL{Scheme, Username, Password, Host *Host, Port, Path, Opaque, Query, Fragment}`, `Host.Kind` (`HostDomain` vs IP), `Host.String`, `DefaultPort`, `PercentDecode`, `ParseRef`, `URL.Pathname`, `URL.Clone`, `URL.String` | URL matching (scheme, host kind, port defaulting, path serializer and percent-decoding), report-uri resolution against the document URL, `StripURL` (clone, clear fragment and userinfo) |
| `web/sri` | `Parse` (integrity metadata to `[]Metadata{Algorithm, Value}`), `Sum(alg, data)` ("sha256-<base64>"), `SHA256`/`SHA384`/`SHA512` | `MatchesIntegrity` compares `Metadata.Value` with hash-source values exactly (both ignore unknown algorithms and `?` options, as the spec's "parse metadata" does); `MatchesElement` hashes inline source with `Sum` and compares after base64url normalization of the expression |
| `web/html` | `Node{Data, Namespace, Attr []Attribute}`, `Node.Attrib`, `HTMLNS` | `HTMLElement` adapter for tests and DOM-less documents |
| `net/http` | `http.Header.Values` | `ParseResponse` reads `Content-Security-Policy` and `-Report-Only` (web/fetch's `Header` is `http.Header`) |
| `web/css/cascade` | `Options.Inline`, `DocumentSheets`, `StyleDocument`, `Loader` | Caller passes `Inline: nil` when `style-src-attr` blocks; the convenience functions need add-only CSP hooks (section 6.1) |

### 6.1 Proposed changes to existing packages (add-only)

1. **web/html: record duplicate attributes.** The tokenizer drops a
   duplicate attribute silently (`token.go`, "duplicate-attribute:
   dropped"). CSP's "is element nonceable" needs to know. Proposal: an
   exported `Node.DuplicateAttr bool` set by the tree builder when the
   start tag had a duplicate-attribute parse error (and the same bit on
   `Token`). `HTMLElement.DuplicateAttribute` reads it; until then it
   returns false (risk 3).
2. **web/css/cascade: CSP hooks on the convenience functions.**
   `DocumentSheets` reads every `<style>` and `<link rel=stylesheet>` and
   honours `<base href>`; `StyleDocument` applies every `style` attribute;
   `Loader` gets only a URL, so a `<link nonce>` cannot be matched. A
   CSP-enforcing caller cannot use them. Proposal: `DocumentSheetsFunc(doc,
   base, opt *DocumentOptions)` with `AllowStyle func(el *html.Node, text
   string) bool`, `LoadLink func(el *html.Node, url string) (*Sheet,
   error)` (the element gives nonce and parser metadata), and `Base
   func(href string) (string, bool)` (base-uri); and `StyleDocumentOptions`
   with `AllowStyleAttr func(el *html.Node, value string) bool`. Old
   functions unchanged. niton's real path is web/dom, but Stage 1 static
   rendering and tests use these.

No change to `net/url` or `web/sri` is needed.

## 7. Plugging into web/fetch and web/origin (sketch/fetch-origin)

This branch starts from `origin/main`, where neither package exists, so
csp imports neither. It uses:

- `csp.Origin`, an interface with `IsOpaque`, `Scheme`, `Host`, `Port`:
  exactly a subset of `origin.Origin`'s methods, so an `origin.Origin`
  value is passed as is (open question 1).
- `csp.Request`/`csp.Response`, filled by a small adapter. Once web/fetch
  merges, the adapter lives in web/csp (`fetch.go`, importing web/fetch;
  fetch never imports csp, as its DESIGN.md requires) and niton installs
  the hooks:

```go
// web/csp/fetch.go, after web/fetch merges (not in this sketch)
func requestFrom(r *fetch.Request) *Request {
	return &Request{
		URL: r.URL, OriginalURL: r.URLList[0], RedirectCount: len(r.URLList) - 1,
		Destination: Destination(r.Destination), Initiator: Initiator(r.Initiator),
		Nonce: r.CSP.Nonce, Integrity: r.Integrity, Parser: ParserMetadata(r.CSP.ParserMetadata),
	}
}

// FetchHooks returns the BeforeRequest/AfterResponse pair. The list comes
// from the request's policy container; the reporter from the Fetch context.
func FetchHooks() (before func(context.Context, *fetch.Request) error,
	after func(context.Context, *fetch.Request, *fetch.Response) error)
```

  `before` calls `ReportRequestViolations` and `ShouldBlockRequest` and
  returns `&fetch.NetworkError{Reason: fetch.ReasonCSP}` on `Blocked`;
  `after` calls `ShouldBlockResponse`. Both resolve the list as: no
  client: empty list; client with a CSP slot holding a `csp.List`: that;
  anything else: blocked. The reporter is `ReporterFrom(ctx)`; the loader
  calls `Fetch(csp.WithReporter(ctx, global), req)`, so fetch needs no
  reporter field.
- Navigation (niton, then web/dom): `ParseResponse(resp.Internal.Header,
  selfOrigin, opt)` for the new document, where `selfOrigin` is the
  response URL's origin from `origin.Resolver.FromURL`; inherited lists for
  local-scheme documents follow HTML's policy container rules (the list is
  copied, self-origin included); then `NewGlobal(list, docURL, opt)`.
- Mixed content and upgrades stay in fetch: the glue sets
  `PolicyContainer.UpgradeInsecure = list.UpgradeInsecureRequests()` and
  `BlockAllMixedContent` likewise. Fetch's order (DESIGN.md section 9 of
  web/fetch: upgrades, mixed-content block, CSP, then HSTS, per hop)
  matches CSP's needs: CSP sees the upgraded URL, and per-hop calls give
  redirect checks with `RedirectCount` above 0 (paths ignored).

What csp needs from the fetch sketch is open question 2 and 3.

## 8. Integration points

### Fetch (called by web/fetch)

| Main fetch step | Call | Notes |
|---|---|---|
| "Report CSP violations for request" (before the upgrades) | `List.ReportRequestViolations(r, rep)` | report-only policies; needs a hook before upgrades (open question 2) |
| "Should request be blocked by CSP" (every hop) | `List.ShouldBlockRequest(r, rep)` | enforced policies; `Blocked` becomes `ReasonCSP` |
| "Should response to request be blocked by CSP" | `List.ShouldBlockResponse(r, resp, rep)` | catches service-worker substitution |

The prefetch/prerender rule ("does resource hint violate policy") is in
`ShouldBlockRequest`; `report` destinations have no effective directive and
are never blocked, so report requests cannot loop.

### HTML (called by web/dom and niton)

| HTML algorithm | Call |
|---|---|
| Create and initialize a Document | `ParseResponse` or inherit; `NewGlobal` |
| `<meta http-equiv=content-security-policy>` in `<head>` | `Global.AddMetaPolicy(content)` |
| Prepare the script element (inline) | `Global.ShouldBlockInline(el, InlineScript, text)` |
| Update a style block | `Global.ShouldBlockInline(el, InlineStyle, text)` |
| Event handler content attribute | `Global.ShouldBlockInline(el, InlineScriptAttribute, value)` |
| `style` attribute | `Global.ShouldBlockInline(el, InlineStyleAttribute, value)`; blocked means `cascade.Options.Inline = nil` |
| External script/style/img/... | fetch with `Nonce` from the nonce slot, `Parser`, `Integrity`, destination |
| Set the frozen base URL | `Global.IsBaseAllowed(base)`; blocked keeps the fallback base URL |
| Create navigation params by fetching | `List.ShouldBlockNavigationRequest(r, type, rep)` on the source document's list (form-action, `javascript:` inline check) |
| Populate a history entry's document | `ShouldBlockNavigationResponse(&NavigationResponse{...})` (frame-ancestors over ancestor origins); `HasEnforcedFrameAncestors` makes HTML ignore `X-Frame-Options` |
| CSP-derived sandboxing flags | `List.Sandbox()` |
| Run a worker | `List.AllowsWorker()` on the worker's list |
| Nonce hiding (later, web/dom) | when a nonced element becomes connected and `List.HasHeaderPolicy()`, set the attribute to `""` and keep the slot |

### JavaScript (called by script/js through its host hooks)

`HostEnsureCanCompileStrings(realm, parameterStrings, bodyString,
codeString, compilationType, parameterArgs, bodyArg)` maps to
`Global.EnsureCanCompileStrings(kind, codeString)` for the realm's global;
`ErrEvalBlocked` becomes a thrown `EvalError`. HTML's string timers call it
with `CompileTimer`. `HostEnsureCanCompileWasmBytes` maps to
`Global.EnsureCanCompileWasm()`; `ErrWasmBlocked` becomes
`WebAssembly.CompileError`. Violations carry the location from
`GlobalOptions.Location`, which the engine supplies (top of the stack).

## 9. Trusted Types hook (out of scope)

Trusted Types inserts its "get trusted type compliant string" step before
CSP's loop in `EnsureCanCompileStrings`, skips the check for
`'trusted-types-eval'` when Trusted Types are required, and adds the
`trusted-types-policy` and `trusted-types-sink` resources. The plan:
`GlobalOptions` gains a `TrustedTypes` interface field (nil = not
required), and the compile methods gain variants taking the "is trusted"
outcome. Nothing is exported for it now; `ResourceTrustedTypesPolicy` and
`...Sink` are reserved, and the two directives parse as inert names.

## 10. Reporting

- A check builds a `Violation` with what it knows (policy, disposition,
  effective directive, resource, element, sample) and calls
  `Reporter.Report`. `Global.Report` fills URL, referrer, status and
  location, counts, calls `Sink.Event` (always: pages count events), and
  for policies with `report-to` (preferred) or `report-uri` builds a
  `Report` and calls `Sink.Deliver` if the limiter allows.
- **Sampling:** only for inline and eval resources, only when the
  directive that failed has `'report-sample'`, first 40 code points.
  Never for URLs (external files never leak content).
- **URLs in reports** pass through `StripURL`. The resource of a request
  violation is the request's original URL, never a redirect target.
- **Rate limiting** (network reports only): a fingerprint set (policy,
  directive, blocked URI, location, sample, disposition; last 256) drops
  exact repeats, as Chrome does; a token bucket (burst 20, 60 per minute)
  bounds rate; 500 per global lifetime bounds total. Drops are counted in
  `ReportStats`.
- **report-uri:** `Report.URIs` are resolved against the violation URL; the
  sink POSTs `DeprecatedJSON()` (`application/csp-report`, destination
  report, credentials same-origin, keepalive, redirect error, origin = the
  global's origin) through web/fetch.
- **report-to:** `Report.Group` names an endpoint from
  `Reporting-Endpoints`; the body is `Violation.Body()` with IDL member
  names. Stage 1 sinks may only log it until a Reporting API package
  exists (open question 10).
- **frame-ancestors violations** have no document yet. The caller builds a
  `Global` for the response (URL = response URL, `Sink` = network-only) to
  use as `ResponseReporter`.

## 11. Conformance and test plan

Hermetic unit tests first, then WPT data, then a Chrome oracle. WPT
checkout used for counts: web-platform-tests/wpt 73b67e48 (2026-12-08),
`content-security-policy/` has 1,146 `.html`/`.js` files; nearly all are
testharness.js pages that observe `load`/`error` and
`securitypolicyviolation` events, so they cannot run until script/js and
web/dom exist.

### Runnable without JS

| Source | What | How it is transcribed |
|---|---|---|
| Spec examples and our own tables | parse a serialized CSP, source expressions, URL matching (scheme upgrades, `*.` hosts, `:*` ports, default ports, paths and percent-decoding, redirect count, `'self'` upgrades, blob: never `'self'`, `*` vs non-HTTP schemes), fallback lists, effective directives | Go tables in `csp_test.go`; each row cites the spec step |
| WPT `content-security-policy/gen/` (260 generated pages, 1,240 scenario rows: 712 allowed, 528 blocked) and `upgrade-insecure-requests/gen/` (974 rows) | request blocking by subresource type, origin, redirection, delivery (header, meta) | A Go test walks the `TestCase([...])` JSON embedded in each page plus the policy in its directory name (`script-src-self`, `worker-src-none`, ...) and the delivery (`top.meta`, `top.http-rp`); builds a `csp.Request` (destination from `subresource`, URL from `origin` and `redirection`, redirect count) and asserts the verdict. Same scenario approach as web/fetch's referrer-policy plan. The pages are copied under `testdata/wpt/` with the WPT commit and its BSD licence |
| WPT pages with inline tables, e.g. `generic/only-valid-whitespaces-are-allowed.html` (`{csp, expected}` rows for TAB/LF/FF/CR/SPACE vs VT/NBSP), `generic/invalid-characters-in-policy.html`, `generic/case-insensitive-scheme.sub.html`, `parsing/*` | parser whitespace, case, invalid bytes, unknown directives | Extract the JS array literals by hand into Go rows (they are small) with the file path and commit |
| WPT single-policy pages (`img-src/`, `font-src/`, `style-src/`, `frame-src/`, `base-uri/`, `form-action/`, `frame-ancestors/`, `sandbox/`, `default-src/`, `generic/wildcard*`, `src-trailing-dot`) | one policy, a few resources, an expected load/block | Hand-transcribed rows: policy (from `<meta>`, `.headers` or `pipe=header(...)`), resource URL with `{{host}}`/`{{ports}}` substituted to fixed test hosts, destination, expected verdict, expected effective directive |
| Chromium unit-test vectors (`services/network/public/cpp/content_security_policy/*_unittest.cc`, BSD) | source parsing and matching edge cases | Rows copied as data with attribution; licence recorded in testdata |

### Chrome oracle (no JS of ours needed)

google-chrome headless already works in the cloud sandbox (PLAN, web/css).
A local Go server (two ports, `*.test` names via `--host-resolver-rules`)
serves generated pages: each case is one policy plus resources; the server
logs which subresources Chrome requested (allowed) and the report-uri POSTs
it received (violation bodies: `blocked-uri`, `effective-directive`,
`original-policy`, `script-sample`). Inline checks use inline scripts and
styles that cause a request (`new Image().src`, `background:url()`) when
they run. This settles open questions 6 and 7 and the report format.
`testdata/chrome.sh` records how to regenerate, like web/sri.

### Needs JS, DOM or niton (later)

`securitypolicyviolation/`, `unsafe-eval/`, `wasm-unsafe-eval/`,
`nonce-hiding/`, `inheritance/`, `navigation/` (javascript: URLs),
`inside-worker/`, `worker-src/`, `script-src/` (most), `reporting/` and
`reporting-api/` (delivery), `blob/`, `svg/`, `xslt/`. The first JS
milestone is `script-src/` and `unsafe-eval/` through script/js and
web/dom; the scenario tables above keep passing as a regression gate.

### Fuzzing and properties

- `FuzzParsePolicy`: random header bytes; never panics, respects every
  limit, and `ParsePolicy(p.String())` equals `p` (serialization round
  trip) for non-deny-all policies.
- `FuzzSourceExpression` and `FuzzMatchURL`: random tokens against random
  URLs from `net/url.Parse`; never panics.
- Property tests: adding a policy to a list never turns `Blocked` into
  `Allowed` (monotonicity); a deny-all policy blocks every check;
  `'none'` alone matches nothing; report-only policies never block.
- Benchmarks: a 10 KiB real-world policy (parse) and a 512-source
  directive (match), to watch the no-quadratic rule.

## 12. Risks

1. **Fail-open glue.** The checks are only as good as their call sites.
   Mitigation: fail-closed zero values, the "no client vs missing slot"
   rule in section 7, and an integration test in niton that every
   destination reaches `ShouldBlockRequest`.
2. **Spec drift.** CSP3 is a living draft (new keywords appeared in 2025-26:
   `'report-sha*'`, `'unsafe-webtransport-hashes'`, `'trusted-types-eval'`).
   Unknown keywords are inert, which is the spec's rule, and the WPT
   commit is pinned in testdata.
3. **Nonceable check without the duplicate-attribute bit** (until the
   web/html proposal lands) lets a dangling-markup attack that duplicates
   a `nonce` attribute pass. Document it in Status; land the web/html bit
   before niton runs scripts.
4. **Spec and browsers disagree** on IP literal hosts and hash padding
   (open questions 6, 7). A wrong choice in the permissive direction is a
   bypass; in the strict direction, site breakage. The Chrome oracle
   decides.
5. **Report abuse.** A page can trigger violations without limit; reports
   are rate-limited, but events are not (the sink must bound its queue).
6. **Deny-all on oversized policies** breaks a site that sends a huge
   policy. Chosen deliberately; the limits are 10x real-world maxima.
7. **Two sketches in motion** (fetch-origin revised today; web-dom and
   js-engine not yet written): the stand-in types may need renaming when
   they land.

## 13. Open questions

1. **Origin type.** csp uses a 4-method `Origin` interface that
   `origin.Origin` satisfies, so that csp does not yet depend on web/origin (now on main).
   Recommendation: switch to the concrete `origin.Origin` when the
   implementation starts on a main that has web/origin (the interface
   allows a lying implementation and nil); keep the method set identical
   so callers do not change.
2. **What csp needs from web/fetch (sketch/fetch-origin).**
   Recommendation, all add-only to that sketch:
   (a) `PolicyContainer.CSP []any` becomes `CSP any`, documented as
   holding one `csp.List` (a list, not a slice of policies, because the
   self-origin travels with it);
   (b) the policy container changes after the client is created (a
   `<meta>` CSP, and with it upgrade-insecure-requests), which contradicts
   "Client is never mutated": give `Request` a `PolicyContainer` snapshot
   taken at fetch start, as the Fetch Standard does, and let `Client` hand
   out the current container through an atomic getter;
   (c) a hook before the upgrades for report-only checks
   (`Hooks.ReportRequest`), or accept that report-only checks see the
   upgraded URL;
   (d) reporting goes through `csp.WithReporter(ctx, global)`, so no fetch
   field is needed.
3. **Request fields in web/fetch.** `Initiator` is "devtools only" there,
   but CSP reads its Fetch values (`prefetch`, `prerender`);
   `Destination` lacks `object`, `embed`, `frame`, `track`, `xslt`,
   `audioworklet`, `paintworklet`, `sharedworker`, `json`, `text`,
   `webidentity`; `InternalResponse.CSPHeaders` merges enforce and
   report-only values. Recommendation: document Initiator as the Fetch
   enum, add the destination constants, add `RequestCSP.Location`
   (script position for reports), and drop `CSPHeaders` (csp reads
   `Internal.Header` with `ParseResponse`) or split it in two.
4. **Element interface for web/dom (sketch/web-dom).** Recommendation:
   web/dom elements implement `csp.Element` (nonce slot plus "has nonce
   attribute", parser-inserted, duplicate-attribute bit, `EachAttr` with
   the `selector.Element` signature); web/dom owns nonce hiding and event
   dispatch (`Sink.Event` queues the task).
5. **JS host hook shape (sketch/js-engine).** Recommendation: the engine's
   host hooks include `EnsureCanCompileStrings(realm, kind, params, body,
   code, paramArgs, bodyArg) error` and `EnsureCanCompileWasmBytes(realm)
   error`, with the realm's host data leading to the `*csp.Global`; csp
   keeps `CompilationType` and the engine maps its enum. Trusted Types
   later wraps the same hook.
6. **IP-address hosts.** The spec's host-part matching rejects non-domain
   hosts, yet its own note says `127.0.0.1` matches, and Chrome compares
   host strings. Recommendation: match IP literals exactly (no wildcard),
   as browsers do, after confirming with the Chrome oracle; file a spec
   issue.
7. **Hash comparison.** The spec compares base64 strings after base64url
   normalization (padding significant); web/sri decodes and compares
   bytes, like Chrome does for SRI. Recommendation: follow the spec for CSP
   unless the Chrome oracle shows Chrome accepting unpadded CSP hashes;
   then follow Chrome, as web/sri did.
8. **Over-limit policies.** Recommendation: keep deny-all for enforced
   policies and drop for report-only, as sketched (section 5).
9. **Report limits and events.** Recommendation: the defaults above
   (burst 20, 60 per minute, 500 total, dedup 256) for network reports,
   no limit on events; revisit after the Chrome oracle shows its dedup
   behaviour.
10. **Reporting API.** report-to needs `Reporting-Endpoints` parsing, a
    report queue and batched delivery. Recommendation: a later
    `web/reporting` package (also used by COOP/COEP reports and
    deprecation reports); Stage 1 delivers report-uri and logs report-to.
11. **Home of the sandboxing flag set.** csp returns allow-tokens
    (`SandboxAllow`); HTML's full flag set has no home yet (web/origin has
    a six-flag subset). Recommendation: web/origin's `SandboxFlags` grows
    to the full HTML set with `ParseSandbox(tokens)`, the iframe attribute
    uses it too, and csp converts at implementation time.
12. **Meta content with commas.** The spec parses `<meta>` content as one
    policy (commas become part of tokens, which are then invalid).
    Recommendation: follow the spec, check WPT `meta/` and Chrome.
