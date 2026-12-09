# web/fetch pick-up notes (be/fetch-core, paused 2026-12-09)

Work on this branch was paused by Josh's stop on large feature work. Since
these notes were first written, 727ca16 replaced the sketch panics in
`fetch.go` with plain types (`Raw` dropped, `NewClient` added) and added the
package doc and `headers.go` (header rules, `ParseAllowList`, `ParseMaxAge`,
`IsBadPort`); lm/merge-batch-4 added table tests for the header rules. The
loader itself (the `Fetcher`, request constructors, `Fetch`, `Validate`,
`HTTPRequest` and the context accessors named below and in DESIGN.md) does
not exist yet. Names below that are not in `go doc` are planned, not real.

## Done

- **Branch base.** Rebased onto `origin/be/web-origin` 1f585d5 (web/origin
  with the documentation gate and review fixes, itself on main after
  v0.4.0), so main's `httpcache.CutCacheStatus` and the net/http3 `:path`
  and `resp.TLS` fixes are in the base.
- **Sketch brought in unchanged** (first commit, files from 95265f8).
- **DESIGN.md revision 3** (own commit), with the Library Manager's
  decisions of 2026-12-09:
  - `InternalResponse.Raw` is dropped; with devtools on, a bounded tee
    RoundTripper sits between net/httpencoding and net/httpcache (not in this
    branch, document only). `fetch.go` still has the `Raw` field: remove it
    when the types are implemented.
  - `Timing.TransferSize` is Resource Timing's: 0 when served from the cache
    (per Cache-Status), else header bytes plus encoded body bytes from the
    network.
  - Decoding is the public `net/httpencoding` (sketch on
    be/sketch-httpencoding): `Transport` with `KeepHeaders` over the cache,
    `MaxChainWindow` (24 MiB), `ReasonDecode` wraps `*httpencoding.DecodeError`;
    the content-encoding WPT and decode fuzz move there.
  - Cache-Status: use `httpcache.CutCacheStatus(h, CacheStatusName)` only
    when `Options.Cache` is set; no TODO needed (merged).
  - net/http3 sets `resp.TLS` and builds `:path` like h2 (merged); the
    `fetch.go` ConnInfo comment saying h3 leaves `resp.TLS` nil is stale and
    must be fixed with the types. `ConnStateSource` is still needed for
    `RemoteAddr` and reuse.
- **WPT referrer-policy scenarios extracted**: `testdata/wpt/referrer-policy.json`
  (452 scenarios from wpt@23075b0, top-level http-rp/meta delivery, fetch
  subresource, lengths 0/4095/4096/4097) and its generator
  `testdata/wpt/rp_extract.py`. Not yet used by any test. Every scenario has
  an http source context; https-source cases (strict-origin etc.) need a
  hand-written table.

## Next (DESIGN section 22 step 2), in commit order

1. **Types**: replace the panics in `fetch.go`; package doc per the
   documentation gate (purpose, when not to use vs net/http, quick start,
   "not yet implemented" list, link to web/origin as the canonical origin
   page); Examples with `// Output` on an httptest server.
2. **HTTPRequest** and the raw-socket seam tests (h1 plain TCP recorder, h2
   TLS with a frame reader, h1 through a recording proxy). Findings:
   - Go's h1 writer prefixes absolute-form for a proxy only when
     `URL.Opaque == ""`, so with the Opaque seam a proxied http request goes
     out origin-form. The default Network must rewrite Opaque to
     `"//" + host + opaque` when a proxy applies (or document that a custom
     Network must).
   - h2 strips the `scheme://host` prefix from `RequestURI()`; h3 now does
     too (main). h3 can be tested against aioquic with
     `internal/interop/h3srv.py` (echoes `:path`), gated on `H3_TEST_ADDR`.
   - Setting `Header["User-Agent"] = [""]` suppresses Go's default UA on h1
     and h2 when `Options.UserAgent` is empty.
3. **Redirect loop**, tainting, filtered views; 4. **CORS** and the
   preflight cache; 5. **referrer**; 6. **cookies**; 7. **default Network**.
   Hermetic WPT shim: Go handlers for `top.txt?pipe=header(...)`,
   `preflight.py`, `redirect.py`, `inspect-headers.py`, `method.py`,
   `clean-stash.py`, served on web-platform.test / www1. / www. hosts at
   ports 8000, 8001 (http) and 8443 (https, test CA) through a mapping
   DialContext. WPT checkout used: sparse clone of
   github.com/web-platform-tests/wpt (fetch/api/{cors,redirect,basic,
   credentials,resources}, referrer-policy, common/security-features).

## Spec and WPT findings that change or sharpen the design

- **no-cors with redirect mode manual/error**: WPT redirect-mode.any.js
  expects a *same-origin* no-cors manual fetch to succeed (opaqueredirect).
  The spec only fails no-cors + non-follow when the fetch reaches the no-cors
  branch (cross-origin). `Request.Validate` must therefore not reject that
  combination (the sketch doc says it does): smallest change is to drop it
  from Validate and fail in main fetch, per spec.
- **Forbidden headers**: WebSocket handshakes need `Upgrade`, `Connection`
  and `Sec-WebSocket-*`, which are forbidden request headers. Validate should
  check forbidden headers only for `UnsafeRequest` (script) requests.
- **Body without Source on 301/302**: the spec fails any non-303 redirect of
  a request whose body has no source, not only 307/308.
- **Redirect taint**: current fetch.bs replaced the tainted origin flag with
  "redirect-taint" computed over the URL list; for the Origin header the
  result is the same as `OriginTainted`. The preflight's URL list is a clone
  of the request's, so a tainted request's preflight also sends
  `Origin: null`.
- **Preflight cache `*` entries**: a cache entry match allows a
  credentials=true entry to answer, and `*` methods/headers stored from a
  credentialed preflight would then act as wildcards. Treat `*` as a
  wildcard only for non-credentialed requests (as Chromium does).
- **Preflight cache clearing**: a cors-with-preflight fetch that ends in a
  network error clears the request's cache entries (WPT
  cors-preflight-cache.any.js, third test).
- **Method normalization** (DELETE/GET/HEAD/OPTIONS/POST/PUT uppercased) is
  the Request constructor's job; WPT cors-preflight-star relies on it.
  Document on `Request.Method`; test helpers normalize like the binding.
- **Accept** defaults are set once in "fetch" (document value
  `text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8`, image,
  json, style, text), not per hop; the preflight sends `Accept: */*`.
- **Bad ports** include 0 (fetch.bs table).
- **Origin-only referrer** must serialize with a trailing slash
  (`https://a.example/`), as WPT expects.
- **BlockUnpartitioned** (DESIGN section 15) needs a third-party-cookie
  setting that `Options` does not have: add `Options.BlockThirdPartyCookies`.
- **Blob access**: check `BlobEntry.Key.Equal(client.StorageKey)` on the
  entry captured at request creation, not `Resolver.BlobAccessible` (which
  re-reads the store and would undo the revocation rule).
- **Upgrade-Insecure-Requests: 1** is sent on every navigation request by
  the UIR spec and Chrome, not only to trustworthy URLs (DESIGN section 8
  wording).

## web/csp sketch (sketch/web-csp a206e05) mismatches with fetch

Not implemented here; report only. csp's DESIGN asks fetch for:
`PolicyContainer.CSP any` (one `csp.List`) instead of `[]any`; a policy
container snapshot on `Request` taken at fetch start; a report-only hook
before upgrades (`Hooks.ReportRequest`) or acceptance that report-only sees
the upgraded URL; `Initiator` as the Fetch enum; more `Destination`
constants (object, embed, frame, track, xslt, audioworklet, paintworklet,
sharedworker, json, text, webidentity); `RequestCSP.Location`; and dropping
or splitting `InternalResponse.CSPHeaders`. Reporting goes through
`csp.WithReporter(ctx, global)`, so no fetch field is needed.

## Open questions

1. Validate and no-cors + non-follow redirect mode (above): confirm the
   spec behaviour over the sketch doc.
2. `Options.BlockThirdPartyCookies` as an add-only field.
3. Proxies: the default Network has none (DESIGN section 1 keeps proxies
   out); should it honour the environment, and who owns the Opaque rewrite?
4. Keepalive 64 KiB: per Client (a fetch group stand-in) or per request.

## Review status

No independent review of anything past the approved sketch. web/origin is
under review on be/web-origin (head 1f585d5); this branch is rebased on it
and must be rebased again if it changes.
