# Pass 7, area P7TXT (radlib-go v2 d1eb9e4f): text/regex, web/css color and property values, font/shape complex shapers

Reviewer: Claude Opus 5.5 (engineer-reviewer + engineer-security-auditor), 2026-12-17. Read-only; worktree removed.

**Verdict: Approve with nits for 2.0** — no high or medium findings. 3 confirmed low findings, all in text/regex and all wrong output (no crash, hang or memory problem). Overall security risk in the area: Low.

| ID | Sev | Title |
|---|---|---|
| P7TXT-1 | low | text/regex: case-insensitive back reference in u/v mode never matches the other case of a supplementary letter |
| P7TXT-2 | low | text/regex: Oniguruma '.' cannot match \r, U+2028 or U+2029 where first sets are used (prefilter, guards, auto-possessive loops) |
| P7TXT-3 | low | text/regex: Oniguruma \b and \B treat a supplementary word character as a non-word character |

Repro: `repro-tests/radlib-go/text/regex/zz_p7_p7txt_test.go`; `GOTOOLCHAIN=go1.26.12 go test -count=1 -run FableP7TXT ./text/regex` fails all three at d1eb9e4f. Full bodies (fix, trigger, failing output) in `findings/FABLE-7-P7TXT.json`.

## Findings

### P7TXT-1 (low) text/regex/vm.go `backref` compare loop (~:1170-1178)
In u/v mode with i, the loop compares and folds one UTF-16 unit at a time. A supplementary letter is a surrogate pair, and its low surrogate does not fold, so `/(\u{10400})\1/ui` on U+10400 U+10428 gives no match. V8 (node 22) gives [0,4,0,2]. The same happens with `vi`, inside lookbehind, and in Oniguruma (?i). Fix: when unicode && icase, compare `canon` of whole code points (read with readDir).

### P7TXT-2 (low) text/regex/prefilter.go `firstOfNode` nAny (~:70-75)
The first set of '.' always leaves out \r, U+2028 and U+2029 (the ECMAScript rule), even with `cx.onig`. Oniguruma's '.' matches everything except \n, as the package doc says and `charTest` implements. As a result:
- CompileOniguruma(`.`) does not match "\r", because the prefilter skips that position.
- `.x|y` does not match "\rx", because the alternation guard skips the branch.
- `.*\r` does not match "a\r", because the loop is made possessive and never gives the \r back.
- `.+\x{2028}$` does not match.

This affects TextMate highlighting of text that has a CR inside a line or U+2028/U+2029. Fix: when onig is set, exclude only '\n' from the set. I checked this fix locally: the repro passes, and text/regex and text/highlight stay green.

### P7TXT-3 (low) text/regex/vm.go opWordB (~:832-835)
Oniguruma \b and \B read one code unit on each side, so a supplementary \w character such as U+1D400 counts as a non-word character. Results: `\w\b` gives no match on "𝐀", `\ba` matches inside "𝐀a", and `\B` matches at 0 on "𝐀". Fix: in onig mode, read the whole code point on each side. I checked this fix locally together with the P7TXT-2 fix.

## Suspected (not confirmed)
- web/css colormix.go:225 `resolveMix`: `color-mix(in srgb, red 0%, blue 0%)` parses and resolves to transparent (50/50 with alpha × 0). CSS Color 5 says a function whose percentages sum to zero is invalid, so the declaration should be dropped. I did not check this in a browser here. Low.
- font/shape Devanagari: a base followed by n copies of U+0941 grows superlinearly: 2,000 marks take 10 ms and 8,000 take 132 ms. HarfBuzz (the /root/work/fmt/hb drv) is superlinear as well: 7 ms, 43 ms, and 446 ms at 32,000. radlib is about 3× slower than HarfBuzz, but this matches the reference behaviour, so I did not report it.

## Spot-check of earlier fixes
`go test -count=1 ./text/regex ./web/css/... ./font/shape` passes at d1eb9e4f. That run includes issue352_353, issue424 (P6LIB-1 GPOS charges), b4_regress and cost_limits.

## Coverage (what was read and how deeply)
- **text/regex:**
  - Read line by line: vm.go (all: compiler gen, genRepeat, strClass, backref, star, run loop, backtrack), compile.go, possess.go, prefilter.go, onig.go doc and expandCalls (call-expansion budget), regex.go limits and docs. parse.go was only checked for its limits (maxNesting, quantifier saturation at 1<<30, group and backref caps).
  - Not read line by line: charset.go (fold closure), onig.go parser body, gen.go, tables.go.
  - Differential: 120 hand-built edge cases against node 22 (case folding, surrogates, lookbehind captures, empty-loop checks, v-flag set ops, \q strings, quantifier overflow). The only real difference was P7TXT-1; the others came from node 22 lacking modifiers and duplicate named groups.
  - Compile-time growth probes (nested alternation 2,000 deep, 16k alternations under /ui, v-set unions up to 224 KB, \q classes, a{0,1e9} chains): all linear, at most 1.4 s for 224 KB.
- **web/css:**
  - Read fully: color.go (parse, components, legacy and modern rgb/hsl/hwb/lab/lch/color(), gamut mapping, serialization) and colormix.go (system colors, color-mix parse and resolve, Mix, relative colors).
  - Not read: colorspace.go matrices, token.go (it has the WPT tokenizer suite), serialize.go.
  - property: expand.go was not read line by line. Instead I timed Valid and Expand for all ~770 standard properties × 17 value shapes at 300 and 1,200 tokens. Only `grid` with calc grew more than 8× per 4×, and it stays bounded (19,200 calc tracks: 276 ms valid, 181 ms expand).
- **font/shape:**
  - Read and compared against HarfBuzz logic: hangul.go (all), arabic.go stch, mark reordering and recordStch, indic.go final reordering and reph target, use.go reorder, repha and pref, khmer.go and myanmar.go reorder. No divergence found.
  - Not read: indic.go initial reordering (266-530), thai.go, hebrew.go, vowel.go, ragel machines (generated).
  - Long-syllable timing over 22 shapes in Deva, Khmr, Mymr, Java, Bali, Hang, Syrc and Thai: linear or at HarfBuzz parity.
  - Hostile fonts: GSUB/GPOS/GDEF byte mutations of 8 script fonts, with random script text, LTR and TTB, run for 60 s (299,000 shapes). No panic, and no shape took more than 1 s.
- **Not done:** fuzzing of the existing fuzz targets (pass 3 did it); a browser differential for colors; Oniguruma checked against real Oniguruma (none installed; the expected results come from Oniguruma's documented semantics and the package's own \w).
