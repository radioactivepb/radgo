# Review: radlib-go fix/f6-radlib (pass 6 fixes, #418-#425)

- **Verdict: Approve with nits (merge).** No blockers. All 8 fixes remove the root cause, the original repro tests pass, and output for valid input is unchanged in every differential run below.
- **Role and task:** engineer-reviewer on Fable 5.2 (claude-fable-5-2), the same model as the author (engineer-senior, Fable 5.2); not stronger, so the review leans on differential runs against the base rather than on reading alone.
- **Reviewed:** `git diff cf20455d...d1eb9e4f` (9 commits, 20 files, +1122/-45; 12 non-test files), read in full. Fresh detached worktrees of d1eb9e4f and cf20455d, both removed afterwards. linux/amd64 container, go1.26.12, env as in BRIEF.md. Nothing pushed, no stash.

## Gates (touched packages: encoding/cbor, encoding/yaml, encoding/plist, encoding/sqlite, doc/markdown, image/vectorize, font/shape, text/spell)

| Gate | Result |
|---|---|
| `gofmt -l`, `go vet` | clean |
| `go test -short -count=1` | 8/8 ok |
| `go test -short -race -count=1` | 8/8 ok |
| `GOARCH=386 go test -short -count=1` | 8/8 ok |
| `go test -count=1 ./font/shape ./text/spell` (not short) | ok |
| go.mod / go.sum | unchanged; no new dependency, no cgo |
| Exported API | no exported identifier added, removed or changed (new names are all unexported: skipMismatch, foldKey, mergeSource, mergePairs, bracket.swept, chargeSkipped, phoneBudget, ctx.phoneInit/phoneWork; `phonet` is internal) |

Not run: `./...`, darwin, windows (no platform code is touched), fuzzing.

## Original repro tests (zz_p6_* copied into the branch worktree, `go test -count=1 -run TestFableP6 -v`)

| Issue | Before (from the reports) | On the branch |
|---|---|---|
| #418 cbor | 2 panics, N = 0 | 3 tests pass, 0.00 s; a type error is returned and N = 7 |
| #419 yaml | n=500: 3.7 s, 2,952 MiB; n=950: 12.1 s, 13,368 MiB | 0.11 s, 58 MiB; 0.29 s, 155 MiB, same budget error at a825 |
| #420 plist | 1,017 MiB allocated | 8 MiB, 0.01 s |
| #421 sqlite | 160 KB SQL 6.4 s; Open 6.2 s | 0.11 s; 0.05 s |
| #422 markdown | 224 KB 2.7 s; refs 128 KB 1.5 s | 0.06 s; 0.03 s |
| #423 vectorize | 1600x1600 6.8 s | 0.38 s |
| #424 font/shape | walks not charged | both tests pass |
| #425 text/spell | 12.75 s | 1.21 s (this is the phoneBudget ceiling, see nit 3) |

## Per fix

### #418 encoding/cbor (decode.go:265, :324, :342, :372, :379, :774): correct
All five sites now go through skipMismatch, which moves the offset to the end of the item first. I checked every other `UnmarshalTypeError` site (decode.go:335, :365, :410-426, :443, :475, :791-803): each has already consumed the item when it returns. Sibling run: 300,000 random maps (definite and indefinite) with 22 item shapes into a struct with time.Time, Simple, Undefined, RawTag, Tag, big.Int, a non-empty interface, *time.Time, []time.Time, map[string]Simple and a trailing int, plus indefinite arrays into []time.Time, [2]Simple, []Undefined, []RawTag and a slice of interfaces: no panic, and in all 216,898 type-error cases the trailing field still decoded to 7.

### #419 encoding/yaml (decode.go:579-627, :655): correct; cache is sound
- **Aliasing/mutation:** the cached slice is only read. The single consumer does `merged = append(merged, sub...)` (decode.go:659) and pairs() returns a fresh `out`; nothing writes into a cached expansion. The pairs hold `*Node` pointers that were shared before the change too. The cache lives on the decoder, so it dies with the decode.
- **Result independent of caller:** pairs(s) depends only on s; `path` is used for error text only. A source is cached only after its expansion succeeded, so a self-containing mapping can never be cached and the skipped `s == n || d.merging[s]` check on a cache hit cannot be reached with a true condition.
- **Budget:** a hit charges the visits of the first expansion (own treeSize plus nested charges), which is exactly what expanding again charged; `d.spent` changes inside pairs() only through mergePairs. Work on a hit is len(sub) <= visits/2, so the budget now really bounds the work, and the cache holds at most budget/2 pairs (about 40 MB at the 5 M cap).
- **Differential, base vs branch:** 6,000 random documents with merges (single, sequences, inline mappings, aliases as values, duplicates, cycles) x 4 target types (any, map of maps, map[string]Node, struct with inline map) = 24,000 results, value and error text: identical (19,474 successes, the rest errors). Chains of 820/824/825/826/900: accepted and refused at the same length. Whole run: 62 s on base, 3 s on the branch.
- **Nit 1** below (line number in the budget error).

### #420 encoding/plist (binary.go:447): correct
Same cap as the dictionary branch. Elements appended are counted by the object budget. Other `make` sites in binary.go are sized by bytes actually present (:402, :410) or by the checked object count (:237-238).

### #421 encoding/sqlite (sqlparse.go:212-234, :298, :325, :346): correct
foldKey vs strings.EqualFold checked exhaustively: for every valid rune, the key equals the key of its SimpleFold neighbour, the ASCII path agrees with the rune path, and two runes share a key only if EqualFold calls them equal; plus invalid UTF-8 and special cases (Kelvin sign, U+FFFD, truncated sequences): all agree. "Last column of that name so far" is kept (one append site, :347, with the map set just before). The choice not to add a column limit is recorded in DECISIONS.md and is fine: the quadratic is gone without it.

### #422 doc/markdown (inlines.go:151, :1071-1076): correct
Invariant holds: `active` is only set at creation (:825), openers are only popped from the stack, so everything at or below a swept opener stays swept and inactive. Differential, base vs branch: 200,000 random bracket/link/image/reference/footnote inputs (nil options and `&Options{}`): HTML byte-identical. Sibling shapes at 8k and 32k repeats (`![` openers then links, mixed `[![`, openers then images, interleaved, reference links after `![`, links nested in images, footnotes): all linear, largest 0.19 s at 128k repeats.

### #423 image/vectorize (vectorize.go:619-696): correct
A pixel's test depends on its 8 neighbours and the sub-iteration only; deletions are applied after the whole sub-iteration, so the order inside a worklist does not matter, and survivors are rebuilt in pixel order for unstair. Differential, base vs branch: 400 random images (thick strokes, blobs, noise, fully black) through Trace: results identical. The branch's own test compares against the old whole-pass thinning.

### #424 font/shape (gpos.go:366-388, :587-599; apply.go:292-342, :460-478): correct; HarfBuzz parity confirmed
Compared line by line with the reference at /root/work/fmt/hb/full (9e53d0b): resolve_cross_offset (MarkArray.hh:23-44), propagate_attachment_offsets (GPOS.hh:114-123, charge inside the mark branch, before the k loops), skipping_iterator next/prev charge_skipped (gsubgpos.hh:1234-1301, same `count/32`, same three call sites each) and the trailing-mark walk after a ligature (gsubgpos.hh:2416-2420). The port matches in amount, place and failure handling (`successful = false`; resolveCrossOffset also sets maxOps to -1 and returns 0). Over budget, positionFinishOffsets stops (gpos.go:633, :639), which is the README promise ("whatever was shaped so far, never an error or a hang").
- **No output change:** 109 system fonts x 10 texts (Latin with stacked marks, Arabic with harakat, Devanagari, Hebrew, Thai, Myanmar/Khmer, 6,000 marks on one base, 3,000 ZWJ, CJK) x 3 directions = 3,270 shapings: identical to base.
- **What the budget means in time (not a finding against this change):** the budget is HarfBuzz's 65,536 per glyph capped at 0x1FFFFFFF (shape.go:219). I measured the cursive walk at about 4.4 ns per charged link, so the cap allows about 2.4 s for the issue's trigger before the buffer fails (it was unbounded: 9.8 s at 64k pairs and x4 per doubling). That is the documented design, the same as for every other charged operation.

### #425 text/spell (phonet.go:81, :86-98, :132, :179; ngram.go:330-343, :396-402; affix.go:163-166): design is sound
- A separate budget is the right call: charging `ctx.budget` would switch PHONE scoring off whenever the suggestion budget is already spent, which changes results for real dictionaries. The budget is per ctx, so per Suggest, set once (ngram.go:337).
- **Checked against a real PHONE dictionary** (the author could not): LibreOffice en_GB (105 PHONE rules, 1.2 MB .dic), 32 misspellings. Suggestions on the branch are identical to base. Lowering phoneBudget until results change: identical at 2^22, 3 of 32 differ at 2^21. So a real Suggest spends between 2 and 4 million steps and the default 2^27 leaves a margin of 32x to 64x.
- Every rule tried in both loops is charged (1 + len/32). Over budget the remaining entries are scored by n-grams only, which is what a dictionary without PHONE gets; Suggest has no error return, as with the existing ctx.budget.
- phoneBudget fits int32 (386 gate passes).

## Findings

No blockers, nothing in the "should fix before merge" class.

- **Nit 1, encoding/yaml/decode.go:595:** for a document refused by the alias budget, `DecodeError.Line/Column` now names the merge source whose cached charge crossed the limit (chain of 900: line 824) instead of the inner node the repeated expansion happened to be on (line 396). The key path (`a825`) and message are the same, and the same documents are refused. Only error position text for refused input changes; the new position is the more useful one. No action needed; worth one clause in the DECISIONS line.
- **Nit 2, DECISIONS.md (#425 line):** "Not checked against a real dictionary with a PHONE table" can now be replaced by the en_GB result above (2 to 4 million steps a Suggest, margin 32x or more).
- **Nit 3, text/spell/phonet.go:81:** the hostile .aff of the issue now costs the full budget, 1.2 s per Suggest on this box (the DECISIONS line says "about a second at worst"). Bounded and documented, so not a bug; if the lead wants hostile dictionaries cheaper, 2^25 would still leave 8x over en_GB. Lead's call, not needed for merge.
- **Nit 4, README.md:977 (not in this diff):** the font/shape limits text gives 65,536 operations per glyph but not the 0x1FFFFFFF cap (shape.go:219). Pre-existing doc gap; batch it with the next docs change.

## Not done or not verified

- No fuzzing, no darwin/windows run, no `./...`.
- #424 was checked end to end only for "no output change" on real fonts and at buffer level for the charges; I did not rebuild the reporter's hostile cursive+mark font (their probe tests were not kept), so the 2.4 s figure is computed from the measured per-link cost and the cap, not from a full Shape call.
- #425 margin was measured on one real dictionary (en_GB); en_ZA has the same table. Larger PHONE dictionaries were not tried.
- Budget-edge parity for #419 was checked on the chain shape only (random documents never reach the budget).

## Handoff

- **Status:** Done.
- **Result:** fix/f6-radlib at d1eb9e4f is ready to merge into v2; 4 nits, none blocking.
- **Evidence:** gates and differential runs above; scratch harnesses and outputs are on local disk in /root/work/f6rev (not in the repo).
- **Next:** engineer-lead merges (check `git cherry` after). Optional: engineer-senior updates the #419 and #425 DECISIONS lines (nits 1, 2) in the next docs batch.
