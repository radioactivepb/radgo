# web/wpt: shared web-platform-tests harness (sketch)

Status: API sketch, 2026-12-08 9:30 PM CST. Stubs panic with
"unimplemented". Nothing imports it yet.

## Purpose

Several packages already run WPT data, each its own way:

| Package | What | Provenance recorded |
|---|---|---|
| net/url | urltestdata, setters, toascii, percent-encoding JSON | none |
| net/dataurl | data-urls.json, base64.json | none |
| net/mimesniff | mime-types.json, generated-mime-types.json | none |
| web/html | tree-construction .dat files | testdata/tree/LICENSE.md (full BSD-3 text) |
| web/css/property | wpt.py extracts css/*/parsing into a .json.gz; a failure-count budget | LICENSE (short note + link) |
| web/css/selector | one test document, extracted selectors | LICENSE (short note + link) |

None records the WPT commit. Each test loads its own JSON and tracks
known failures in its own way (a budget constant, a skip list). That
was fine for data files. The coming work is different: fetch, CSP, DOM,
layout and the JS engine will run thousands of WPT tests, many
reftests, some needing a server. They need one way to pin and import a
subset, one manifest reader, one expectation format, one reftest
comparison and one test server.

This package gives that:

1. `cmd/wptimport` copies a pinned subset and writes `WPT.pin`.
2. `Manifest` reads WPT's MANIFEST.json (v8), trimmed to the subset.
3. `Expectations` is a diffable text file of known failures and skips.
4. `Run` judges results against it; unexpected passes and stale lines
   fail the Go test; `RADLIB_WPT_UPDATE=1` rewrites the file.
5. `Renderer` + `Compare` + `Fuzzy` run reftests with WPT semantics.
6. `Subtest` + `Assert` transcribe testharness.js tests into Go;
   `Engine` lets the JS engine run the real ones later.
7. `server` is a hermetic Go stand-in for wptserve.

## Placement decision

Chosen: **`web/wpt`** (public, Experimental), with `web/wpt/server` and
`web/wpt/cmd/wptimport`.

- `internal/wpt` was the default for test-only code. It fails one hard
  requirement: radui-go is a separate module and will run GPU reftests
  against the same WPT reftests with the same expectation format.
  Go forbids importing another module's internal/ packages. Copying
  the harness into radui-go would fork the format.
- A public package costs API surface. Mitigation: Experimental status,
  stated in the package doc; the API is small; consumers are both our
  own repos.
- `web/` because WPT is the web platform's suite and the main
  consumers are web/*. Image decoders and fonts use it too; that is
  fine, they test web-facing behaviour.
- Not a top-level `testing/` tree: the repo has none, and one package
  does not justify it.
- It imports `testing` from a non-test package, like `testing/fstest`
  does. It imports `image/gfx` (merged) for `*gfx.Surface`. It does not
  import the unmerged display list, layout or JS engine; those plug in
  through `Renderer` and `Engine`.
- The server is a subpackage so that pixel-only consumers (layout,
  radui) do not link net/http and crypto/tls.

## Consumers and what each needs

| Consumer | Needs | Uses |
|---|---|---|
| web/fetch, web/origin | fetch DESIGN section 20: scenario JSON (referrer-policy, mixed-content), fetch/metadata, content-encoding, orb, hand-transcribed fetch/api tables; inspect-headers, redirect, preflight, stash; cross-origin and cross-site hosts; TLS | Suite.ReadJSON, Testharness, server.Connect, Scripts later for `.any.js` |
| web/csp | policy parsing and matching first (transcribed), then header-driven tests needing a server (`.headers`, `pipe=header`) and report collection | Testharness, server (.headers, pipes, a report handler) |
| web/dom | dom/nodes tests are testharness.js; transcribe the pure ones now, run the rest via Engine | Testharness, Scripts |
| web/layout | css/* reftests, Ahem font, 800x600 viewport | Reftests, Renderer (layout, paint, displaylist.Replay) |
| radui-go (GPU) | the same reftests, its own expectation file, a small justified Slack | Reftests with a GPU Renderer |
| image decoders | image reftests (css/css-images, html/semantics/embedded-content/the-img-element); incremental decode needs bytes trickled | Reftests, server pipe=trickle/slice |
| font matching | css/css-fonts matching reftests, fonts/ support files | Reftests, Suite.FS for font loading |
| JS engine | testharness.js, testharnessreport.js, the same expectation keys | Engine, Scripts |
| existing (url, dataurl, mimesniff, html, css) | nothing new; optional migration | ReadJSON, Record |

Existing tests are not rewritten by this change. They move when their
data is next refreshed: the JSON goes into `testdata/wpt/` with a pin,
and per-case loops become `Testharness` subtests or `Record` calls.
`web/css/property` keeps `wpt.py` (it derives data, it does not copy
tests) but should record the commit in its LICENSE note.

## API overview

Package `wpt`:

- Files: `PinFile`, `ManifestFile`; `Pin` (`ReadPin`, `WriteTo`,
  `Verify`).
- Manifest: `ItemType` and `Type*`, `Item`, `Ref`, `Relation`
  (`Match`, `Mismatch`), `Timeout`, `FuzzyRule`, `Item.FuzzyFor`,
  `Manifest` (`ReadManifest`, `Items`, `Lookup`, `Trim`, `WriteTo`).
- Expectations: `Expect` (`ExpectPass` zero, `ExpectFail`,
  `ExpectSkip`), `Result` (`ResultNone` zero = failure, then wptrunner's
  statuses), `Expectation`, `Expectations` (`ParseExpectations`,
  `Lookup`, `Set`, `Delete`, `Entries`, `WriteTo`).
- Running: `Suite` (`OpenSuite`, `LoadSuite`, `Verify`, `ReadFile`,
  `ReadJSON`), `Run` (`NewRun`, `Reftests`, `Testharness`, `Scripts`,
  `Record`), `RunOptions`, `Update`, `UpdateEnv`, `ArtifactsEnv`.
- Reftests: `Renderer`, `RendererFunc`, `RenderRequest`,
  `DefaultViewport`, `Range`, `Fuzzy` (`Equal`, `Widen`), `Slack`,
  `Diff`, `Compare`, `DiffImage`, `ReftestOptions`.
- Transcription: `Subtest`, `Assert` (`Equal`, `NotEqual`, `True`,
  `False`, `ApproxEqual`, `ArrayEqual`, `Throws`, `Unreached`,
  `Precondition`, `T`).
- JS hook: `Engine`, `ScriptRequest`, `HarnessResult`,
  `SubtestResult`.
- Errors: `ErrPin`, `ErrManifest`, `ErrExpectations`, `ErrLimit`,
  `ErrSizeMismatch`, `ErrRefCycle`; `*SyntaxError` (file, line) unwraps
  to them. `Limits` / `DefaultLimits`.

Package `wpt/server`: `Target` (interface), `Server` (`Start`, `Close`,
the Target methods, `Stash`), `Config`, `Handler`, `DefaultHandlers`,
`Stash` (`Put`, `Take`), `Connect`, `DefaultHosts`, `Port*`,
`ExternalEnv`, `ExternalCAEnv`, `ErrUnknownHost`, `ErrClosed`.

### Zero values fail closed

- `Fuzzy{}` is exact equality, WPT's default. Never "anything".
- `Slack{}` adds nothing.
- `Expect` zero is pass: an unlisted test must pass.
- `Result` zero is `ResultNone`, a failure: a path that forgets to
  record cannot pass.
- `Relation` zero is invalid; the reader never produces it.
- `Limits{}` means `DefaultLimits`; limits cannot be switched off.
- `Pin{}` is invalid; `server.Config{}` without Root fails `Start`.
- `server.Target.DialContext` refuses hosts outside its list, so a test
  never reaches the real network.

## File formats

### Subset layout

```
<pkg>/testdata/wpt/
  WPT.pin           written by wptimport
  LICENSE.md        WPT's LICENSE.md, verbatim
  MANIFEST.json     trimmed v8 manifest
  fetch/api/...     files at their WPT paths
<pkg>/testdata/wpt-expect.txt
```

Files keep their WPT paths so that test URLs, references and support
paths need no rewriting. The license is WPT's own file, verbatim, which
satisfies BSD-3 clause 1 more plainly than today's short notes. A
subset per consumer package keeps `go test ./web/fetch` hermetic and
small; shared support files (testharness.js, fonts/Ahem.ttf) are
duplicated, which is acceptable at their size.

### WPT.pin

Line based, `key value`, `#` comments. Canonical order as below.

```
# web-platform-tests subset. Written by web/wpt/cmd/wptimport; do not edit.
repo https://github.com/web-platform-tests/wpt
commit 3f1c9b0d6a4e2f8b7c5d1e0a9b8c7d6e5f4a3b2c
date 2026-12-01
license BSD-3-Clause LICENSE.md
path fetch/api/basic
path fetch/api/resources
path url/resources/urltestdata.json
exclude fetch/api/basic/keepalive.any.js
tree 9d1e...64 hex digits
```

`commit` must be 40 hex digits. `path` and `exclude` are relative,
slash separated, no `..`. `tree` is SHA-256 over (path, NUL, length,
NUL, content) of every vendored file except WPT.pin, in byte order of
path. `Suite.Verify` recomputes it so a hand edit to a vendored file
fails CI; fixes go upstream or into an expectation.

### MANIFEST.json (trimmed)

The upstream v8 shape, keeping only items under the pinned paths plus
everything they reference:

```
{"items": {"reftest": {"css": {"x": {"a.html": [
   "<sha1>", ["/css/x/a.html",
              [["/css/x/a-ref.html", "=="]],
              {"fuzzy": [[null, [[0, 2], [0, 40]]]], "timeout": "long"}]]}}},
  "testharness": {...}, "support": {...}},
 "url_base": "/", "version": 8}
```

Reader rules: version must be 8; known item types only; each entry is a
hash then one or more `[url, ...]` tuples (several for variants); a
null url means the file path. Reftests need at least one reference with
`==` or `!=`. Fuzzy entries are `[key, [[minDiff, maxDiff], [minPx,
maxPx]]]` with a null key (all references) or a key naming one
reference and relation; ranges must be ordered and non-negative.
Testharness extras kept: `timeout`, `script_metadata`, `jsshell`,
`testdriver`. Unknown extras are ignored, unknown item types rejected.

### Expectation file

One entry per line; `#` starts a comment line; blank lines ignored.

```
# web/fetch expectations (CPU). Regenerate:
#   RADLIB_WPT_UPDATE=1 go test -run TestWPT ./web/fetch

fail /fetch/api/basic/request-head.any.html -- HEAD body check not implemented
pass /fetch/api/basic/request-head.any.html "Fetch with HEAD" -- passes despite the test-level fail
skip /fetch/api/basic/keepalive.any.html -- needs unload events (niton)
fail /url/url-constructor.any.html "Parsing: <http://ex\tample/> against <about:blank>" -- IDNA gap, see net/idna
```

Grammar: `status SP test-url [SP quoted-subtest] [SP "--" SP reason]`.

- `status` is `pass`, `fail` or `skip`.
- `test-url` starts with `/`, has no spaces (WPT URLs never do).
- The subtest name is always a Go-quoted string (`strconv.Quote`), so
  tabs, quotes and newlines in WPT subtest names round-trip. No subtest
  means the line is test-level.
- `fail` and `skip` need a reason; `pass` lines exist only to override a
  test-level entry for one subtest.
- Lookup: exact subtest entry, else test-level entry, else pass.
- Canonical order: by test URL, test-level first, then subtest names in
  byte order; one entry per (test, subtest). Duplicates are errors.
- `fail` covers every non-pass result (FAIL, ERROR, TIMEOUT, NOTRUN,
  PRECONDITION_FAILED, CRASH). The actual status is logged, not stored;
  storing it would churn the file on flaky timeouts.

Why not wptrunner's `.ini` metadata: one file per test across a
directory tree is hard to review in one diff and needs a parser for an
ini dialect with conditionals. We have one platform matrix per file
(CPU, GPU) and no conditionals yet. A converter can come later if we
ever share expectations with wpt.fyi.

## Flows

### Import

1. Clone WPT, check out the commit (from the existing pin when
   re-pinning). Get its MANIFEST.json: `./wpt manifest` (Python) or the
   release asset for that commit.
2. `go run .../web/wpt/cmd/wptimport -wpt ~/src/wpt -manifest
   ~/src/wpt/MANIFEST.json -out testdata/wpt path...` (or `-repin`).
   It refuses a dirty checkout, copies the paths, follows references
   and META script dependencies through the manifest, copies
   LICENSE.md, writes the trimmed manifest and WPT.pin, and removes
   files no longer in the subset.
3. `RADLIB_WPT_UPDATE=1 go test -run TestWPT ./pkg`, then review the
   expectation diff and replace the generated reasons.

The tool is a Go program (stdlib only, runs git through os/exec), not a
script per package, so every consumer imports the same way. It is the
one place Python may be involved (the manifest), at import time only.

### Run

`NewRun` parses the expectation file (missing file: empty, so every
test must pass). For each test or subtest result, `Run` compares with
the expectation:

| Expectation | Result pass | Result not pass |
|---|---|---|
| pass (listed or missing) | ok | **error**: unexpected FAIL, with message |
| fail | **error**: unexpected pass, remove the entry | ok, logged |
| skip | not run (t.Skip) | not run |

At cleanup it reports stale entries: test not in the manifest (always),
or a subtest not reported by a test that did run. Tests the run did not
reach (`-run`, Filter, -short) are not judged. A summary line is
logged: counts of pass, expected fail, skip.

Reftests: each test URL is a Go subtest; images are rendered once per
URL per Run. For each reference the applicable fuzzy rule (widened by
the renderer's Slack) decides "equal". Pass = (no match refs, or any
match ref equal and its own chain passing) and every mismatch ref not
equal. Chains deeper than MaxRefDepth or looping are ERROR. On failure,
if `RADLIB_WPT_ARTIFACTS` is set, test.png, ref.png and diff.png go
there.

Comparison: WPT's metric, max per-channel difference and count of
differing pixels, on the stored premultiplied BGRA values (equal to
straight RGBA on the opaque white background renderers must use).
`displaylist.Compare` (MaxDelta/EdgeDelta/MaxFraction) answers another
question, "does the GPU agree with the oracle", and stays in the
display list. radui-go may check both: WPT verdict via this package,
oracle agreement via the display list.

Testharness transcription: `Run.Testharness(url, subtests...)` maps
each `Subtest` to `t.Run(name)`. A failed `Assert` stops the subtest
like testharness.js (private panic, recovered), records FAIL with the
message, and the Run judges it. Go's own `t.Errorf` is not used for
assert failures, because an expected failure must not fail the Go test.
Data-driven tests load JSON with `Suite.ReadJSON` and build subtests
whose names copy the generator in the .js file (for urltestdata:
`"Parsing: <input> against <base>"`), so the same names come out when
the engine later runs the real file. The test URL must exist in the
manifest, so a transcription notices when upstream deletes its test.

JS engine hook: `Engine.RunTestharness` returns the harness status and
subtest results. `Run.Scripts` feeds them through the same judging, so
switching a test from transcription to the engine changes no
expectation line. Timeouts come from the manifest (10 s or 60 s) times
`RunOptions.TimeoutMultiplier`, enforced through ctx. `testdriver`
tests are skipped until an engine supports automation.

### Update

`RADLIB_WPT_UPDATE=1` (env var, not a flag: a flag registered by this
package would break `go test ./...` in packages that do not import it).
In update mode mismatches are logged, not errors. At cleanup the Run
rewrites its file: unexpected failures become `fail` with reason
`new: <first line of message>`, unexpected passes are removed, stale
entries are removed, reasons of unchanged entries are kept, header
comments are kept. Entries for tests the run did not reach are kept
untouched, so a filtered run does not delete them. The write is a
temporary file and rename. A reviewer must replace `new:` reasons;
open question whether a test should reject them in CI.

## Test server

Decision: the Go shim lives here as `web/wpt/server`, because fetch,
origin, CSP and image decoding all need it and its URLs and hosts must
agree with the manifest's. It follows `internal/interop` conventions
for the real tool: the Python server is not part of the build, and
tests use it only when an env var names it.

- `server.Connect(t, root)` returns a `Target`: the real wptserve when
  `RADLIB_WPTSERVE=127.0.0.1` (started with `./wpt serve` in a checkout
  at the pin; CA from `RADLIB_WPTSERVE_CA=<wpt>/tools/certs/cacert.pem`),
  otherwise the shim, started on the subset and closed at cleanup.
- Hosts: WPT's `web-platform.test` and `not-web-platform.test` with
  their www/www1/www2/IDN subdomains, plus `127.0.0.1` and
  `localhost`. `Target.DialContext` maps each to loopback and refuses
  anything else, so no /etc/hosts edit and no network.
- Ports: two each for http and https (ws/wss on the same listeners),
  ephemeral for the shim, WPT defaults for the real server; tests read
  them via `Target.Port` and `{{ports[...]}}` substitution, never
  hard-code them.
- TLS: the shim makes an in-memory ECDSA P-256 CA per Start;
  `Target.RootCAs` hands it to the client under test.
- Shim features: static files with `.headers` sidecars, `.sub.`
  substitution, pipes `header`, `status`, `sub`, `trickle`, `slice`
  (trickle serves incremental image decoding), and Go `Handler`s at
  the WPT .py paths. First handlers: inspect-headers, redirect,
  preflight, stash-put/take, /common/redirect.py. Unknown .py paths
  give 501 so gaps are loud. Request bodies and stash size are bounded.
- Real wptserve stays the reference: a CI job with Python runs the same
  tests against it; a test that passes on the shim and fails on the
  real server means the shim is wrong.

README addition when implemented (internal/interop/README.md style):

```
./wpt serve &          # in a WPT checkout at the commit in WPT.pin
RADLIB_WPTSERVE=127.0.0.1 RADLIB_WPTSERVE_CA=$PWD/tools/certs/cacert.pem \
  go test -run TestWPT ./web/fetch
```

## Limits

Inputs come from the repo but are bounded anyway (`DefaultLimits`):
manifest 64 MiB and 200,000 items; expectation file 8 MiB, lines
64 KiB; JSON resource 64 MiB; vendored file 16 MiB; reference chain
depth 8; rendered image 4096x4096. Readers return `ErrLimit` (inside
`*SyntaxError` where a position is known).

## Milestones

| # | Work | Size |
|---|---|---|
| W1 | Pin, manifest reader, expectations, Run with Record/Testharness, ReadJSON; migrate net/dataurl as the first user | S |
| W2 | wptimport, tree hash, Verify | S |
| W3 | Compare, Fuzzy, Reftests with chains; tests with synthetic surfaces | S |
| W4 | server shim with the fetch handlers; Connect; fetch section 20 tests | M |
| W5 | Engine wiring when the JS engine lands | S |

## Open questions

1. Fuzzy key shape and the "identical always passes" rule: check
   `tools/manifest/item.py` and wptrunner's reftest code at the pinned
   commit before W3. Same for match alternation versus chain
   conjunction when a reference has both kinds.
2. Sharing a subset with radui-go: re-import with the same WPT.pin in
   radui-go (identical tree hash, duplicated files), or export an
   `embed.FS` from a radlib package such as `web/layout/wpttest`? The
   first keeps binaries clean; the second avoids duplication.
3. Should CI reject `new:` reasons left by update mode?
4. Ahem and other fonts under WPT `fonts/` have their own licenses;
   wptimport should copy any LICENSE next to a copied file and the pin
   should list extra licenses.
5. Per-platform expectations (e.g. a CPU result that differs on arm64
   because of float rounding): one file per platform, or a condition
   column? Deferred until a real case appears.
6. Migrating net/url, net/dataurl, net/mimesniff and web/html into
   `testdata/wpt/` subsets: worth it for the recorded commit alone, but
   each is a churn diff. Do it on next refresh, or all at once?
7. Package name `server` versus something WPT-specific (`wptserve`
   would suggest the real thing). Kept generic because the import path
   already says wpt.
