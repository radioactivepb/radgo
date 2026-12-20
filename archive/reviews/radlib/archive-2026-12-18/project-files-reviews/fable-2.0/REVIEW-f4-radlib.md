# Review: radlib-go F4 fix branches

- **Status:** Done (review complete; both branches need changes)
- **Role and task:** engineer-reviewer, Fable 5.2 (claude-fable-5-2). Review `origin/fix/f4-doc` (cb2a379) and `origin/fix/f4-img-font` (0eae1c7) against `origin/v2` (b960936b). Authored by engineer-senior on Opus 5.5.
- **Date:** 2026-12-17

## Verdict

| Branch | Verdict | Blockers |
| --- | --- | --- |
| `fix/f4-doc` | **Changes required** | 2 (#396 sibling path, #386 sibling path) |
| `fix/f4-img-font` | **Changes required** | 1 (#388 sibling path) |

Everything else in both branches holds: 18 of the 21 issues are closed against the variants I tried, there is no regression in the existing suites, and no exported API changed.

## Blockers

### B1. `fix/f4-img-font`, #388: gradient stops are still resolved n x n through an `href` alias

`image/svg/paint.go:440-442` (`gradientBase`), `c.stops` at `:566`.

`gradMemo` is keyed by the gradient element a shape references. When n gradients each `href` one base gradient that holds the stops, every one of them calls `c.stops(base)` again and keeps its own copy.

Trigger: one `<linearGradient id="g">` with n `<stop/>`, then n times `<linearGradient id="gi" href="#g"/><rect fill="url(#gi)" .../>`.

| n | file | `ParseString` | allocated |
| --- | --- | --- | --- |
| 1000 | 90 KB | 0.79 s | 401 MiB |
| 2000 | 182 KB | 3.06 s | 1,613 MiB |
| 4000 | 366 KB | 12.3 s | 6,474 MiB |

This is the same cost as the issue reports (n=2000: 3.2 s, 1,607 MiB) from a file under twice the size.

Fix: memoize the stops per stop-bearing element, not only per referencing element. For example a `map[*Element][]Stop` consulted inside `c.stops` (or in the loop at `:441`), so every chain that ends at the same gradient shares one slice. Add the alias trigger to `TestGradientStopsShared`.

### B2. `fix/f4-doc`, #396: a direct font dictionary in an ExtGState `/Font` is still loaded on every `gs`

`doc/pdf/interp.go:933`: `in.gs.font = in.r.cachedFont(a[0], in.ps)`.

`cachedFont` caches only when its argument is a `Ref` (`doc/pdf/fontcache.go:5-17`), so a direct dictionary in `/ExtGState<</G1<</Font[<<...>> 1]>>>>` pays the whole font load on each `gs`. The new `in.direct` cache covers only the `Tf` path.

Trigger: the issue's Type0 font with `/W[0 65535 500 ...]` (8 ranges) placed directly in the ExtGState `/Font` array, content `/G1 gs` repeated 200 times. A 2,423-byte PDF took **2.3 s** in `Page.Chars` (the issue: 2.4 KB = 3 s). The same font through a form XObject's resources and `Tf` took 15 ms, so the `Tf` path is closed.

Fix: move the identity-keyed lookup into a helper (for example `in.directFont(d Dict) *font`) and use it at `:933` when `a[0]` is a `Dict`. Add the `gs` trigger to `TestDirectFontLoadedOnce`.

### B3. `fix/f4-doc`, #386: the page tree walk is still quadratic in time when `/Kids` is reached through distinct references

`doc/pdf/page.go:247-264`.

`seenKids` is keyed by the reference written in the node (`d["Kids"].(Ref)`). If every node names a different object that is itself just a reference to the one shared array (`N 0 obj 2 0 R endobj`), no key repeats, and each of the n nodes scans all m kids at `:255`. Memory is now bounded (nothing is pushed twice), but time is n x m.

Trigger: n nodes `<</Type/Pages/Kids (3+n+i) 0 R>>`, n objects `2 0 R`, object 2 an array of the n nodes.

| n | file | `NumPages` |
| --- | --- | --- |
| 2000 | 240 KB | 0.17 s |
| 4000 | 482 KB | 0.62 s |
| 8000 | 978 KB | 2.43 s |

Profile: 91% in `loadPages`, 78% in the `seen` map lookups. The objects are about 120 bytes each uncompressed and compress well in an object stream, so n=80,000 (about 4 minutes) fits in a small file.

Fix: either key `seenKids` by the last reference of the chain (the object that holds the array), or bound the scan with a budget of kid entries examined for the whole walk (a small multiple of `maxPages` plus the object count is ample for real files). The budget is the safer of the two since it does not depend on how the alias is built. Add the alias trigger to `TestPageTreeSharedKids` with a time or work assertion.

The DECISIONS line for #386 ("the stack is bounded by the file") is accurate; it should also state the time bound once this is fixed.

## Should fix (not blocking)

- **#381 DECISIONS wording** (`DECISIONS.md:351` on `fix/f4-img-font`; `font/sfnt/kern.go:89`). "Work and memory are linear in the GPOS table" is not accurate. Distinct PairPos format 1 subtables may overlap (each reads its pair-set offsets from the records that follow it), so K distinct subtables each validate up to 65,535 pair sets. Measured: K=5400, 265 KB font, `Parse` 0.60 s. This is bounded by the 16-bit offsets (roughly 1.5 to 2 s at worst with Extension lookups), so I do not block on it, but the line should say "bounded" with the real figure, or `pairPosValid` should charge pair sets to a budget.
- **#387 doc wording.** "The text of one character code is at most 32 characters" (`doc/pdf/doc.go`, README): a 127-byte ligature glyph name (`a_a_..._a`) gives 64 characters. Bounded, so only the documented number is off.
- **#389 decision for the lead.** The old limit was 2^26 pixels per image; the new one is 2^26 pixels for all `<image>` content of a document. A valid SVG that embeds, say, six 12-megapixel photos now loses the sixth silently. The limit is documented and the choice is defensible, but it is a behaviour change on valid input that the lead should accept knowingly (an `Options` field would be the alternative).

## What I checked and found sound

Variants tried per issue, all on the two branches merged together:

| Issue | Variant | Result |
| --- | --- | --- |
| #380 | tile 2^26 x 1, NaN, 1e-300 x 1e300, `patternTransform` scale 1e9 and 1e200, mask of the same sizes under `scale(2^32)` | no panic, under 10 ms |
| #381 | overlapping distinct subtables | bounded (see Should fix) |
| #382 | named GUID declaring 64 MiB with one small chunk; 2000 overlapping chunks | no allocation; assembled only when real bytes cover the length |
| #383 | other synthetic `elem` construction sites | only the fixed one exists |
| #384 | first word with a quote, leading Unicode space | offsets taken from `instr` itself, consistent with `strings.Fields` |
| #385 | read the three `isCodeFont` copies | all clamp before `ToLower` |
| #387 | form XObject, ligature name | capped |
| #390 | read CFF, CFF2 and Subset paths | all three call `checkFDArray` |
| #391 | read `itemSpans`/`itemData` for short first extent, zero-length extent, XMP item | no copy before the 4-byte check |
| #392 | 3 tables each with a 64,000-column row and 2000 short rows; rows with no cells | 2.5 MB of output, 22 ms; empty-row output identical to base |
| #393 | read both clamps and the later `rep * len(row)` | no wrap; budget check precedes the multiply |
| #394 | 11 patterns (single quotes, mixed, nested, with emphasis, opener-only) at 20k and 40k repeats | all linear, at most 0.13 s |
| #397 | read `brotliGrow` | buffer grows with decoded bytes, capped at declared + 1 |
| #399 | read | single pass |
| #400 | 3-group chained file: read to end, then 6 seeks across groups; partial read then seek; seek on a fresh reader | track count stays 3, every packet on its own track, counts and PTS match the first pass, `rd.order` does not grow |

Also verified:

- **Merge of the two branches:** one conflict, `DECISIONS.md`, both sides only append lines; resolved by keeping both. No code conflict.
- **Tests on the merge:** `go vet` and `go test -count=1 ./doc/... ./image/... ./font/... ./media/...`: all 38 packages `ok`. Each branch alone: its changed packages `ok`, `gofmt -l` clean.
- **Test speed:** every new test runs in under 0.5 s.
- **API:** `go run ./internal/apicompat -old b960936b -new <branch>`: "0 failing, 0 allowed" for both branches.
- **Rules:** no new dependency, no cgo.
- **Caps:** 256-byte font-name scan, 65,536 padded cells, 32 runes per code, 256 codespace ranges, 127-byte glyph name, 2 x table for Font DICTs, 2^26 pixels and 64 MB of image data are all documented in code and, where user-visible, in the package docs and README.

## Not done or not verified

- Race detector not run (none of the changes add shared state across goroutines; `interp.direct` is per page pass).
- Linux amd64 only. The 32-bit behaviour of #380 and #393 was read, not run.
- `go test ./...` was limited to `doc`, `image`, `font` and `media`; packages outside the diff were not run.

## Next

Back to engineer-senior: fix B1 on `fix/f4-img-font`, B2 and B3 on `fix/f4-doc`, each with its variant added to the existing regression test, and correct the #381 and #387 wording. The two branches are independent and can be fixed in parallel. Then a short re-review of the three fixes only.
