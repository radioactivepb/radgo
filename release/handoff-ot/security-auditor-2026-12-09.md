# Security auditor handoff

> Saved to the repo by PM from Josh's copy, Dec 9 3:40 PM CT. Files cited under /mnt/project-files/ were never pushed and are not in the repo except where noted: release/sec-pre-v040-pass.md (also on branch `sec/pre-v040-pass`), release/sec-7z-probes/, release/dwg-provenance.md.

Written 2026-12-09 about 3:05 PM CT by the security auditor (Claude Fable 5.2).
radlib-go main was a2911a8 when this was written. Nothing of mine is half
done or unpushed. My only branch is `sec/pre-v040-pass` (e602c51, one report
file, safe to delete after reading).

## 1. Findings from the pre-v0.4.0 security pass

Full report: `/mnt/project-files/release/sec-pre-v040-pass.md` (same file on
branch `sec/pre-v040-pass`). Found on radlib-go main d0fd91a.

| # | Severity | Package | Problem | State now |
|---|---|---|---|---|
| F1 | High | archive/sevenzip | A 2.5 KB .7z made `NewReader` allocate 1.8 GiB (header counts unbounded) | **Fixed and verified** on main 92e8527. Worst peak now about 347 MiB at default limits. |
| F2 | High | image/webp | `DecodeAll` has no total across frames: 1.9 KB file, 3.2 GiB | Fix branch `au/image-webp-exif` (b02f575) **is merged** to main. **Not re-verified by me.** |
| F3 | Medium | web/html | Tokenizer is quadratic on several inputs | Fix branch `au/web-html-css` (9f3890c) **is merged**. **Not re-verified by me.** |
| F4 | Medium | web/html | No depth cap; `Render` overflows the stack at about 10 MB of `<div>` | Same branch, merged (`Parser.MaxDepth`, default 512). **Not re-verified by me.** |
| F5 | Low | image webp/apng/gifanim | `DefaultMaxPixels` is 2^28 | Josh handed this to the other team. No action from us. |
| F6 | Low | auth/jwt | `Parser.Required` accepted a `null` claim | A fix (c375b4a) is on main. Not separately verified by me. |

7z probe sources, ready to run: `/mnt/project-files/release/sec-7z-probes/`
(edit the `replace` line in `go.mod`; one test hard-codes a testdata path).

## 2. Group D pre-merge security review (new-package branches)

Checked against radlib-go main 4f8f816. All of these are API sketches: the
function bodies are stubs, so nothing parses hostile input yet.

- **Do not merge `sketch/fetch-origin` (95265f8).** `web/origin` is already
  implemented on main; this branch holds the old stub (38 panics) and
  conflicts on `origin.go` and `origin_test.go`. Its `web/fetch` is an older
  draft of `be/fetch-core`. Close it.
- `be/httpencoding` (add6564) and `be/sketch-httpencoding` (bc017e3) hold the
  same package with identical files. add6564 is the newer one. Merge only
  that; close the other.
- No security blocker: `be/fetch-core` (727ca16), `be/httpencoding`,
  `sketch/web-csp` (a206e05), `sketch/web-dom` (13b76de), `sketch/jsonc`
  (4a85799), `sketch/jsonpatch` (cf31f36, also adds `encoding/jsonpointer`),
  `sketch/msgpack` (ab1a846), `sketch/image-ico-bmp-incremental` (f316f24),
  `sketch/glob` (73507ca).
- Should fix before or at merge: exported functions panic when called
  (`be/httpencoding` has 11, including `Transport.RoundTrip`), so each
  package doc must say "unimplemented" up front and nothing on main may
  import them. `be/fetch-core` has no tests for its header rule tables, its
  WPT-derived test data has no licence file beside it, and its docs name
  three symbols that do not exist.
- The size, depth and count limits in these packages are declared constants
  only. Nothing enforces them yet.

## 3. DWG branch provenance (`feat/dwg`, 6ce2a21)

Report: `/mnt/project-files/release/dwg-provenance.md`.

- **Verdict: clean-room.** No sign of derivation from LibreDWG. The branch
  differs from LibreDWG exactly where the ODA spec is vague, uses none of
  LibreDWG's names, and its tests carry the ODA spec's worked examples.
- **Not merged, and must not be until Josh answers one question:** did he
  upload the ODA spec PDF into that writer session on Dec 8 around 3:15 PM CT?
- **Unverified item:** the lineweight codes (`lwIndex`, with 29, 30, 31 for
  ByLayer, ByBlock, Default) match LibreDWG's table although the code says
  they come from no source. Keep them marked unverified until the AutoCAD
  calibration files confirm them, then cite that test.
- The page citations in `PROVENANCE.md` were not checked against the PDF
  (opendesign.com is blocked from the cloud container).
- **I have read LibreDWG source and the removed DWG writer.** This auditor
  session must never write or fix DWG code. Anyone who continues the DWG
  writer must be a session that has seen neither.

## 4. Next security steps for the incoming team

1. Re-verify F2, F3 and F4 on current main (the fixes merged after my last
   check): the WebP animation bomb, the tokenizer timing at 1x and 4x input,
   and deep `<div>` nesting through Parse, Render, Text, Clone and selector
   queries. Measure live heap and time, not just "no crash".
2. Get Josh's answer on the ODA PDF, then decide the `feat/dwg` merge.
3. When any group D package gets real code, give it a full security review
   before it leaves experimental: fuzzing, bomb probes for every count and
   allocation site, and for `text/glob` a pattern blow-up probe.
4. `govulncheck` could not run here (vuln.go.dev is blocked). Run it from a
   machine with access. The module has no dependencies, so only the Go
   standard library version matters.
5. Known test-timing failures under `-race` that are not security issues:
   `doc/markdown TestPathological`, `web/css TestLinearBlocks`.

## 5. Working notes

- Probe from a scratch module with a `replace` line pointing at a detached
  worktree; never inside the clone. Run one test per process and measure
  `runtime.MemStats`.
- No `/usr/bin/time` in the container. The default `grep` is ugrep; use
  `/usr/bin/grep`.
