# Review: pass 5 fixes (f5)

- **Status:** Done.
- **Role and task:** engineer-reviewer on Fable 5.2 (claude-fable-5-2); review of radlib-go `fix/f5-doc` (e5df0ad), radlib-go `fix/f5-img-text` (6c6d412) and radui-go `fix/f5-radui` (f8f51dc) against `origin/v2` (radlib 6a2be7a2). The fixes were written on Opus 5.5.
- **Verdict:**
  - radlib-go `fix/f5-doc`: **Approve**. No blocker.
  - radlib-go `fix/f5-img-text`: **Approve**. No blocker.
  - radui-go `fix/f5-radui`: **Approve**. No blocker.
- **Result:** No sibling path of any of the 19 fixes could be triggered. Output on valid input is unchanged where it was checked. No exported API changed.

## Blocking findings

None.

## What the lead must know before merging

1. **The two radlib branches conflict in DECISIONS.md** (both append at the end of the file). The code merges cleanly. Keep both sets of lines (6 from f5-doc, 5 from f5-img-text). The merged tree builds and its tests pass (see Evidence).
2. **#403 is not fixed, and needs a decision.** DECISIONS on f5-img-text records that Node 22 and 24 do not case-canonicalize Intl.DisplayNames codes, so the issue's "V8 does this" premise is wrong and the fix would break the V8 oracle test. Choose spec or V8. I did not re-run Node.

## Should fix (not blocking)

- **doc/pdf/interp.go:190 (maxActualText), #404.** The cap is per span, so text still grows with the number of spans: 200,000 spans of a named 4096-byte /ActualText (6.1 MB of content, a few KB once Flate-coded) gave 819 MB of text, 12.5 GiB allocated, 12.7 s. That is about 135 to 250 bytes of text per content byte, the same order as the per-code cap #387 accepted (32 runes per code), and it is what the issue's first suggested fix asks for, so it meets the issue. A per-page text budget would close both. DECISIONS states the choice accurately.
- **text/spell/compound.go:204-223, #402.** A word that a pathological rule does accept can now be refused when the budget runs out: rule `A*A*A*A*A*A*A*A*B`, word "a" x 20 + "b" was true in 318 ms on v2 and is false in 16 ms on the branch. Rules with up to 4 starred terms and 40 parts give the same answers as v2. This is the documented budget behaviour (no match when the budget is gone) and only a hostile dictionary has such a rule.
- **DECISIONS.md on f5-img-text has no line for #401** (text/hyphen). The fix and test are there; only the log line is missing.
- **image/qr/detect.go:304, #413.** New candidates after the first 256 are dropped in scan order. An image with more than 256 false finder patterns above the real code would no longer decode. Not seen in the package tests; no real image tried.

## Sibling paths tried (all held)

**doc/pdf (#404, #405, #407, #408)**, 37 shapes, 3,000 operators each unless noted, k = 200,000:
- gs: ExtGState as direct dictionary, indirect dictionary, indirect category, indirect /D, indirect dash array, 200,000 unknown keys, huge category, /BM array, /Font array, direct /Font dictionary, /SMask, and gs inside a form run 3,000 times: all under 60 ms and 18 MiB.
- cs/CS: DeviceN, ICCBased with /N 2,000,000,000, Indexed over DeviceN, Pattern over DeviceN, Separation over DeviceN; sc/scn/SC; scn with a shading pattern; sh; inline d with 100 entries: all under 50 ms.
- BDC: named list, direct list, indirect category, indirect /ActualText string, language escapes through a named list, an indirect string and a hex string, a large unrelated entry in the list, a span inside a form, 200,000 open spans followed by 200,000 Tj (129 ms), BMC/EMC churn at depth 100,000, MP/DP.
- stripLangEscapes: the old function and the new one agree on 500,000 random strings (escapes, multi-byte runes, invalid UTF-8).
- blockText: two hyphen-join shapes, 80,000 lines, 330 ms.

**doc/markdown (#415, #416, #417):**
- 45 named shapes and 12 random periodic shapes at 4,000 and 16,000 repeats, all options on: no shape grew faster than linear (largest ratio x9.2 at 22 ms, timer noise). Shapes covered quotes with `*`, `_`, `~`; `~`/`~~`/`~~~` closers against openers of other lengths; the multiple-of-3 rule; delimiters inside and across link brackets; `www.`, `http://`, `https://`, `ftp://`, `mailto:`, `xmpp:` and e-mail candidates after `_`; parenthesis, entity, `;` and `<` tails.

**doc/docx (#409):** the old parseTree and the new one give the same tree and the same error on 300,000 random XML fragments (text elements with children, comments, CDATA, stray end tags, unclosed elements, node limits 0 to 5).

**image/avif (#411, #412):** a grid with one aux item per tile, each referencing every tile through auxl, cdsc, thmb or prem, with and without the alpha auxC, and all boxes from one item: Parse time and results equal v2 and grow with the file. itemData joins each item once per open(), and an item may have only one dimg box (parse.go:738), so the per-box set and the join budget refuse no file that v2 accepted.

**image/apng (#410, #414):** an oversized PLTE or tRNS cannot bring the cost back: image/png refuses the first frame and DecodeAll stops at the first frame error (apng.go:462). image/png in go1.26.12 reads only IHDR, PLTE, tRNS, IDAT, IEND, so dropping the other chunks changes no pixel.

**text/hyphen (#401):** 300,000 random pattern, exception and word sets (U+212A, U+0130, U+1E9E, U+2126, U+01C5, final sigma, invalid UTF-8, soft hyphen) through ParsePatterns, ParseTeX, Parse, Hyphenate, Points, Hyphenated: no panic.

**text/spell (#402):** 8 and 20 starred terms, 30 `?` terms, mixed `A*B*`, long and numeric flags, 200 rules, two-length words, with affixes: Check 17 to 39 ms, Suggest under 140 ms.

**radui platform/wayland/staging (#211):** these three are the only requests in the repository that send a new id together with a string or array (every NewChild site checked). checkNewString computes the same size as Conn.send (conn.go:335).

**radui platform/wayland/xkb (#212):** 16 variants parse and keep both keys: `Key.Type`, `key.type[Group1]`, `key.symbols[Group1]`, `override`/`augment` before a default, `name[Group1]="x.y"`, `TYPE.modifiers`, `type.map[Shift]`, compat defaults for interpret, indicator and SetMods, keycodes `indicator.x`, `alias`, `minimum`.

## Regression and API checks

- **Markdown HTML is byte-identical to v2**: one SHA-256 over ToHTML of every file under testdata (spec, GFM spec, extensions, regression, fuzz corpus), each of their blank-line-separated chunks, 300,000 short random inputs and 600 random inputs of 2,000 tokens, under 8 option sets. v2 and f5-doc both give `ff0717ca...` (files) and `6804d43b...` (all). The engineer's claim holds.
- **apicompat:** `go run ./internal/apicompat -old origin/v2 -new HEAD` on both radlib branches and with `-dir` on radui: `0 failing, 0 allowed, 0 experimental, 0 compatible`.
- **Rules:** no new dependency, no cgo. gofmt clean on every changed package. `GOARCH=386 go vet` clean on the changed radlib packages.
- **DECISIONS:** lines for #404-#409, #415-#417, #402, #410-#414 and #211-#213 match the code. Missing: #401 (above).
- **Tests fast:** the slowest new test is 0.73 s (TestStrikethroughDelimsLinear); the new tests add under 4 s in total.

## Evidence

- Env: go1.26.12, linux/amd64, container. Detached worktrees of each branch and of origin/v2, removed after the run.
- Merged radlib tree (f5-doc + f5-img-text, DECISIONS.md resolved by keeping both): `go build ./...` ok; `go vet` on the changed packages ok; `go test -count=1 ./doc/... ./image/... ./text/hyphen/... ./text/spell/...` all ok (46 s).
- radui f5-radui: `go vet ./platform/wayland/... ./text` ok; `go test -count=1 ./platform/wayland/... ./text` all ok (9 s).
- Probe tests were temporary files in the worktrees and are not kept.

## Not done or not verified

- Race detector not run (the changes add no goroutine or shared state). Full `go test ./...` of radlib not run, only the trees named above. No Windows or macOS run; 386 was vetted, not tested.
- #211's compositor behaviour is by reading, as in the report; not run against a compositor.
- Node was not re-run for #403.
- Markdown AST and source positions were not hashed, only ToHTML output.

## Next

engineer-lead: merge the three branches (union DECISIONS.md for the radlib pair), decide #403, and decide whether a per-page text budget for doc/pdf is wanted before 2.0.
