# Pass 6 confirming hunt, area P6LIB (radlib-go v2 cf20455d)

Reviewer: Claude Opus 5.5 (engineer-reviewer + security-auditor), medium effort. Worktree at cf20455d, linux/amd64 container.

**Verdict: Changes required.** Two confirmed medium findings, both CPU denial of service from hostile input (a font or a .aff), both with failing repro tests. So this pass does not meet the bar "no confirmed high or medium".

## Findings

### P6LIB-1 (radlib-go, medium, bug+security): font/shape: GPOS attachment-chain walks are not charged to the work budget (quadratic on a hostile font)

- **Files:** font/shape/gpos.go:356-377 (`resolveCrossOffset`, called from `markAttach` gpos.go:405 for every mark), gpos.go:551-605 (`propagateAttachmentOffsets`, the k loops at 578-601).
- **What is wrong:** upstream HarfBuzz (the reference, checked at 9e53d0b in /root/work/fmt/hb/full) charges both walks to `buffer->max_ops`: OT/Layout/GPOS/MarkArray.hh:12-45 (`resolve_cross_offset`: "Cursive lookups ... bound the walk", charges `count`) and OT/Layout/GPOS/GPOS.hh:114-123 ("The base can be up to 32767 glyphs away ... the total work is unbounded by the font. Charge the walk"). The port charges neither, so `maxOps` (shape.go:296) does not bound GPOS. The cross-offset walk has no length cap at all (it follows the whole cursive chain, up to len(pos)).
- **Trigger:** a font whose GPOS has a CursivePos lookup (IgnoreMarks) on a base glyph and a MarkBasePos lookup, text `"bm"` repeated. Or MarkBasePos alone and text `b` + 32,000 marks, repeated.
- **Measured (probe tests, this box):** cursive + mark, 8k/16k/32k/64k pairs: 0.15 s, 0.57 s, 2.4 s, 9.8 s (x4 per doubling; 128 KB of text = 10 s, so about 2.5 min at 512 KB, extrapolated). Mark-to-base alone, 4 x (b + 4k/8k/16k/32k marks): 0.13 s, 0.51 s, 1.96 s, 7.9 s.
- **Impact:** any caller that shapes text with an untrusted font (embedded fonts in PDF/SVG/EPUB/web content, user-supplied fonts) hangs a goroutine for minutes on a few hundred KB of text.
- **Fix:** port the two upstream charges: in `resolveCrossOffset` count the links walked and subtract from `b.maxOps` (fail the buffer when it goes negative, return 0); in `propagateAttachmentOffsets` subtract `|i-j|` before the k loops and stop when negative. Also consider HarfBuzz's newer charges that are not ported either: skipped glyph runs (`charge_skipped`, hb-ot-layout-gsubgpos.hh:1296-1301) and the trailing-mark walk after a ligature (gsubgpos.hh:2417-2421).
- **Repro:** repro-tests/radlib-go/font/shape/zz_p6_p6lib_test.go; `go test -count=1 -run TestFableP6 ./font/shape`:
  ```
  zz_p6_p6lib_test.go:18: a 999-link cursive walk left maxOps at 10: not charged
  --- FAIL: TestFableP6ResolveCrossOffsetCharged (0.00s)
  zz_p6_p6lib_test.go:29: a 29999-glyph mark walk left maxOps at 10: not charged
  --- FAIL: TestFableP6PropagateAttachmentCharged (0.00s)
  ```

### P6LIB-2 (radlib-go, medium, bug+security): text/spell: PHONE rules make Suggest quadratic in the rule count, with no work budget

- **Files:** text/spell/phonet.go:74-253 (`phonet`; the follow-up loop at 145-186 runs over every rule of the same first letter for every outer rule that reaches it), called from ngram.go:335 (the misspelled word) and ngram.go:389 (every dictionary entry within 3 letters whose n-gram score is above 2). aff.go `parsePhone` (phonet.go:15) puts no bound on the rule count.
- **What is wrong:** per letter of a word, phonet costs O(R^2) for R PHONE rules that share a first letter, and it runs once per near dictionary entry. None of it is charged to `ctx.budget`; the package doc (doc.go:29-30) says it "bounds the work instead [of Hunspell's time limit], so results do not depend on the machine". Same class as P5LIB-2 (COMPOUNDRULE), different code path.
- **Trigger:** .aff with `PHONE 4001`, 2000 x `PHONE AB X`, 2000 x `PHONE AA Y`, `PHONE AAA Z` (44 KB); .dic of words `a`x31 + one letter; `Suggest("a"x31+"z")`.
- **Measured:** R=500/1000/2000 with 3 short words: 0.06 s, 0.26 s, 1.06 s (x4 per doubling). R=2000 with 10 words of 32 letters: 11 s; 40 words: 40 s (linear in near entries, so a real-size word list is hours).
- **Impact:** an editor or service that loads a downloaded or user-supplied dictionary hangs on the first suggestion request.
- **Fix:** charge phonet's inner steps to the ctx budget (pass the ctx in, `c.spend` per rule tried, return "" when exhausted, and skip the phonetic scoring once the suggestion budget is gone); additionally cap the PHONE table size at parse time (real Aspell-derived tables have a few hundred rules).
- **Repro:** repro-tests/radlib-go/text/spell/zz_p6_p6lib_test.go; `go test -count=1 -run TestFableP6 ./text/spell`:
  ```
  zz_p6_p6lib_test.go:37: Suggest took 12.75s on a 44033-byte .aff and a 10-word .dic
  --- FAIL: TestFableP6PhoneRulesBudget (12.75s)
  ```

## Suspected / not reported

- font/shape: a ContextSubst whose coverage includes the ZWJ glyph makes matching skip the rest of a ZWJ run at every position: 8k/16k/32k/64k ZWJ = 0.48 s, 2.1 s, 7.8 s, 33 s. Upstream HarfBuzz is also quadratic here (it charges only 1 op per 32 skipped glyphs, `charge_skipped`), so this is reference parity, but radlib is roughly 10x slower per step and charges nothing; folding `charge_skipped` into the P6LIB-1 fix would at least bound it.
- font/shape: `maxLenFactor 512` / `maxOpsFactor 65536` look large (10k chars with a 1->4000 MultipleSubst allocate 0.9 GB), but they equal upstream hb-limits.hh, so not reported.
- media/matroska parseTracks: `CodecDelay * SampleRate` (reader.go:439) and mp4 Seek `CodecDelay * timescale` (reader.go:1086) can overflow int64 on hostile values: wrong numbers only, no panic.

## Spot-check of earlier fixes

`go test -count=1 -skip TestP6Probe` of font/shape, text/spell, text/regex, web/css/..., intl/datetime, intl/duration, media/matroska, media/mp4: all ok at cf20455d (issueNNN / *_regress / b4_regress / compoundrule_budget tests included).

## Coverage

| Area | Depth |
|---|---|
| font/shape | layout.go, apply.go (skippy, matchInput, ligateInput, applyLookups, context/chain context), gpos.go cursive, mark attach, findBase, propagate, buffer.go output/moveTo/checkLen, shape.go limits read; compared against upstream HarfBuzz limits and max_ops charges; hostile-font probes (MultipleSubst growth, mark-to-base, cursive chain, ZWJ skipping). gsub.go types 1-4/8 bodies, kern.go, the complex shapers (indic, use, khmer, myanmar, arabic) not read line by line (diffed and fuzzed in pass 3). |
| text/spell | phonet.go read fully; ngram.go root scan around phonet read; probes on PHONE size. charset.go, suggest_top.go, replist.go not read line by line; affix.go/aff.go relied on pass 5. |
| text/regex | not re-read (pass 5 probes and pass 1 V8 diff); package tests pass. |
| intl/datetime | 30,000-case random differential against Node 22 (ICU 78.3, CLDR 48): Format and FormatRange (via formatToParts / formatRangeToParts), 40 locales, 11 zones incl. fixed offsets, random field options, styles, hour12/hourCycle, fractional seconds, times up to +/-8.64e15 ms, range deltas 0 ms to 10 years: 0 differences. format.go Format/field/num read; range.go read to fieldUnitIgnored. |
| intl/duration | duration.go toRec, Format, FormatToParts, numericUnits, decimal read against ECMA-402 DurationFormat: clean (Node 22 has no DurationFormat; the package's Bun golden stands). |
| web/css/cascade | style.go cascade order (origin, importance, attached, layers incl. important reversal, hints, animation/transition, revert/revert-layer) and cascade.go index/layers/walk read: clean. sheet.go, html.go, logical.go, ua.go not read. |
| web/css/media | media.go query, condition, feature and range parsing read: clean. eval.go relied on pass 5 probes. |
| web/css color, colorspace, colormix; web/css/property data/expand/registry | not read this pass (fuzzed earlier). |
| media/mp4 | reader.go parseTrak, applyEdits, parseStbl, parseMoof, buildOrder, ReadPacket, readStream, streamMoof, Seek read: clean. box.go and entries.go beyond pass 4 not re-read. |
| media/matroska | encoding.go read fully; reader.go NewReaderOptions, parseInfo, timebase, parseTracks; ebml.go Next, Skip, SeekTo read: clean. writer.go not read. |

Not done: no fuzzing, no -race (no goroutines in these paths), no 386/darwin/windows runs. Timings were measured once on shared cores; the x4-per-doubling ratios are the evidence.

## Handoff

- **Status:** Done (gaps above).
- **Role and task:** engineer-reviewer + security-auditor, Claude Opus 5.5; pass 6 confirming hunt, area P6LIB.
- **Result:** 2 confirmed medium findings (P6LIB-1 font/shape, P6LIB-2 text/spell), both with failing repro tests.
- **Evidence:** the two `go test` commands above at cf20455d; probe tests were run in a worktree that is now removed.
- **Next:** engineer-senior ports the two HarfBuzz max_ops charges (P6LIB-1) and adds a phonet budget plus a PHONE table cap (P6LIB-2), with the repro tests as regression tests; a reviewer other than the fixer re-runs them.
