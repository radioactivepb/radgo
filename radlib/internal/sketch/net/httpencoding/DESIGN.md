# net/httpencoding design (API sketch, revision 3, 2026-12-09)

Status: sketch, approved by the Library Manager with the fetch changes in
section 8. Revision 3 adds the browser and WPT evidence (section 10) and
changes four decisions to match it. The package doc (`doc.go`) and godoc
are the reference for behaviour; this file records why. `ParseCodings`,
the errors and the limit checks work; decoding panics "unimplemented".

## 1. Purpose and placement

Decode HTTP content codings (RFC 9110 8.4) for any Go client, with bomb
limits that fail closed: `Transport` (an `http.RoundTripper`) and
`NewReader` (any `io.Reader`). Never encodes; Transfer-Encoding is
net/http's job; Compression Dictionary Transport is later (section 11).

`net/httpencoding`, public. The fetch sketch said "promote to
`net/httpencoding` if a second user appears"; a plain `http.Client` is
that user (net/http decodes only gzip, no limits). Depends on stdlib
flate/zlib plus `compress/brotli` and `compress/zstd`. It does not import
`net/httpcache`; they meet as RoundTrippers.

## 2. API

| Identifier | Role |
|---|---|
| `Transport{Base, AcceptEncoding, KeepHeaders, RejectUnknown, Limits}` | RoundTripper |
| `Reader` (`Read`, `Close`, `Codings`, `EncodedBytes`, `DecodedBytes`), `NewReader` | decoder |
| `Stats`, `WithStats(ctx, *Stats)` | per-request report |
| `ParseCodings(h)` | Content-Encoding to a normalized list |
| `Limits{MaxDecodedBytes, MaxExpansion}` and `Default*`, `ExpansionGrace` | bomb limits |
| `MaxCodings`, `MaxZstdWindow`, `MaxBrotliWindow`, `MaxChainWindow`, `MaxDrain` | fixed limits |
| `Gzip`, `Deflate`, `Brotli`, `Zstd` | names |
| `ErrUnsupported`, `ErrTooManyCodings`, `ErrPartial`, `ErrCorrupt`, `ErrTooLarge` (+ `ErrExpansion`, `ErrWindow`), `DecodeError` | errors |

Errors follow API.md: `httpencoding:` sentinels; `ErrExpansion` and
`ErrWindow` also match `ErrTooLarge`. A `*DecodeError` unwraps to the
sentinel and the codec's error. Base and wire errors pass unwrapped.

Stats: `http.Client` wraps `resp.Body` when `Client.Timeout` is set
(`cancelTimerBody`), so asserting `*Reader` is unreliable. A `*Stats` in
the request context is per request and survives wrapping. Fetch calls
RoundTrip itself and may hold the `*Reader`.

## 3. Decode pipeline

1. `ParseCodings`: split, trim, lower case; `x-gzip` is gzip; `identity`
   and empty members dropped. More than 4 is `ErrTooManyCodings`.
2. Any unsupported coding: the whole body passes through raw (section 5).
3. Stages are built last-listed first. Each peeks one byte: no input
   means empty output, no error, for every coding (`compress/brotli`
   would call an empty stream corrupt).
4. Stages:
   - gzip: parse the header, inflate raw DEFLATE, skip the 8-byte trailer
     unchecked, ignore the rest. One member only (section 10).
   - deflate: inflate as zlib; if that fails before any output within the
     first 1000 bytes, replay those bytes as raw DEFLATE (Chromium's
     rule; bounded replay buffer). Trailing bytes ignored.
   - br: `compress/brotli`; RFC 7932 caps the window at 16 MiB and large
     windows are rejected. WBITS is peeked to charge `MaxChainWindow`.
     Runs in a goroutine behind `io.Pipe`. Trailing bytes ignored.
   - zstd: window at most 8 MiB, no dictionaries. Uses the reader
     option `compress/zstd.ReaderOptions.MaxWindow` (`zstd.HTTPMaxWindow`,
     8 MiB; merged to main in 4c912e3). Single-segment frames count their content size as the
     window (WPT's `big.window.zst` is one). Trailing non-frame bytes are
     `ErrCorrupt`, as in both browsers.
5. Counters apply `Limits` to every stage's output and count wire bytes.
   The wire counter records the first non-EOF wire error; `Read` returns
   it unwrapped ahead of any codec error it caused.
6. After the outermost stream ends, drain up to `MaxDrain` (64 KiB) to
   reach the wire's EOF, which is when net/http fills `Trailer` and
   httpcache stores. Past that: `io.EOF` without trailers or entry.

Memory per response: zstd about 2 x window + 256 KiB (16.25 MiB), brotli
16 MiB, gzip/deflate about 40 KiB. `MaxChainWindow` (24 MiB of declared
windows) admits br + zstd (about 33 MiB) and rejects e.g. four br stages
(64 MiB). `MaxCodings` stays 4; the window cap bounds memory.

Close: zstd's release returns history to a shared pool and gzip/flate
are single-goroutine, so `Close` only sets an atomic flag and closes the
wire. Teardown runs under the Reader's mutex: by `Close` if `TryLock`
succeeds, else by the running `Read` before it returns.

## 4. Limits

Names match `web/fetch.Limits`. Zero means the default; a negative
value means no limit, for trusted servers only (DECISIONS.md 2026-12-09,
#108). Enforcement must treat a negative field as no limit.

- `MaxDecodedBytes`, 1 GiB, per stage (empty DEFLATE blocks can hide
  work in a middle stage).
- `MaxExpansion`, 1000, checked as `out/MaxExpansion > wire` (no
  overflow) once a stage has output `ExpansionGrace` bytes.
- `ExpansionGrace` is **64 MiB**, not 64 KiB (changed in revision 3).
  WPT's `big-br-body` decodes 27,000,000 bytes from 49 (551,000:1) and
  `big-zstd-body` from 2509 bytes (10,761:1); both must pass, and
  neither browser has a ratio limit. The ratio now cuts bombs short
  between 64 MiB and 1 GiB.

## 5. Accept-Encoding and responses

- Caller-set Accept-Encoding: pass through untouched (net/http's rule).
- Range: send `identity` (Fetch). A 206 with a coding is `ErrPartial`.
- Default: `gzip, deflate, br, zstd` on https/wss, `gzip, deflate`
  otherwise (both browsers keep br/zstd off cleartext). Explicit lists
  apply to every scheme and allow only the four names and `identity`.
- HEAD gets the GET value, as browsers send; net/http skips it for nginx
  trac #358 (fixed 2013). No-body responses (101, 204, 304, HEAD,
  `NoBody`) are untouched in both header modes.
- **Unknown codings pass through raw by default** (changed in revision
  3): the Fetch Standard says "if codings are not supported, then return
  bytes", Chromium returns the raw body, Firefox skips the coding.
  `RejectUnknown` makes it `ErrUnsupported`. Fetch leaves it false.
- `identity` in a chain is dropped; Chromium instead passes the whole
  body raw. `x-deflate` (Firefox only) is unknown here.
- A known coding we did not advertise (br or zstd over http, or one left
  out of `AcceptEncoding`) counts as unsupported: raw by default, failure
  with `RejectUnknown`. gzip and deflate always count as advertised.
  Firefox does exactly this (`IsAcceptableEncoding`); Chromium fails such
  responses (`ContentEncodingsValid`), which is our `RejectUnknown`
  behaviour. Neither browser decodes them.
- `resp.Uncompressed` from a base that decoded: wrap for counts only.

Header modes: `KeepHeaders` false (default) deletes Content-Encoding and
Content-Length like net/http, safe for code that trusts or forwards them.
True keeps them as received (Fetch, WPT). Both set `ContentLength = -1`
and `Uncompressed = true`.

## 6. Cache interaction (net/httpcache)

```
caller (http.Client or web/fetch)
  |  decoded body, Stats
httpencoding.Transport   sets Accept-Encoding, decodes, limits
  |  encoded body, headers as received
httpcache.Transport      Vary, validation, stores encoded bytes
  |
http.Transport / fetch Network   DisableCompression: true
```

- Vary: Accept-Encoding works: we set the header before the cache.
- 304 merges: `updateHeaders` already skips Content-Encoding and
  Content-Length, so stored headers match the stored encoded body.
- `MaxEntryBytes` and `Meta.BodySize` count encoded bytes; every hit
  decodes again, under the limits (poisoned entries gain nothing).
- `teeBody` stores on EOF, which the bounded drain reaches.
- Cache above decode would store bytes its stored Content-Encoding
  misdescribes. Rejected.

## 7. Tests planned

- Vectors: RFC 1950/1951/1952 (stored, fixed, dynamic blocks, header
  fields), the `.br`/`.zst`/`.raw` pairs in `compress/*/testdata`.
- WPT `fetch/content-encoding` (section 10), as data against a Go shim,
  plus a gated run against wptserve.
- Browser-derived cases: second gzip member ignored; bad gzip CRC
  accepted; trailing junk after gzip/deflate/br ignored and after zstd
  rejected; raw deflate with a zlib-looking start; unknown coding raw;
  empty body for each coding and chain.
- Bombs: 10 GB of zeros in each coding; nested gzip of empty blocks;
  zstd window 9 MiB, 16 MiB single-segment and 128 MiB; ratio either
  side of 1000 after 64 MiB; `MaxDecodedBytes` at N and N+1; br + br is
  `ErrWindow`. Bounded heap each time.
- Transport: per-scheme Accept-Encoding, caller-set pass-through, Range,
  206, no-body cases, header modes, trailers, drain at 64 KiB and
  64 KiB + 1, short Content-Length gives the wire error, Stats through
  `Client.Timeout` and redirects, `RejectUnknown`.
- Concurrency: Close during Read for each coding under `-race`; no
  brotli goroutine left.
- httpcache: hits decode stored bodies, 304 keeps Content-Encoding.
- Fuzz `NewReader` over chains, 30-60 s per target.

## 8. Fetch interaction

`&httpencoding.Transport{Base: cache.Wrap(network), KeepHeaders: true,
Limits: ...}` with fetch's `MaxDecodedBytes` and `MaxExpansion`.

Changes to web/fetch's DESIGN (approved as the "three fetch changes";
revision 3 adds the last three bullets):

- Section 2: `web/fetch/internal/decode` becomes `net/httpencoding`.
- Section 13: `ReasonDecode` wraps `*httpencoding.DecodeError`. Drop
  `InternalResponse.Raw`; with devtools on, a tee RoundTripper between
  httpencoding and httpcache copies encoded bodies to devtools (the
  cache misses no-store, Range, oversized and POST bodies). Wording for
  section 3: "With devtools enabled, a tee RoundTripper sits between
  `net/httpencoding` and `net/httpcache` and copies each encoded body to
  the devtools sink, up to its own cap. It never changes the response."
- Timing: `EncodedSize`/`DecodedSize` from `Stats`; `TransferSize` from
  Cache-Status (0 on a hit). Body info's content encoding (`""`,
  `multiple`, `@unknown` or the coding) comes from `Stats.Codings`.
- "unknown coding is a network error" becomes "unknown codings return
  the body undecoded" (Fetch's handle content codings).
- "gzip allows concatenated members" becomes "only the first gzip
  member is decoded; the rest is ignored".
- "1000x after the first 64 KiB" becomes "after the first 64 MiB", and
  "chains declaring more than 24 MiB of windows fail".

## 9. Decisions settled after review (revision 4)

- **Truncated streams** that end cleanly (chunked or h2 end, no
  Content-Length) are `ErrCorrupt` wrapping `io.ErrUnexpectedEOF`, after
  the data decoded so far. The Fetch Standard's handle content codings
  returns failure when "decoding results in an error", and HTTP's codings
  define a truncated stream as an error. Chromium and Firefox (unless
  `network.http.enforce-framing.http`) are lenient; we follow the spec
  and fail closed, since a silently short body is worse for a library.
  WPT has no test either way.
- **Unadvertised codings**: see section 5 (Firefox's rule, Chromium's with
  `RejectUnknown`).
- **Caller-set Accept-Encoding** keeps request and response untouched.
  net/http's transport decodes only when it set the header itself
  (`requestedGzip`, `src/net/http/transport.go`, go1.24.7); proxies rely
  on getting the raw body. Browsers do not apply: script cannot set the
  header (forbidden request header).

## 10. Evidence (checked 2026-12-09)

Sources read: WPT at commit 23075b0cdb0eddac0af9e66eea004877ddc7d614
(`fetch/content-encoding/`), Chromium `main` (via the GitHub mirror,
`raw.githubusercontent.com/chromium/chromium/main/...`), Firefox `main`
(`raw.githubusercontent.com/mozilla-firefox/firefox/main/...`), Fetch
Standard `fetch.bs` on `whatwg/fetch` main. The GitHub API and searchfox
were not used (API blocked here); line numbers are from those fetches.

**WPT `fetch/content-encoding`** has gzip, br and zstd directories, no
deflate. Tests: a body that is "not actually gzip/br/zstd" resolves
headers and rejects every body method with TypeError
(`*/bad-*-body*.any.js`); 10,500- and 27,000,000-byte bodies decode
(`*-body*.any.js`, `big-*-body.https.any.js`); `big.window.zst`, a
single-segment frame with a 16 MiB content size, must reject
(`big-window-zstd-body.tentative.https.any.js`); navigation tests. All
fixtures are single gzip members with no trailing bytes. **Nothing tests
trailing data, unknown codings, chains, empty bodies or truncation.**

**Fetch Standard** (`fetch.bs`, "handle content codings"): "If codings
are not supported, then return bytes"; otherwise decode, "failure" on a
decoding error. HTTP-network fetch appends `Accept-Encoding: identity`
for Range requests.

**Chromium**
- `net/filter/filter_source_stream.cc` `GetContentEncodingTypes`: an
  unknown coding, or `identity`, anywhere in the list makes the whole
  body pass through raw, no error ("it is expected that user will see
  malformed / garbage response"). `x-gzip` is gzip; lower-cased.
- `net/url_request/url_request_http_job.cc` `SetUpSourceStream`: more
  than `kMaxNestedSourceStreamDepth` (10) codings fails.
- `net/http/http_network_transaction.cc` `ContentEncodingsValid`: a known
  coding not in the sent Accept-Encoding fails with
  `ERR_CONTENT_DECODING_FAILED` (redirects exempt); unknown codings are
  not rejected; `HttpUtil::ParseContentEncoding` fails on `"=;*`.
- `net/filter/gzip_source_stream.cc`: one member; after the 8 trailer
  bytes (not checked) state `STATE_IGNORING_EXTRA_BYTES` discards the
  rest. deflate tries zlib, and on an error before output within
  `kMaxZlibHeaderSniffBytes` (1000) inserts a dummy zlib header and
  replays as raw.
- `net/filter/brotli_source_stream.cc`: after
  `BROTLI_DECODER_RESULT_SUCCESS` remaining input is consumed and dropped.
- `net/filter/zstd_source_stream.cc`: `ZSTD_d_windowLogMax` 23 (8 MiB),
  `ERR_ZSTD_WINDOW_SIZE_TOO_BIG`; trailing bytes go to
  `ZSTD_decompressStream` (junk errors); a frame cut off at EOF only
  marks a histogram status, no error.
- Empty input never reaches `FilterData`, so it yields an empty body.

**Firefox**
- `netwerk/protocol/http/HttpBaseChannel.cpp`
  `DoApplyContentConversionsInternal`: unknown codings are skipped and
  the rest still decoded ("we *should* return NS_ERROR_UNEXPECTED here,
  but that will break sites"); past 16 codings the rest are ignored.
- `netwerk/protocol/http/nsHttpHandler.cpp` `IsAcceptableEncoding`: a
  coding is decoded only if listed for the scheme's Accept-Encoding,
  except gzip, deflate, x-gzip, x-deflate (always).
- `netwerk/streamconv/converters/nsHTTPCompressConv.cpp`: gzip is one
  member (raw inflate after `check_header`; after `Z_STREAM_END` later
  data is discarded as "metadata or padding"; CRC not checked); truncated
  gzip fails only with `network.http.enforce-framing.http`. deflate tries
  zlib, on `Z_DATA_ERROR` retries once with a dummy header. brotli
  ignores input after SUCCESS. zstd `ZSTD_d_windowLogMax` 23; all input
  is decoded as frames, so trailing junk fails.

**Settled.** Trailing bytes: ignored after gzip (including further
members), deflate and br; zstd strict. Both engines agree. Unknown
codings: never an error in the spec or either engine; we follow the spec
and Chromium (whole body raw) by default, with `RejectUnknown` to opt out.

## 11. Compression Dictionary Transport (RFC 9842): later

`dcb` and `dcz` are unsupported in v1 (so passed through raw).
`compress/zstd` has `ParseDCZHeader`, `DCZWindowLog` and
`NewReaderDict`; `compress/brotli` has no shared-dictionary decoder. A
later add-only `Transport` field would take:

```go
type DictionaryProvider interface {
	Available(req *http.Request) (hash [32]byte, id string, ok bool)
	Dictionary(hash [32]byte) ([]byte, bool)
}
```

Recording `Use-As-Dictionary` belongs with the cache (partitioned, plus
`Vary: Available-Dictionary`), so the interface is not frozen now. dcz
windows reach 128 MiB, so `MaxChainWindow` may become a `Limits` field.

## 12. Open questions

No evidence either way on these:

1. Should a cache hit that fails to decode delete the entry? It needs a
   hook between httpencoding and httpcache; v1 leaves the entry.
2. Should `MaxChainWindow` become a `Limits` field (dcz needs up to
   128 MiB windows)? Only when dcz lands.

## 13. Status (resumed 2026-12-09)

- Sketch approved by the Library Manager, including the revision-3
  changes (unknown codings raw with `RejectUnknown`, first gzip member
  only, `ExpansionGrace` 64 MiB). Section 9 settles the remaining
  evidence-backed questions.
- Implementation on `be/httpencoding`, on top of main (which has the zstd window option, 4c912e3).
