# web/fetch design (revision 3, 2026-12-09)

Status: approved sketch (revision 2, 95265f8), amended in revision 3 with
the Library Manager's decisions of 2026-12-09: decoding is the public
`net/httpencoding`, `InternalResponse.Raw` is dropped in favour of a
devtools tee, `Timing.TransferSize` follows Resource Timing, and the
net/httpcache and net/http3 fixes are on main. Sources: WHATWG Fetch, HTML (origin, sandboxing), Referrer Policy,
Fetch Metadata, Mixed Content, ORB (Chromium v0.1), CORP/COEP, RFC 6265bis,
RFC 9111, RFC 6797, RFC 7617, RFC 9218, CHIPS.

## 1. Scope

Goal: the one loader niton uses for documents, subresources, `fetch()`,
XHR, workers and WebSocket handshakes ("main fetch" in the spec).

Not here: the JS `Request`/`Response`/`Headers` objects (bindings wrap the
filtered view only), service worker implementation, CSP matching
(web/csp), the HTML preload scanner, devtools UI, proxies/PAC, auth and
certificate-error UI.

## 2. Packages

| Package | Contents | Why |
|---|---|---|
| `web/origin` | Origin, Site, StorageKey, Resolver, same-origin/same-site, trustworthiness, Sec-Fetch-Site relation | No net/http dependency; shared by csp, storage, DOM, cookies. Under current package policy a new package needs no approval |
| `web/fetch` | Request, Response, Fetcher, redirects, tainting, referrer, Sec-Fetch-*, mixed content, ORB, COEP/CORP checks, decoding, glue | One state machine; splitting would export request internals |
| CORS tables and parsers, `PreflightCache` | files in `web/fetch` (or `web/fetch/internal/cors`); not a public subpackage | Reviewer decision; they are unit-testable either way |
| `web/csp` (later) | CSP3 | Plugs in through `Hooks` and `Request.CSP`; fetch never imports it |
| `net/hsts` | HSTS store, preload list, persistence | Reusable by non-browser clients; fetch sees `HSTSStore` |
| `net/httpencoding` | Content-Encoding chain (`Transport` with `KeepHeaders`) | Public package (sketch on be/sketch-httpencoding); fetch is its first user |
| mixed content | a file in `web/fetch` | Needs destination, client policy and the redirect loop |

## 3. Request, Response and net/http

Decision (unchanged): do not wrap `http.Request` or `http.Response`. Own
`Request` and `Response` carry Fetch's fields. An opaque filtered response
cannot honestly be an `http.Response`, and `http.Request` has no place for
initiator, destination or tainting. `Header = http.Header`.

**The seam is `Network.RoundTrip(*http.Request)`.** `Request.HTTPRequest`
builds the per-hop request. URL fidelity: Go parses and re-escapes
`URL.Path`, so a WHATWG URL with path `/a%2fb|c` would go out as
`/a/b%7Cc`. The builder therefore sets `URL.Opaque` to the serialized WHATWG
path plus `?query`, with `Path` and `RawQuery` empty, so `RequestURI()`
writes the bytes unchanged. Further cases:

- A path starting with `//` (`http://x//evil.example/p`): Go would re-read
  `//evil.example/p` as an authority and send `GET http://evil.example/p`
  with `Host: x`. For that case `Opaque = "//" + authority + path`, so the
  authority is the real one.
- Through a plain-http proxy the request line must be absolute-form
  (`GET http://x/p HTTP/1.1`); https uses CONNECT then origin-form.
- A target with SP or a CTL byte (0x00-0x20, 0x7F) is rejected by
  `HTTPRequest`; it would split the request line.
- net/http3 builds `:path` like Go's h2 transport (fixed on main): the
  scheme and authority prefix of the `//` case is stripped, so `:path` is
  the real `//evil.example/p`.

**Raw-socket seam test plan.** One table of targets (`%2f`, `|`, `%7C`, `;`,
`..%2f`, bare `?`, `?a=b%20c`, `//evil.example/p`, empty path, SP and
CTL rejects) is sent through h1 (plain TCP), h2 (TLS with a raw frame
reader) and h3 (the net/quic server-side test harness, or aioquic) to
servers that record the request line or `:path` and `:authority`. The proxy
case runs h1 only, against a recording proxy.

**Context accessors.** A `Network` must pick a connection pool from the
request, so `fetch` exports `PartitionFrom(ctx)`, `CredentialsFrom(ctx)`
and `UrgencyFrom(ctx)`; the cache mode is read by net/httpcache as today.
Credentials are part of the pool key: a socket that carried credentials
must not serve an anonymous request (and the reverse for client
certificates).

Per hop the transport must not follow redirects (fetch does: each hop
reruns CORS, mixed content, cookies, referrer), must not use a jar, and has
`DisableCompression`. HTTP/1.1 and HTTP/2 come from `http.Transport`
(ALPN); HTTP/3 from `net/http3.AltSvcTransport`. net/http3 sets
`resp.TLS` (fixed on main); it does not expose the remote address or
connection reuse, so those parts of `ConnInfo` for HTTP/3 come from an
optional `ConnStateSource` the Network implements.

With devtools enabled, a tee RoundTripper sits between `net/httpencoding`
and `net/httpcache` and copies each encoded body to the devtools sink, up
to its own cap. It never changes the response.

**Ownership and concurrency.** `Fetch` never mutates the caller's `Request`:
it works on a copy (redirect, tainting and referrer updates happen there;
`Request.ResponseTainting` is filled on the copy exposed to hooks).
`Fetcher` is goroutine-safe and its hooks run concurrently across fetches,
so they must be too. `Client` fields are fixed after construction; its policy
container is an atomic pointer replaced copy-on-write (`Client.SetPolicy`),
because `<meta>` CSP and referrer policy change it after the document
starts, and an in-flight request keeps the container it began with.
`Request`, `Response`, `Body` and `Header` are single-owner.
`Fetch` may be called again with the same `Request` only if its body is nil
or has a `Source`; `Callbacks.ProcessRedirect` and `ProcessResponse` run on
the calling goroutine, `ProcessEndOfBody` on the goroutine that reads the
body to EOF. Fetch ignores a caller-set `ResponseTainting` or
`OriginTainted`: both start at their zero values on its copy.
`InternalResponse.Body` is the decoded stream; there is no raw body field.
`Response.Close` always releases the connection and every layer (decoder,
cache tee), and is idempotent.

## 4. Modes, credentials, redirects

- **Modes.** `same-origin`: cross-origin URLs fail before the network.
  `no-cors`: methods GET/HEAD/POST, safelisted headers only, redirect mode
  must be `follow` (`Request.Validate` rejects otherwise). `cors`:
  cross-origin needs CORS headers. `navigate`: never opaque. `websocket`:
  handshake only; then `net/websocket`.
- **Credentials.** `omit` (the zero value): no cookies, auth or client
  certs; `Set-Cookie` ignored. `same-origin`: credentials only while the
  request is same-origin, recomputed per hop. `include`: always; CORS then
  rejects `Allow-Origin: *`.
- **Redirect modes.** `follow` (limit 20), `error`, `manual`
  (`opaqueredirect`).
- **Per hop:**
  - Only http(s) targets. Blocked ports fail. A cors redirect to a URL with
    userinfo fails.
  - **Method and body.** 301 or 302 with POST, or 303 with any method other
    than GET or HEAD, becomes GET: drop the body, and strip the request-body
    headers (`Content-Encoding`, `Content-Language`, `Content-Location`,
    `Content-Type`; `Content-Length` is regenerated). 307 and 308 keep method
    and body and need a replayable `Body.Source`, else fail.
  - **Tainted origin flag.** Set only when the location's origin differs
    from the current URL's origin and the request origin differs from the
    current URL's origin. A -> B sends `Origin: A` to B; only a further hop
    taints. `Request.Origin` stays. Once tainted it stays tainted, and the
    `Origin` header is `null`.
  - **Tainting only escalates** (basic < cors < opaque). A `data:` URL gets
    basic tainting and is fetched same-origin-style (no CORS check).
  - Drop `Authorization` on a cross-origin hop. Recompute `Referer` from
    the previous hop's referrer (section 7), cookies, Sec-Fetch-*.
  - Per-request `Callbacks.ProcessRedirect` runs before each hop is
    followed (navigation updates its pending document, runs COOP/CSP
    checks, and may stop).

## 5. Response tainting and filtered views

| Tainting | Type | Script sees |
|---|---|---|
| basic | basic | all headers except `Set-Cookie`, `Set-Cookie2` |
| cors | cors | CORS-safelisted headers plus `Access-Control-Expose-Headers` (`*` only without credentials) |
| opaque | opaque | status 0, no headers, no body |
| manual redirect | opaqueredirect | status 0, no headers, no body |

Bindings wrap only the filtered `Response` fields. Loaders (image decoder,
script executor) read `Response.Internal.Body`; no option is needed. The
guard that makes this safe is ORB (section 10): an opaque `Internal.Body`
is delivered only after ORB passes.

## 6. CORS and preflight

CORS check: `Access-Control-Allow-Origin` must equal the serialized request
origin (the tainted `null` included), or be `*` when credentials are not
`include`; `include` also needs `Allow-Credentials: true`.

**Origin header** (`OriginHeader`): sent when tainting is `cors`, or mode is
`websocket`. Otherwise, for a method other than GET or HEAD, it is sent too,
and in a non-cors mode the referrer-policy rules choose the *value*, not
whether it is sent: `no-referrer` gives `Origin: null`; the downgrade rule
(https origin to http URL, for the policies that downgrade) gives `null`;
`same-origin` with a cross-origin target gives `null`; else the serialized
origin. A tainted or opaque origin is `null`. A same-origin cors GET sends
none.

**Preflight** happens only for `UnsafeRequest` cors requests (fetch/XHR),
that are non-simple (non-safelisted method or header, streaming body) or
set `UseCORSPreflight` (upload listener). Browser-initiated cors loads
(`<script crossorigin>`, `<link crossorigin>`, fonts, `NewPotentialCORSRequest`)
never preflight. The `OPTIONS` carries `Origin`,
`Access-Control-Request-Method`, `-Headers` (sorted, lowercase, unique),
referrer per policy, no credentials. Pass: 2xx, CORS check, methods and
headers covered (`*` only without credentials; `Authorization` named
explicitly). A redirected preflight fails.

**Preflight cache:** key (partition key, request origin, URL, credentials
flag); value method and header sets; expiry `min(Max-Age,
Limits.PreflightMaxAge)`, default 5 s; 2048 entries, LRU, injectable clock.

## 7. Referrer-Policy

`DetermineReferrer(current, clientURL, target, policy)` implements Referrer
Policy 8.3. `Request.Referrer` is a `Referrer{Kind, URL}`: `ReferrerNone`
(the zero value, so a forgotten field sends nothing), the explicit sentinel
`ReferrerClient`, or `ReferrerURL`. **On redirect the new referrer is
computed from the previously computed referrer**, not from the client: an
origin-only referrer cannot grow back into the full URL. Credentials and
fragment are stripped; above 4096 bytes reduce to origin. Default policy
`strict-origin-when-cross-origin`. The policy may be replaced by the
redirect response's `Referrer-Policy`. Sources: request, client policy
container, `<meta>`, attribute, `rel=noreferrer`; last recognized token wins.

## 8. Sec-Fetch-* and Origin

Sent only to potentially trustworthy URLs. `Sec-Fetch-Dest` (`empty` for
the empty destination), `-Mode`, `-Site`, `-User` (`?1`, navigations).
**`Sec-Fetch-Site`** comes from `origin.RelateChain(initiator,
Request.BrowserInitiated, urlList)`: `none` when the browser initiated the
request, and that flag lives on the request so it survives redirects; else
same-origin, raised to same-site or cross-site by any hop (it never goes
back down). Zero relation is `RelInvalid`, never sent. All are forbidden
headers for script; fetch sets them last.

Navigation requests also send `Upgrade-Insecure-Requests: 1` (to
trustworthy URLs and for worker script fetches per spec), `Accept` per
destination, and the profile's `User-Agent` and `Accept-Language`
(`Options`). Script cannot override `User-Agent` for navigations.

## 9. Mixed content

The client's relevant bit is **`Client.ProhibitsMixedContent`** (Mixed
Content "prohibits mixed security contexts": true if the client or any
ancestor is potentially trustworthy), not `Client.Secure`: an http iframe
inside an https page must block. Trustworthiness of the *request URL* uses
`origin.IsPotentiallyTrustworthyURL` (about:blank, about:srcdoc, data: and
file: are trustworthy; loopback and `*.localhost` too).

- **Upgradeable:** image, audio, video destinations: rewritten to `https:`
  before sending; no fallback.
- **Blockable = not upgradeable:** every other destination, `ws:`, fetch.
- **upgrade-insecure-requests:** upgrades http/ws subresources and nested
  navigations, blockable ones included; not cross-origin top-level
  navigations. `BlockAllMixedContent` is legacy.
- **Order in main fetch:** upgrade-insecure-requests, mixed-content upgrade,
  **mixed-content block (before HSTS)**, CSP, then HSTS. HSTS is a
  network-layer step; if it ran first, an `http:` subresource would be
  silently upgraded and the mixed content never reported or blocked. Repeated
  per redirect hop.

Blocks are reported through `Hooks.Observe` (`Kind: "blocked"`).

## 10. ORB (Chromium v0.1 simplified)

Applies to cross-origin `no-cors` non-navigation requests. Sniff the first
1024 bytes with `net/mimesniff` (honor `nosniff`); block when the type is
HTML, XML or JSON (including `text/*` that parses as JSON after an optional
`)]}'`), or a 206 that starts like these. Differences from my first draft,
per review:

- **A block is a network error** (`ReasonORB`), not an empty opaque
  response, so the loader cannot tell and script gets a failure.
- **CORP does not exempt** a response from ORB; the two checks are
  independent.
- The JS-parse step (a `text/plain` response that parses as script) is
  deferred behind `Hooks.ORBScript`; without it such responses pass.

Fetch buffers here, and only here, to sniff.

## 11. COOP, COEP, CORP as data

`ParseCOOP/COEP/CORP` (RFC 8941 structured fields) return plain values.

- **CORP is checked only on opaque responses**, including under COEP
  (`CORPBlocked`). `same-site` is **schemeless** same-site, with the
  https-downgrade rule: block an http request origin loading an https
  response URL. It is not `Site` equality.
- **COEP:** `require-corp` blocks an opaque response with no CORP
  `cross-origin`; `credentialless` forces credentials `omit` on no-cors
  cross-origin requests instead. Nested navigation responses must carry COEP.
- **COOP:** parsed onto `InternalResponse`; navigation switches browsing
  context groups.

## 12. Bodies, streaming, abort

`Fetch` returns at headers; the body streams and holds the connection until
EOF or `Close`. Abort is `context.Context` only. Cancel before headers gives
`ReasonAborted`; after, `Read` returns the context error. `Body.Source`
makes request bodies replayable. `Keepalive` requests outlive the client
context (64 KiB cap). `Clone` tees through a bounded 8 MiB buffer; the slow
branch errors instead of growing memory.

**Form bodies.** `NewURLEncodedBody` encodes names and values in the
*document's* encoding (a `func(string) []byte`, with `&#NNNN;` for
unmappable runes). `NewMultipartBody` is hand-written: Go's `mime/multipart`
backslash-escapes `"` in names, HTML percent-encodes `"`, CR and LF
(`%22`, `%0D`, `%0A`), and servers parse the two differently.

## 13. Content-Encoding and bomb limits

Request `Accept-Encoding: gzip, deflate, br, zstd` (br and zstd over https
only). Decoding is `net/httpencoding.Transport` with `KeepHeaders`, over
the cache (stdlib gzip/flate, `compress/brotli`, `compress/zstd`). Chains decode last-listed first, at most 4; unknown coding
is a network error; `x-gzip` is gzip; `deflate` accepts zlib-wrapped and raw;
gzip allows concatenated members. zstd: window at most 8 MiB, no
dictionaries; brotli window at most 16 MiB; a chain declaring more than
24 MiB of windows in total fails (`MaxChainWindow`).

Limits: `MaxDecodedBytes` (default 1 GiB; documents lower) and
`MaxExpansion` (decoded/encoded above 1000 after the first 64 KiB). A
violation is `ReasonDecode` wrapping a `*httpencoding.DecodeError`, a read
error mid-stream. **Headers are kept as received**, `Content-Length` and
`Content-Encoding` included (what WPT checks). `InternalResponse.Body` is
decoded; there is no raw body field (see the devtools tee in section 3).
`Timing.EncodedSize` and `DecodedSize` come from the decoder.
`Timing.TransferSize` is Resource Timing's: 0 when the response came from
the cache (per Cache-Status), otherwise the header bytes plus the encoded
body bytes received from the network. A range response with a content coding
fails.

**Content-Disposition** is parsed to `InternalResponse.Disposition`
(`attachment`, `filename*` over `filename`, sanitized) for the download
decision, which navigation makes.

## 14. Cache (net/httpcache)

`httpcache.Transport` wraps `Network`. `CacheMode` is an alias of
`httpcache.Mode`, passed with `WithMode`; the partition key with
`WithPartition`. A reload forces `reload`; script-set conditional headers or
`Cache-Control: no-cache` follow the spec's `no-store`/`no-cache` mapping.
The stored body is the encoded wire body, decoded after the cache.
`Vary: Origin` is honored. The disk store has no cross-process lock: a
multi-process browser needs one network-process owner.

**Cache-Status.** `httpcache` appends its own `radlib` member to
`Cache-Status` (RFC 9211), always last. The filtered view must not show
script the cache's internals, so when `Options.Cache` is set Fetch removes
that member with `httpcache.CutCacheStatus(h, httpcache.CacheStatusName)`
from `Internal.Header` (and so from the filtered `Header`), leaving any
`radlib` member the origin server sent, and moves it into `Response.Cache`
(`Status`, `Detail`). Without a cache nothing is stripped.

## 15. Cookies (cookiejar.Context)

`CookieStore` uses `cookiejar.Context` and the jar's own method names
(`CookieHeader`, `SetCookieHeaders`), so `*cookiejar.Jar` is a `CookieStore`
with no adapter (a compile-time assertion in fetch.go checks it). It takes
the standard library `*url.URL`; fetch derives it from the WHATWG URL per hop.

| Context field | From |
|---|---|
| `CrossSite` | request's site not same as `Client.SiteForCookies` (opaque when any ancestor is cross-site) or `CrossSiteAncestor`; redirect hops included |
| `TopLevelNav` | `Request.TopLevelNav` |
| `UnsafeMethod` | method not GET/HEAD/OPTIONS/TRACE |
| `Partition` | `Client.TopLevelSite.Serialize()` (CHIPS) |
| `BlockUnpartitioned` | third-party-cookie setting and cross-site |
| `API` | false in fetch; true for `document.cookie` |

`Set-Cookie` is processed per hop (redirect and opaque responses too) and
hidden from filtered headers. `Client.SiteForCookies` and
`CrossSiteAncestor` are precomputed when the frame is created.

## 16. Partitioning and connection pool

Network isolation key = (top-level site, cross-site-ancestor bit) plus the
credentials flag for the pool. Applied to:

- HTTP cache and TLS session cache: top-level site and bit.
- Preflight cache and CHIPS cookies: top-level site.
- **Alt-Svc cache:** partitioned too, else one site's Alt-Svc responses
  steer another site's connections and leak that history.
- **Connection pool:** a bounded LRU map of lazily created `http.Transport`s
  keyed on (top-level site, cross-site bit, credentials). `MaxSockets` is 256
  in total and `MaxPerHost` 6 per host per partition; at the total cap, idle
  sockets in other partitions' transports are closed to make room.
  WebSockets are not counted. `MaxTransports` bounds the map. Cost: no h2
  coalescing across partitions, as in browsers; measure before tuning.
- Global: HSTS, DNS. Blob URLs are checked by storage key, not partitioned.

## 17. HSTS, certificates, authentication

**HSTS:** parse `Strict-Transport-Security`, ignore over http and for IP
hosts, persist, embedded preload list. `HSTSStore.Note` takes two flags:
the connection had no certificate errors (an excepted certificate must not
create a policy), and the response is same-site with the top-level site (a
third-party embed must not pin a host). Upgrade http to https and ws to wss
after mixed-content checks (section 9).

**Certificates:** a TLS verification failure becomes `ReasonCertificate`
with `NetworkError.Cert` (host, presented chain, cause, `HSTS` flag) for an
interstitial. `CertExceptionStore.Allowed(host, leafSHA256)` is consulted
only for non-HSTS hosts; on an HSTS host fetch never calls it, so no
exception can override. Exceptions are per host and per exact leaf.

**Authentication:** a 401/407 invokes `Hooks.Authenticate(AuthChallenge)`;
answers are stored in `AuthCache` by (partition, scheme, host, realm) and by
path prefix for preemptive Basic. URL userinfo seeds the cache for that
origin, is never carried to another origin on redirect, and is stripped from
`Referer`. Retry needs a replayable body. Stage 1: Basic and Digest;
`net/ntlm` for NTLM later. Negotiate is out of Stage 1, but the hook still
receives its challenge and can decline, which returns the 401 to the caller. `credentials: omit` disables
all of it.

## 18. Hooks: CSP and service workers

`BeforeRequest` and `AfterResponse` are the CSP seams, with `Request.CSP`
(nonce, parser metadata) typed instead of a map. `ServiceWorker` runs at
"handle fetch"; its result is validated against the request mode. Per-request
`Callbacks` are separate from `Hooks`: hooks are global and for policy,
callbacks are per request and for the navigation caller.

## 19. Non-network schemes and blobs

`data:` via `net/dataurl`: opaque origin, basic tainting. `blob:`: the entry is
**resolved when the request is created** (`Options.ResolveBlob` →
`Request.BlobEntry`), so `URL.revokeObjectURL` after `fetch()` does not break
the fetch. Access needs `Resolver.BlobAccessible(u, client.StorageKey)`:
net/bloburl keys entries on the serialized origin string, so every opaque
origin ("null") would collide; the storage-key check uses nonce identity and
the top-level site. `about:blank` is synthesized. `file:` only through an
optional hook. `ftp:` unsupported.

## 20. Conformance plan

Test server: the **real wptserve** where Python is available (a CI job),
plus a hermetic Go shim of the few handlers fetch tests rely on
(`inspect-headers`, `redirect`, `preflight`, `stash`) for CI without
Python. Cross-origin and cross-site hosts: `127.0.0.1`, `localhost` and
`*.test` through a custom `DialContext`; TLS via a test CA.

Runnable **without a JS engine** (scenario data, not scripts):

| WPT area | How |
|---|---|
| `referrer-policy` | Walk the generated scenario JSON; build the request, assert `Referer` |
| `mixed-content` | Scenario JSON; assert block or upgraded URL |
| `fetch/metadata` | Server echoes `Sec-Fetch-*`; assert |
| `fetch/content-encoding` | Moved to `net/httpencoding`; fetch keeps one integration test |
| `fetch/orb` | JSON/HTML/images; assert block or pass |
| `fetch/api` (part) | Hand-transcribed tables for cors, redirect, basic, credentials |
| CORP, COEP | Fetch part only |

Waiting:

- `cookies/samesite` and `partitioned-cookies` need iframes and
  `document.cookie`: unit-test the section 15 mapping meanwhile.
- COOP needs navigation; CSP and service workers need niton.
- **First JS milestone:** the `.any.js` fetch tests (the `fetch/api`
  directories run through the engine's `fetch` binding, on the same server).

Fuzz: `DetermineReferrer`, CORS header parsers, `FromHeader`,
`Origin.UnmarshalBinary`. A Chrome oracle settles ambiguous wire cases.

## 21. Open questions (remaining)

1. Own h2 client for real priorities: later, separate decision.
3. `MaxTransports` and the socket caps need measurement.
4. Whether `Request.Origin` should be dropped once `Client` is mandatory
   (kept per review).
5. Negotiate/Kerberos: later, after Stage 1.

## 22. Implementation order

1. **`web/origin`, whole package**, with real test tables: PSL cases,
   the IPC round trip, and fuzzing of `FromHeader` and `UnmarshalBinary`.
2. **`web/fetch` core:** the types, `HTTPRequest` with its seam tests, the
   redirect loop, tainting, Origin and Sec-Fetch headers, referrer, CORS and
   the preflight cache, cookie glue, and one default `Network`.
3. **Later branches:** mixed content, ORB, decoding, auth and certificates,
   the partitioned pool.

In parallel, add-only fixes in existing packages (both merged to main):

- `net/httpcache`: append its `Cache-Status` member per RFC 9211 instead of
  replacing the origin's field (`CutCacheStatus`).
- `net/http3`: strip the scheme and authority from `RequestURI()` when
  building `:path`, and set `resp.TLS`.
