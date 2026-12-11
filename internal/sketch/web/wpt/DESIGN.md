# web/wpt: shared web-platform-tests harness (sketch)

Status: API sketch, revised 2026-12-09 (US Central) after review. Stubs
panic with "unimplemented", except Fuzzy, Range, Expect.Matches and the
String methods, which work and have tests. Upstream behaviour quoted
below was checked against WPT master at 864e30c49c13 (fetched
2026-12-08 9:30 PM CST): `tools/wptrunner/wptrunner/executors/base.py`,
`wptrunner/wpttest.py`, `tools/manifest/item.py`, `sourcefile.py`.

## Purpose

Several packages already run WPT data, each its own way:

| Package | What | Provenance recorded |
|---|---|---|
| net/url | urltestdata, setters, toascii, percent-encoding JSON | none |
| net/dataurl | data-urls.json, base64.json | none |
| net/mimesniff | mime-types.json, generated-mime-types.json | none |
| web/html | tree-construction .dat files | testdata/tree/LICENSE.md (full BSD-3) |
| web/css/property | wpt.py extracts css/*/parsing; a failure-count budget | short note + link |
| web/css/selector | one test document, extracted selectors | short note + link |

None records the WPT commit, and each tracks known failures its own way.
Fetch, CSP, DOM, layout, image decoding and the JS engine will run
thousands of WPT tests, many of them reftests, some needing a server.
They need one way to pin and import, one manifest reader, one
expectation format, one reftest comparison and one test server:

1. `cmd/wptimport` copies a pinned subset and writes `WPT.pin`.
2. `Manifest` reads MANIFEST.json (v8), trimmed to the subset.
3. `Expectations`: a diffable text file of known failures, with reasons.
4. `Run` judges results; unexpected passes and stale lines fail.
5. `Renderer`, `Compare`, `Fuzzy`: reftests with wptrunner semantics.
6. `Subtest`, `Assert`: testharness.js tests transcribed into Go;
   `Engine`: the hook for running the real ones.
7. `server`: real wptserve or a hermetic Go shim behind one `Target`.

Test-only: nothing outside `_test.go` files may import it.

## Placement decision

**`web/wpt`** (public, Experimental), with `web/wpt/server`,
`web/wpt/cmd/wptimport` and `web/wpt/internal/wptfile`.

- `internal/wpt` fails one hard requirement: radui-go is a separate
  module and will run GPU reftests against the same WPT reftests and
  expectation format. Go forbids importing another module's internal/
  packages; a copy would fork the format.
- Public costs API surface. Mitigation: Experimental, a small
  read-mostly API, and the writers (manifest trimming, pin writing,
  expectation lines) kept in `web/wpt/internal/wptfile`, used only by
  wptimport and update mode.
- `web/` because WPT is the web platform's suite and most consumers are
  web/*. Not a new top-level `testing/` tree for one package.
- It imports `testing` (like `testing/fstest`) and `image/gfx` (merged).
  It does not import the unmerged display list, layout, DOM or JS
  engine; those plug in through `Renderer` and `Engine`.
- `server` is a subpackage so pixel-only consumers do not link net/http.

## Consumers and what each needs

| Consumer | Needs (from its DESIGN) | Harness parts |
|---|---|---|
| web/fetch, web/origin (fetch §20) | referrer-policy and mixed-content scenario data; fetch/metadata, content-encoding, orb; transcribed fetch/api tables; inspect-headers, redirect, preflight, stash; cross-site hosts; TLS; later `.any.js` via the engine | `security-features` extractor, ReadJSON, Testharness, server, Scripts |
| web/csp (§11) | `gen/` pages: 1,240 scenario rows + 974 upgrade-insecure-requests rows, policy from directory name and delivery; small inline tables hand-copied; single-policy pages with `.headers` / `pipe=header` and `{{host}}`/`{{ports}}` | `security-features` extractor, Testharness (rows as subtests), ReadFile for `.headers`, server substitutions |
| web/dom (§12) | dom/nodes transcribed to Go tables now, named after the WPT file; `Document-createElementNS.js` loaded as data; the whole `dom/` via JS later | Testharness, `js-literal` extractor, Scripts via Engine |
| script/js (§13) | its own test262 runner with an expected-failures file pinned to a test262 commit | not WPT; may reuse the expectation format (open question) |
| web/layout | css/* reftests, Ahem, 800x600 viewport, viewport-size meta | Reftests, Renderer (layout, paint, displaylist.Replay) |
| radui-go (GPU) | same reftests, own expectation file, small blanket Slack | Reftests with a GPU Renderer |
| image decoders, image/incremental (§9.5) | reftests whose test and reference contain no `<script>`, in css/css-images/image-orientation and the-img-element; until layout exists, decode the image and compare with an image reference; trickled bytes | Reftests + Filter (reads files via Suite.ReadFile), a decode-only Renderer, server `trickle` |
| font matching | css/css-fonts matching reftests, fonts/ support files (own licenses) | Reftests, license-extra |
| existing (url, dataurl, mimesniff, html, css) | optional migration | ReadJSON, Record |

Gaps found while reading the new sketches:

- DOM's Go `Listener` transcriptions need nothing extra, but tests that
  rely on `common.js` tree fixtures need that fixture rebuilt in Go per
  consumer; the harness does not model it.
- CSP's Chrome oracle (headless Chrome with `--host-resolver-rules`)
  lives outside this harness; the shim's host list matches what it uses.
- The image decode-only renderer can only answer for "one `<img>` on a
  blank page" tests; others it must return `ErrReftestWait`-like "not
  my kind" errors. Rather than a new status, the consumer's Filter
  excludes them up front so they are neither failures nor stale.
- No JS engine sketch defines testharness.js wiring yet; `Engine` is
  implemented where script/js meets web/dom and web/fetch bindings.

Existing tests are not rewritten here. They move when their data is
next refreshed (open question 4).

## API overview

Package `wpt`:

- Pin: `PinFile`, `Pin`, `ExtraLicense`, `Derived`, `ReadPin`,
  `Pin.Verify`.
- Manifest: `ManifestFile`, `ItemType` and `Type*`, `Item` (Refs,
  Fuzzy, Viewport, DPR, Timeout, Script, Testdriver...), `Ref`,
  `Relation`, `Timeout`, `FuzzyKey`, `FuzzyRule`, `ResolveFuzzy`,
  `Manifest` (`ReadManifest`, `Items`, `Lookup`, `Skipped`).
- Expectations: `Expect` (pass, fail, skip, crash, flaky), `Result`,
  `Expect.Matches`, `Key`/`KeyKind`, `Expectation`, `Expectations`
  (`ParseExpectations`, `Lookup`, `Fuzzy`, `Entries`, `WriteTo`).
- Running: `Suite` (`OpenSuite`, `LoadSuite`, `Verify`, `ReadFile`,
  `ReadJSON`), `Run` (`NewRun`, `Reftests`, `Testharness`, `Scripts`,
  `Record`), `RunOptions`, `UpdateEnv`, `ArtifactsEnv`.
- Reftests: `Renderer`, `RendererFunc`, `RenderRequest`, `Network`,
  `DefaultViewport`, `Range`, `Fuzzy` (`Equal`, `Widen`), `Slack`,
  `Diff`, `Compare`, `ReftestOptions`.
- Transcription: `Subtest`, `Assert`.
- JS hook: `Engine`, `Capabilities`, `ScriptRequest`, `HarnessResult`,
  `SubtestResult`.
- Errors: `ErrPin`, `ErrManifest`, `ErrExpectations`, `ErrLimit`,
  `ErrSizeMismatch`, `ErrNotOpaque`, `ErrReftestWait`; `*SyntaxError`
  unwraps to them. `Limits`, `DefaultLimits`.

Package `server` (this sketch): `Target`, `Connect`, `DefaultHosts`,
`NonexistentHosts`, `Port*`, `ExternalEnv`, `ExternalCAEnv`,
`ErrUnknownHost`. The shim API (`Start`, `Config`, `Handler`, `Stash`)
is design text below and lands with W4.

### Zero values fail closed

- `Fuzzy{}` is exact equality (wptrunner: no annotation or
  `((0,0),(0,0))`). `Slack{}` adds nothing.
- `Expect` zero is pass: an unlisted test must pass.
- `Result` zero is `ResultNone`: always an error, whatever the
  expectation; update mode never writes it.
- `Relation` zero is invalid; `KeyKind` zero is the test level.
- `Limits{}` means `DefaultLimits`. A negative field means no limit
  (DECISIONS.md, 2026-12-09, issue #108); enforcement must treat it so.
- `Pin{}` is invalid. `Target.DialContext` refuses unknown hosts.

## File formats

### Subset layout

```
<pkg>/testdata/wpt/
  WPT.pin           written by wptimport
  LICENSE.md        WPT's LICENSE.md, verbatim
  MANIFEST.json     trimmed v8 manifest
  fetch/api/...     files at their WPT paths
  *.scenarios.json  derived by an extractor (listed in the pin)
<pkg>/testdata/wpt-expect.txt
```

Files keep their WPT paths, so test URLs and references need no
rewriting. The root `.gitattributes` gets `**/testdata/wpt/** -text`
so Git never converts line endings (a CRLF checkout on Windows would
break the tree hash and the bytes the tests see); wptimport checks it.

Module size: testdata ships in the module zip every user of radlib-go
downloads. wptimport refuses a subset over 32 MiB (flag to raise), and
the pin records `files` and `bytes` so a review sees the cost. Total
WPT data in the module should stay under 64 MiB (open question 2).

### WPT.pin

Line based, `key value`, `#` comments, canonical order as below.

```
# web-platform-tests subset. Written by web/wpt/cmd/wptimport; do not edit.
repo https://github.com/web-platform-tests/wpt
commit 864e30c49c132e58cc0785d054332240f27f7d9c
date 2026-12-08
license BSD-3-Clause LICENSE.md
license-extra fonts OFL-1.1 fonts/LICENSE
path fetch/api/basic
path referrer-policy/gen/top.http-rp/no-referrer
exclude fetch/api/basic/keepalive.any.js
derived referrer-policy/gen/top.http-rp/no-referrer/fetch.http.html.scenarios.json referrer-policy/gen/top.http-rp/no-referrer/fetch.http.html security-features
files 214
bytes 1834221
tree 9d1e...64 hex digits
```

`commit` is 40 hex digits; paths are relative, slash separated, no
`..`, and pass the module zip rules (`module.CheckFilePath`,
re-implemented) with no case-folding collisions. `tree` is SHA-256
over (path, NUL, length, NUL, content) of every file but WPT.pin, in
byte order of path. `Suite.Verify` recomputes files, bytes and tree.

Licences: wptimport refuses a directory with its own licence (LICENSE*,
COPYING*, and the known ones: `fonts/`, `resources/webidl2/`) unless a
`license-extra` line covers it. Ahem is under `fonts/`.

### MANIFEST.json (trimmed)

Upstream v8 shape, keeping items under the pinned paths plus what they
reference:

```
{"items": {"reftest": {"css": {"x": {"a.html": [
   "<sha1>", ["/css/x/a.html",
              [["/css/x/a-ref.html", "=="]],
              {"fuzzy": [[["/css/x/a.html", "/css/x/a-ref.html", "=="],
                          [[0, 2], [0, 40]]],
                         [null, [[0, 1], [0, 5]]]],
               "timeout": "long", "viewport_size": "300x200"}]]}}},
  "testharness": {...}, "support": {...}},
 "url_base": "/", "version": 8}
```

Rules: version 8; each entry is a hash then one or more `[url, ...]`
tuples (a null url means the file path). Modelled types: testharness,
reftest, print-reftest, crashtest, visual, manual, support. Others
(test262, wdspec, conformancechecker, aamtest, spec, future types) are
skipped and counted in `Manifest.Skipped`, not rejected. Reftests need
1 to `MaxRefs` references with `==` or `!=`. A fuzzy key is null or the
full triple `[test_url, ref_url, relation]` (item.py asserts length 3);
ranges are ordered non-negative pairs. Extras kept: `timeout`,
`viewport_size` ("WxH"), `dpi`, `script_metadata`, `jsshell`,
`testdriver`, `testdriver_features`. Unknown extras are ignored.

wptimport streams the full upstream manifest (well over 64 MiB) with
its own `ImportLimits`; the trimmed output must fit `DefaultLimits`.

### Expectation file

One entry per line; `#` starts a comment; blank lines ignored.

```
# web/fetch expectations (CPU). Regenerate:
#   RADLIB_WPT_UPDATE=1 go test -run TestWPT ./web/fetch

fail /fetch/api/basic/request-head.any.html * -- HEAD body check not implemented
pass /fetch/api/basic/request-head.any.html "Fetch with HEAD" -- passes despite the * line
fail /fetch/api/basic/stream-response.any.html -- harness ERROR: ReadableStream missing
skip /fetch/api/basic/keepalive.any.html -- needs unload events (niton)
flaky /fetch/api/basic/timeout.any.html "slow body" -- TIMEOUT under -race
crash /css/x/huge-blur.html -- blur radius overflow, issue to file
fuzzy /css/x/a.html /css/x/a-ref.html 0-2;0-40 -- CPU AA differs from Chrome on the curve
fail /url/url-constructor.any.html "Parsing: <http://ex\tample/> against <about:blank>" -- IDNA gap
```

Status lines: `status SP test-url [SP subtest] SP "--" SP reason`.

- `status`: `pass`, `fail`, `skip`, `crash`, `flaky`. Reasons are
  required for all but `pass`.
- `test-url` starts with `/`, has no spaces (WPT URLs never do).
- No subtest: the test-level result. For a reftest or crashtest that
  is the result; for testharness it is the **harness status only**
  (OK/ERROR/TIMEOUT), as in wptrunner. It does not cover subtests.
- `*` (unquoted): the default for every subtest of the test without its
  own line. Otherwise the subtest is a Go-quoted string
  (`strconv.Quote`), so tabs, quotes and newlines round-trip.
- Lookup: exact subtest line, else `*`, else pass. Test level: exact
  line, else pass.
- Matching: `fail` accepts every non-pass result except CRASH; CRASH
  needs `crash`; `flaky` accepts anything but CRASH and never reports
  "unexpected pass". ResultNone matches nothing.
- `fuzzy test-url [ref-url] maxDiff;totalPixels -- reason`: a per-test
  override, ranges as `min-max` or `n`. With a ref URL it applies to
  comparisons against that reference; without, to all comparisons of
  the test. It is the first source of `ResolveFuzzy`, like wptrunner
  metadata's `fuzzy`.
- Canonical order: by test URL; fuzzy lines, test level, `*`, then
  subtests in byte order. Duplicate keys are errors.
- The actual status of a `fail` is logged, not stored, so flaky
  timeouts do not churn the file.

Why not wptrunner's `.ini` metadata: one file per test across a tree is
hard to review in one diff and needs an ini dialect with conditionals.
We have one platform per file (CPU, GPU) and no conditionals yet.

## Flows

### Import

1. Clone WPT; check out the commit (from the pin when re-pinning). Get
   its MANIFEST.json (`./wpt manifest`, Python, or the release asset).
2. `go run .../web/wpt/cmd/wptimport -wpt ~/src/wpt -manifest
   ~/src/wpt/MANIFEST.json -out testdata/wpt [-extract ...] path...`
   (or `-repin`). It refuses a dirty checkout, bad paths, unlisted
   licences and oversize subsets; copies paths, references and META
   script dependencies; runs extractors; writes manifest and pin.
3. `RADLIB_WPT_UPDATE=1 go test -run TestWPT ./pkg`; replace `new:`
   reasons; review the diff.

Extractors (fetch §20, CSP §11, DOM §12): the security-features gen/
pages (referrer-policy, mixed-content, upgrade-insecure-requests,
content-security-policy) carry their scenarios as a JSON literal in
`TestCase([...])`; `security-features` writes each page's array as
`<page>.scenarios.json`. The policy and delivery come from the
directory names, which the consumer parses. `js-literal` does the same
for a named array in a `.js` data file. Both accept JSON syntax only;
a page they cannot parse fails the import.

### Run

`NewRun` parses the expectation file (missing: empty). For each result:

| Expectation | Result PASS | Not pass (not CRASH) | CRASH | NONE |
|---|---|---|---|---|
| pass (listed or not) | ok | **error** | **error** | **error** |
| fail | **error**: unexpected pass | ok, logged | **error** | **error** |
| crash | **error** | **error** | ok | **error** |
| flaky | ok | ok | **error** | **error** |
| skip | not run (t.Skip) | | | |

At cleanup: stale entries fail the test (test not in the manifest, or a
subtest not reported by a test that ran); tests the run did not reach
(`-run`, Filter) are not judged; any reached entry whose reason starts
`new:` fails. `Record` and `Testharness` fail when their test URL is
not in the manifest. A summary line gives the counts.

Go subtest names are the test URL without the leading `/`; each `/` is
a `-run` level, so `-run 'TestWPT/fetch/api/basic/'` selects a
directory. WPT subtests nest one level below (spaces become `_`).

### Reftests

Ported from wptrunner (`ReftestTest.from_manifest` and the executor's
`run_test` DFS):

- Graph: each `==` reference is an alternative child of the test. The
  `!=` references m1..mn form one chain, X != m1, m1 != test,
  test != m2, m2 != test, ..., test != mn, where X is the `==` child it
  hangs under (one copy under each), or the test itself when there is
  no `==`. So: any match, and all mismatches.
- DFS: pop a (left, right, relation) edge; compare; if it passes and
  right has children, push them; if it passes at a leaf, the test
  passes. If the stack empties, FAIL.
- References' own `rel=match` links are not followed: wptrunner builds
  reference nodes with no references of their own. (This closes the
  old "ref chains" question: we match upstream.)
- Each edge: `ResolveFuzzy(left, right, rel, overrides, left.Fuzzy)`
  (overrides from the expectation file; keys full, then ref-only, then
  null; first source with a match wins), widened by the blanket
  `Slack`, then `Fuzzy.Equal`. Upstream builds every node but the
  root without manifest fuzzy, so only edges leaving the root test use
  the item's rules; the rest use the overrides or exact. We match it.

`Fuzzy.Equal` is `check_pass` exactly: zero fuzzy → identical only;
else equal = (pixels == 0 && minPixels == 0) || (maxDiff == 0 &&
minDiff == 0) || (both in range). Table test: `fuzzy_test.go`.

`Compare` uses R, G, B only (wptrunner converts to RGB), and requires
every pixel of both images opaque (else `ErrNotOpaque`, ERROR), so
premultiplied storage cannot hide differences. Different sizes are
ERROR (`ErrSizeMismatch`): our renderers have no excuse; upstream only
logs it. A render that is not exactly viewport x DPR is also ERROR.

Viewport: `Item.Viewport` (viewport-size meta), else the options',
else 800x600; DPR from device-pixel-ratio. `reftest-wait`: a renderer
without script returns `ErrReftestWait` → NOTRUN (counts as fail, so
the file must say `fail`). Each Render gets the test's timeout in ctx.

Cache (wptrunner caches hashes per URL too): SHA-256 of each
screenshot by (URL, viewport, DPR); equal hashes are identical without
touching pixels. Pixels are kept only for URLs that more than one
remaining test needs, LRU within `MaxCacheBytes` (256 MiB); evicted
images are re-rendered. Failing comparisons write PNGs to
`RADLIB_WPT_ARTIFACTS` when set.

`displaylist.Compare` (MaxDelta/EdgeDelta/MaxFraction) answers "does
the GPU agree with the oracle" and stays in the display list; WPT
verdicts use this package's metric.

### Testharness transcription

`Run.Testharness(url, subtests...)`: each `Subtest` runs as a Go
subtest; a failed `Assert` records FAIL and stops the subtest
(recovered private panic), like testharness.js. `t.Errorf` is not used
for asserts, because an expected failure must not fail the Go test.
Asserts never panic on their inputs: non-comparable values in `Equal`
are a FAIL with a message. Data-driven subtests copy the name the .js
generator would produce, so the keys survive the switch to the engine.

### JS engine hook

`Engine.Capabilities()` lists globals and testdriver support; `Scripts`
runs only the items those cover (others are neither run nor judged).
`RunTestharness` gets a `ScriptRequest` with the item, FS, base URL and
a `Network` (a `server.Target` satisfies it). Results go through the
same judging, so a transcribed test can be swapped for the real one
with no expectation change. Timeouts: 10 s or 60 s times
`TimeoutMultiplier`, through ctx.

### Update

`RADLIB_WPT_UPDATE=1` (env var: a flag would break `go test ./...` in
packages that do not import this one). Mismatches are collected, not
reported. At cleanup the file is rewritten atomically: unexpected
failures become `fail`/`crash` with reason `new: <first line>`,
unexpected passes and stale entries are removed, kept reasons and the
header stay, unreached tests' entries stay. If the file changed, the
Go test fails once with a summary, so an update run is never green.
The `new:` reasons then fail normal runs until replaced (CI rejects
them: that was open question 3, now decided).

## Test server

The shim is part of the harness (`web/wpt/server`) because fetch,
origin, CSP and images all need it and its hosts must match the
manifest. Real wptserve stays the reference, following
`internal/interop` conventions (Python not built, env var gates it):

```
./wpt serve &          # in a WPT checkout at the commit in WPT.pin
RADLIB_WPTSERVE=127.0.0.1 RADLIB_WPTSERVE_CA=$PWD/tools/certs/cacert.pem \
  go test -run TestWPT ./web/fetch
```

- `Connect(t, root)`: the real server when `RADLIB_WPTSERVE` is set,
  else the shim (W4; until then it skips).
- Hosts: `web-platform.test` and `not-web-platform.test`, each with
  www, www1, www2, `xn--n8j6ds53lwwkrqhv28a`, `xn--lve-6lad`; plus
  `127.0.0.1` and `localhost`. `nonexistent.*` fails like NXDOMAIN.
  `DialContext` maps the rest to loopback and refuses anything else.
- Ports: two each for http and https; ws and wss on their own ports
  as in wptserve (8888/8889 on the real server), opened by the shim
  only once a WebSocket handler exists (`Port` returns 0 until then).
- TLS: the shim makes an in-memory ECDSA P-256 CA per start.

Shim (W4) design: static files with `.headers` sidecars; pipes
`header`, `status`, `sub`, `trickle`, `slice`; substitution in `.sub.`
files and `pipe=sub`: `{{host}}`, `{{domains[name]}}`,
`{{hosts[alt][name]}}` and `{{hosts[][name]}}`, `{{ports[scheme][i]}}`,
`{{location[host|port|scheme|path|query|server]}}`, `{{GET[name]}}`,
`{{headers[name]}}`, `{{uuid()}}`; not `{{file_hash()}}` or
`{{fs_path()}}` (501). Go handlers at the WPT .py paths, first
inspect-headers, redirect, preflight, stash-put, stash-take,
`/common/redirect.py`; unknown .py paths give 501. The stash is
take-once per (path, key), bounded (10,000 entries) even as a zero
value; request bodies are bounded (16 MiB).

## Limits

`DefaultLimits`: manifest 64 MiB / 200,000 items; expectation file
8 MiB, lines 64 KiB; JSON resource 64 MiB; vendored file 16 MiB;
64 references per reftest; image 4096x4096; reftest pixel cache
256 MiB. Readers return `ErrLimit` (inside `*SyntaxError` where a
position is known). Import side: `wptfile.ImportLimits` (manifest
1 GiB streamed, subset 32 MiB).

## Milestones

| # | Work | Size |
|---|---|---|
| W1 | Pin, manifest reader, expectations, Run with Record/Testharness, ReadJSON; migrate net/dataurl as the first user; README rows | S |
| W2 | wptimport: streaming trim, tree hash, path and licence checks, extractors | S-M |
| W3 | Compare, Reftests graph and DFS, cache; synthetic-surface tests | S |
| W4 | server shim with the fetch handlers; Connect; fetch §20 and CSP gen/ tests | M |
| W5 | Engine wiring when script/js and web/dom bindings land | S |

## Open questions

1. Sharing a subset with radui-go: re-import with the same WPT.pin
   (identical tree hash, duplicated files), or export an `embed.FS`
   from a radlib package such as `web/layout/wpttest`?
2. Module size budget: 64 MiB of WPT data across the module, or less?
   Reftest-heavy layout subsets will grow fastest.
3. Per-platform expectations (a CPU result differing on arm64 from
   float rounding): one file per platform, or a condition column?
   Deferred until a real case appears.
4. Migrate net/url, net/dataurl, net/mimesniff and web/html into
   `testdata/wpt/` subsets on next refresh, or all at once?
5. script/js's test262 expected-failures file: reuse this format
   (different keys, same statuses and update mode) or keep its own?
6. `server` versus a WPT-specific name; kept because the import path
   already says wpt.

Verification items: none outstanding for wptrunner semantics; the
fuzzy key shape, `check_pass`, the reftest graph and DFS, item types
and statuses were checked at 864e30c49c13. Re-check when the pin moves
far.

## Pick-up notes (work paused by Josh, 2026-12-09 5:45 AM CST)

- **Done:** API sketch (this file, stubs, package docs, Examples), fuzzy table tests; independent review (approve with changes), all 20 findings handled; wptrunner semantics checked against WPT master 864e30c49c13. Sent to the Library Manager for approval 2026-12-09 5:35 AM CST; no answer yet.
- **Review status:** sketch reviewed once; Library Manager review pending.
- **Next:** on approval, implement on be/wpt in milestone order: manifest reader and pin, expectation file, Fuzzy/Compare and the reftest runner over a test Renderer, wptimport, then server (Target, Connect) and the Engine hook.
- **Open questions:** listed in "Open questions" above and in the approval request (vendored subset shared with radui-go, module size budget, per-platform expectations, migrating existing WPT tests, test262 format, `server` name).
