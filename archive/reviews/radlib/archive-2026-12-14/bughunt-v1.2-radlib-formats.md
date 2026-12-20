# Bug hunt v1.2: radlib-go formats (font/ doc/ text/ encoding/ image/ compress/)

Hunter: engineer-reviewer + engineer-qa, Claude Opus 5.5. Worktree ~/work/wt/bh-lib-a at origin/main 9f71a1db (detached).
Scope: `git diff v1.1.0..origin/main -- font/ doc/ text/ encoding/ image/ compress/` (99 files, +11,462/-651; `math/` does not exist in the repo). text/ has no changes since v1.1.0.
Open issues checked (read-only API): #211, #212, #223 (doc/markdown) are already filed and were skipped.

**Result: 0 high, 0 medium, 2 low.** The new code (variable fonts: sfnt gvar/HVAR/MVAR/avar2, varstore, shape FeatureVariations/GPOS deltas, color COLRv1 variations; sysfont.Index and sfnt.ReadCoverage; toml DecodeMetadata/positions; markdown MaxNodes and blank-line skip; gfx Rasterizer/RasterizeMaskClip; urilist FilePathWith; ppmdopt) held up under the probes and fuzzing listed below.

| id | severity | package | file:line | bug | proof | fix size |
|----|----------|---------|-----------|-----|-------|----------|
| F1 | low | font/sfnt | font/sfnt/gvar.go:77,103,110 | On 386, out-of-range long gvar offsets wrap around int32 and resolve to bytes inside the table, so one hostile font gives different glyph deltas on 386 than on amd64. On amd64 the same data has no deltas. | probe `font/sfnt/zz_gvar386_test.go` passes on amd64, fails on GOARCH=386 | S |
| F2 | low | font/sfnt | font/sfnt/sfnt.go:382-391 (Metrics) | The doc says the MVAR x-height and cap-height deltas are added "as HarfBuzz adds them", but they are skipped when the default sxHeight/sCapHeight is 0. HarfBuzz adds them whenever OS/2 is v2 or later. | reasoning (HarfBuzz hb-ot-metrics.cc GET_METRIC_Y on OS2->v2()); no test font has this | S (doc or code) |

## Details

### F1 (low): gvar glyph offsets wrap on 32-bit platforms
`parseGvar` stores `dataStart: int(d.u32(16))`, and `glyph` takes `start, end = int(t.offsets.u32(4*g)), int(t.offsets.u32(4*g+4))` (long format). It then returns `t.d.slice(t.dataStart+start, end-start)`. On 386, `int(u32)` of a value >= 2^31 is negative. Two such values sum to a wrapped, small, in-range offset. Example: dataStart = start = 0x80000000 gives 0 on 386, and end = 0x80000010 gives n = 16. On amd64 the same table resolves to nil, so the glyph has no deltas. `data.slice` checks bounds, so nothing panics. The result is that a hostile font's outlines and advances differ between architectures. Elsewhere the package works hard to prevent this (roundClamp, the 386 overflow comments in varstore).
Proof: `go test -run ZZGvarOffsetWrap ./font/sfnt/` passes. `GOARCH=386 go test -run ZZGvarOffsetWrap ./font/sfnt/` fails with "glyph 0 data out of the table resolved to 16 in-table bytes (offset wrap)".
Fix (S): compute in int64, or keep the offsets as uint32/uint64 and compare against len(t.d) before converting. For example: `s := uint64(dataStart)+uint64(start); if s > uint64(len(t.d)) ... `.

### F2 (low): MVAR xhgt/cpht skipped when the default value is 0
`Metrics` only adds the xhgt/cpht deltas `if m.XHeight != 0` / `if m.CapHeight != 0`. Here 0 is the documented "font does not say" value, but OS/2 v2+ with sxHeight 0 still has a value that HarfBuzz varies. This matters only for a font whose default x-height or cap height is 0 and whose MVAR gives it a delta. That is rare and no test font has it. Fix (S): add the delta whenever OS/2 is v2+ and long enough, or drop "as HarfBuzz adds them" for these two fields from the doc comment.

## What was checked and found sound (so the clean result means something)
- Read the full diff of every changed non-test file in scope: varstore.go, gvar.go, glyf.go, variation.go, sfnt.go, outline.go, info.go, coverage.go, ivs.go, cff/cff2, subset.go; shape variations.go/gpos.go/font.go/layout.go; color colr.go/color.go; sysfont index.go/sysfont.go; toml metadata.go/record.go/parse.go/decode.go; urilist.go; markdown blocks/inlines/autolink/table/node; gfx mask.go/path.go; ppmd + internal/ppmdopt; pdf wfont.go; outlinetext.
- doc/markdown blank-line skip (#210): **differential test** against a copy of the package with the skip turned off (`doc/zzmdref`). 300,000 generated documents of nested lists, code/HTML blocks, link reference definitions, footnotes and block quotes, plus a 90 s byte fuzz (FuzzZZBlankDiff), under GFM and CommonMark. HTML was identical every time.
- doc/markdown MaxNodes: 90 s fuzz with MaxNodes 3..62 (all extensions, Smart off because of #212). The tree never held more than MaxNodes nodes, and every Start/End stayed within the source.
- image/gfx Rasterizer: 20,000 random paths reusing one Rasterizer and one dst. Output was identical to fresh RasterizeMask/RasterizeMaskClip, and every RasterizeMaskClip pixel matched the uncut mask (clip invariance).
- font/sysfont foldKey: 45 s fuzz. foldKey(a)==foldKey(b) agreed with strings.EqualFold(a,b), invalid UTF-8 included.
- encoding/toml DecodeMetadata probe: arrays of tables, inline tables in arrays, dotted keys, maps, error positions for Unmarshal and DecodeMetadata. All were correct.
- encoding/urilist LocalOnly on Windows paths (by reading the code): `file:////server`, `file://localhost//server`, `%5C%5C` and `C:%5C%5C` forms cannot reach a UNC path.
- Existing fuzzers, 60 s each: FuzzGvar, FuzzGvarNoHVAR, FuzzMVAR, FuzzAvar, FuzzCoverage, FuzzComposite (sfnt); FuzzVariableCOLR; FuzzVariableGPOS, FuzzVariableGSUB; FuzzStore (varstore); FuzzDecodeMetadata (toml); FuzzParse (urilist). All passed with no crashers.

## Gates run (in the worktree, linux/amd64 container; no Windows or macOS machine)
- `CGO_ENABLED=0 go build ./...`: ok
- `go vet ./font/... ./doc/... ./text/... ./encoding/... ./image/... ./compress/...`: no output (ok)
- `go test -race -count=1` on the same packages: all ok except `text/regex`, which hit the 10 min default timeout (panic in TestStackLimits stack). The machine was overloaded then (load average about 14, another hunter's tests running at the same time). Rerun alone: `go test -race -count=1 -timeout 30m ./text/regex/` passed in 171.9 s. text/regex has not changed since v1.1.0. This is a CI timing risk under load, not a bug.
- `GOARCH=386 go test -short -count=1` on the same packages: all ok.

## Probes (in the worktree only, not committed)
font/sfnt/zz_gvar386_test.go, doc/markdown/zz_diff_test.go, doc/markdown/zz_gen_test.go, doc/markdown/zz_budget_test.go, doc/zzmdref/ (reference copy), image/gfx/zz_reuse_test.go, font/sysfont/zz_fold_test.go.
