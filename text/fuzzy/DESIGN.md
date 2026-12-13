# text/fuzzy: design sketch

Status (2026-12-11): core implemented (experimental), see
"Implementation (2026-12-11)" at the end. Extended syntax and
WithinDistance are still to do. Earlier: stage 1 sketch, revision 2
after the independent review (branch `sketch/fuzzy`).
The package doc (`doc.go`) is the planned user documentation in full,
including the exact scoring model; this file records the reasoning,
the reference, the test plans and the decisions.

## Purpose

Find and rank short strings that match what a person types, for
pickers, command palettes, file finders and address-bar completion.
First users: the niton browser's address bar (history and bookmarks,
URLs and titles) and radui's completion widgets (command palette, file
picker, combo boxes). PLAN: "text/fuzzy: fuzzy matching and ranking for
pickers (radlux fold-in). S."

## Scope (v0.1)

- Subsequence matching with fzf's v2 scoring and fzf's v1 greedy
  algorithm as the bounded fallback, under fzf's three schemes.
- fzf's extended syntax as an option, and fzf's `--exact` swap.
- Positions for highlighting as byte offsets; `AppendSpans` widens them
  to grapheme clusters (unicode/segment).
- Smart / ignore / respect case; smart / fold / respect diacritics.
- Ranking: total, stable order (score, up to three fzf tie-breaks,
  index); top-K in O(n log K); `Pattern.Refines` for narrowing while
  typing; `Matcher.Reset` to reuse buffers across keystrokes.
- `WithinDistance` (banded Levenshtein / OSA) for typo tolerance on
  short words.

## Non-goals

- No index or prefilter. A trigram prefilter for 100k+ candidates may
  come later as a separate type (decision, see below).
- No typo tolerance inside fuzzy matching; word typos are text/fts
  (`word~`), dictionary suggestions text/spell.
- No goroutines inside the package; callers shard with one Matcher per
  goroutine. (Merging shards was cut from v0.1.)
- No frecency or history weighting; the address bar combines
  `Result.Score` (documented scale, 26m+20 bound per term) with its own
  visit statistics.
- No full Levenshtein / OSA / Jaro-Winkler values in v0.1 (cut on
  review); no phonetic matching, transliteration or collation.

## Reference

No standard exists. The reference is fzf v0.65.0
(github.com/junegunn/fzf, MIT licence), read for the algorithm and
constants only; no code is copied:

- `src/algo/algo.go`: `bonusFor`, `Init(scheme)`, `FuzzyMatchV2`,
  `FuzzyMatchV1`, `calculateScore`, `exactMatchNaive` (exact and
  boundary), `PrefixMatch`, `SuffixMatch`, `EqualMatch`.
- `src/algo/normalize.go`: fzf's Latin fold table.
- `src/pattern.go`: `BuildPattern`, `parseTerms`, `extendedMatch`.
- `src/result.go`: `buildResultFromBounds` (tie-break values).
- `src/options.go`: `parseScheme` (default tie-breaks),
  `parseTiebreak` (at most three).

Numbers in the docs and examples were checked with a small program that
links fzf v0.65.0's `algo` package (reviewer's check program): "fbr" in
"FooBar.go" 68 at [0 3 5]; "/b" in "x /b" 62; "cfg" in
"Configuración global" 62 at runes [0 3 14] (v1 gives 61 at [0 3 5]);
exact "foo" in "x.foo foo" 80 at 2; boundary "foo" 98 / 95 / 94 in
"x foo y" / "x foo_bar" / "a_foo bar"; prefix "git" in "git pull" 88;
exact "pull" in "git pull" 114; equal "abc" 88.

### Scoring model

Stated in full in the package doc under "Scoring". Points that the
first sketch had wrong, now fixed from the source:

- The word-start bonus applies to every non-white class after white,
  delimiter or non-word, delimiters and punctuation included
  (`class >= charNonWord`), so "/b" in "x /b" is 62.
- Cells are floored at 0 (`max(s1, s2, 0)`, and row 0 likewise).
- When `s1 + b < s2`, the consecutive bonus is dropped (the cell takes
  the gap path and the run length resets).
- One run length per cell, so v2 is a heuristic: it is not guaranteed
  to score at least the greedy result, and the property test claiming
  so was removed.
- Ends tie to the earliest column (`score > maxScore`), and the
  one-rune pattern stops at the first occurrence with bonus >= 8.
- Without positions, a fuzzy term's start is the first occurrence of
  its first rune; that start feeds the tie-breaks. Rank never computes
  positions, so ranking does not depend on whether a caller asks for
  them.
- Exact terms stop at the first occurrence whose first-rune bonus is
  >= 8, else keep the earliest with the highest bonus; at index 0 the
  bonus is the white-space boundary bonus whatever the scheme (fzf's
  `bonusAt`). Boundary terms have their own formula with `_`
  deductions; equal terms `(16 + w)m + w`.
- Prefix, suffix and equal skip leading / trailing white space unless
  the pattern itself starts / ends with white space.

### Fallback and table size

fzf runs v1 when `N × M > 102400` (N = whole candidate runes, before
the window is narrowed) or `M > 1000` (int16 safety). We do the same
with N = max(source runes, folded runes) of the searched candidate, so
we agree with fzf whenever folding does not expand the text, and the
table never exceeds MaxCells. Scores fit int16 for M <= 1000 (at most
26 × 1000 + 20), so the tables are int16 like fzf's.

### Normalization

Per term, the resolved (case, diacritics) mode decides how the
candidate is folded; the Matcher folds a candidate once per distinct
mode, at most four. Each folded rune carries its source byte offset and
the class of its source rune.

- Case: Unicode simple case folding (`unicode.SimpleFold` orbit),
  final sigma to sigma.
- Fold: compatibility decomposition, drop combining marks after Latin,
  Greek and Cyrillic bases, ß/ẞ → ss, ſ → s (text/fts's
  `normalizeTerm` rules), plus fzf's stroke, bar, hook and topbar
  letters that have no decomposition (ł ø đ ħ ŧ ƀ ɨ ʉ ƶ ǥ ɍ ɏ and their
  capitals; the table is generated from fzf's `normalize.go` entries
  that our decomposition rule leaves unchanged, with fzf's licence).
- Respect: NFC.
- Expansion: one rune can decompose to 18 (U+FDFA). The folded text is
  capped at MaxCandidateBytes runes (Truncated set), which bounds
  memory.
- Smart diacritics resolve like fzf: fold unless the lower-cased term
  differs from its folded form.

Known differences from fzf, to be listed in the conformance test:

1. Greek, Cyrillic and compatibility folding (fzf folds Latin only,
   plus fullwidth punctuation); ß/ẞ → ss; ſ → s.
2. Case: fzf lowers only runes of class upper with
   `unicode.To(LowerCase)` (title-case letters such as ǅ are not
   lowered; σ and ς stay distinct); we use simple case folding and map
   ς to σ.
3. SchemePath delimiters are / and \ on every system (fzf: / on Unix,
   both on Windows).
4. Truncation at MaxCandidateBytes (fzf has no cap) and the folded-rune
   term in the fallback test.
5. Exact-term search is linear (all occurrences in one pass) instead of
   fzf's naive restart loop; results are identical.

## API

```go
const DefaultMaxPatternRunes = 512
const DefaultMaxTerms = 64
const DefaultMaxCandidateBytes = 64 << 10
const DefaultMaxCells = 100 * 1024
const DefaultMaxDistanceCells = 16 << 20
var ErrTooLarge, ErrInvalidOption error
type LimitError struct{ Limit string; Max, Got int } // wraps ErrTooLarge

type Case int        // CaseSmart (zero), CaseIgnore, CaseRespect
type Diacritics int  // DiacriticsSmart (zero), DiacriticsFold, DiacriticsRespect
type Scheme int      // SchemeDefault (zero), SchemePath, SchemeHistory
type Options struct {
    Case Case; Diacritics Diacritics; Scheme Scheme
    Extended, Exact bool
    MaxPatternRunes, MaxTerms, MaxCandidateBytes, MaxCells int
}

func Compile(pattern string, opt *Options) (*Pattern, error)
func (p *Pattern) String() string
func (p *Pattern) Empty() bool
func (p *Pattern) Refines(prev *Pattern) bool
func (p *Pattern) Match(candidate string) (Result, bool)
func (p *Pattern) NewMatcher() *Matcher
type Result struct{ Score int; Truncated, Greedy bool }

func (m *Matcher) Pattern() *Pattern
func (m *Matcher) Reset(p *Pattern)
func (m *Matcher) Match(candidate string) (Result, bool)
func (m *Matcher) MatchPositions(candidate string, pos []int) (Result, []int, bool)

type Tiebreak int // ByLength, ByBegin, ByEnd, ByChunk, ByPathname, ByIndex
type RankOptions struct{ Limit int; Tiebreak []Tiebreak }
type Hit struct{ Index int; Result }
func (m *Matcher) Rank(candidates []string, opt *RankOptions) ([]Hit, error)
func (m *Matcher) RankFunc(n int, candidate func(int) string, opt *RankOptions) ([]Hit, error)

type Span struct{ Start, End int }
func AppendSpans(dst []Span, s string, pos []int) []Span

func WithinDistance(a, b string, k int, transpositions bool) (bool, error)
```

Rationale:

- `Compile(pattern, *Options)`, nil = defaults, copied (API.md,
  `fts.New(nil)`). Pattern text never fails; only limits and unknown
  enum values do. `*LimitError` names the limit for callers who show it;
  `ErrTooLarge` for those who branch.
- Pattern (immutable, shared) vs Matcher (scratch, one goroutine,
  `Reset` per keystroke) is what makes "no allocation per candidate"
  possible; `Pattern.Match` uses a pool for one-off calls.
- `Match` without positions is the ranking hot path; positions only
  for displayed hits.
- Byte offsets everywhere (decision); grapheme-safe spans for display.
- Tie-breaks follow fzf exactly, including fzf's odd `begin` (uses the
  smallest end) and hard-coded / and \ for `pathname`. `ByIndex` makes
  "input order only" explicit, so nil and empty Tiebreak mean the same
  (the scheme default). At most three criteria, as fzf.
- Rank returns an error only for bad tie-break lists (ErrInvalidOption),
  rather than panicking on a value that may come from configuration.
- Scores are clamped to 0..65535 (fzf sorts on uint16) and that is what
  `Result.Score` reports, so the documented scale is exact.
- `WithinDistance` returns an error because a huge k on long strings is
  quadratic; it answers at once in the cases that need no table.

Cut on review (may return later, add-only): MergeHits and hidden sort
keys, AppendRank, MatchBytes, package-level Match, AppendRuneIndexes,
Options.Delimiters, Levenshtein, OSA, JaroWinkler, Result.Start/End.

## Errors

| Condition | Error |
|---|---|
| pattern runes > MaxPatternRunes (counted before folding, stops counting early) | `*LimitError{Limit: "MaxPatternRunes"}`, wraps ErrTooLarge |
| terms > MaxTerms | `*LimitError{Limit: "MaxTerms"}` |
| unknown Case / Diacritics / Scheme | wraps ErrInvalidOption |
| unknown, repeated, misplaced (ByIndex not last) or > 3 tie-breaks | Rank / RankFunc: wraps ErrInvalidOption |
| WithinDistance band > DefaultMaxDistanceCells | `*LimitError{Limit: "MaxDistanceCells"}` |

Not errors: long candidates (Truncated), large tables (Greedy),
negative limits in Options (defaults), negative RankOptions.Limit (no
hits). Panics, all documented: nil *Pattern to NewMatcher or Reset,
nil candidate func with n > 0, methods on nil receivers.

## Limits

| Limit | Default | On excess |
|---|---|---|
| MaxPatternRunes | 512 | Compile: LimitError |
| MaxTerms | 64 | Compile: LimitError |
| MaxCandidateBytes | 64 KiB, and as many folded runes | search the prefix, Truncated |
| MaxCells | 102,400 (fzf's) | greedy v1, Greedy |
| term runes > 1000 | fixed (int16 safety) | greedy v1, Greedy |
| DefaultMaxDistanceCells | 16 Mi | LimitError |

Per candidate: O(folded length × modes + terms × length) plus at most
min(Σ m·n, terms × MaxCells) cells; memory per Matcher about
50 × MaxCandidateBytes + 4 × MaxCells bytes (3.6 MB at the defaults),
stated in the Matcher doc. Truncate rather than reject: `data:` URLs in
history are megabytes, and their start is what people type.

## Concurrency

Pattern, Compile, AppendSpans, WithinDistance: safe for concurrent use.
Matcher: one goroutine at a time. No package-level mutable state; the
Matcher pool is per Pattern.

## Boundary with text/fts and text/spell

- text/fts: document index, BM25, query syntax; `word~` uses an
  unexported OSA check (`withinEditsRunes`, search.go) and its own
  `normalizeTerm` (tokenize.go). Nothing exported overlaps.
  `WithinDistance(..., true)` has the same semantics as fts's check.
- text/spell: Hunspell suggestion port (edit generators, n-gram, LCS,
  PHONE), unexported and pinned to Hunspell's output. No overlap and no
  sharing: spell's results must stay identical to Hunspell's.
- Neither may depend on text/fuzzy while it is experimental. A shared
  `internal/fold` is planned (decision below), and text/fts is not
  touched by this package's work.

## Conformance plan

- Reference: fzf v0.65.0, MIT. `testdata/fzf/LICENSE` (fzf's licence)
  and `testdata/fzf/VERSION` sit beside the generated data.
- Generator: `testdata/fzfgen/`, its own `go.mod` requiring
  `github.com/junegunn/fzf v0.65.0`, so radlib-go's module never
  depends on fzf and `go test ./...` stays hermetic (a nested module is
  outside `./...`).
  - Per-term data from fzf's `algo` package: for each scheme, one
    generator process (algo.Init sets globals) runs every term kind
    (v2 with positions, v1, exact, boundary, prefix, suffix, equal)
    over the corpus and writes score, start, end and positions.
  - Whole-pattern data from the fzf binary: `fzf --filter=PAT
    --scheme=S` (and `--tiebreak=...` variants) with
    `FZF_DEFAULT_OPTS`, `FZF_DEFAULT_OPTS_FILE` and
    `FZF_DEFAULT_COMMAND` cleared, for the extended-syntax patterns,
    giving match sets and order.
- Corpus: about 300 lines (file paths, URLs and titles, identifiers,
  command lines, and a small Unicode slice: accented Latin, stroke
  letters, Greek, CJK, emoji, NFD text), synthetic, provenance noted.
  Patterns: about 120 (typical picker queries, random subsequences of
  corpus lines, extended-syntax cases covering every grammar rule above,
  limit cases at M = 1000 and N × M around 102400).
- Test: match sets identical; per-term scores and positions identical,
  and whole-pattern order identical, except the cases listed under
  "Known differences" (recorded in the test with the reason).
- Fold table: generated from fzf's `normalize.go` by the same
  generator, checked in as Go source with fzf's licence notice.

## Property tests

- Positions strictly increasing, at rune starts, and the folded runes
  there spell the folded term as a subsequence (fuzzy) or contiguously
  (exact, prefix, suffix, equal, boundary).
- Monotone: if a plain fuzzy pattern matches, every prefix and every
  subsequence of it matches; `Refines` true implies match-set inclusion
  over the corpus and random patterns.
- v2 and v1 agree on match / no match (no claim about scores).
- `Match` and `MatchPositions` agree on Result.
- Rank output is sorted by the documented order, a permutation of the
  matches; top-K equals the first K of the full ranking; Reset then
  Rank equals a fresh Matcher.
- CaseIgnore unchanged by changing candidate case; DiacriticsFold
  unchanged by NFC/NFD conversion of the candidate.
- WithinDistance equals a plain full-table distance <= k on small
  inputs; symmetric.

## Fuzz plan

- `FuzzCompile(pattern, option bits)`: no panic; error only
  LimitError or ErrInvalidOption; String round-trips.
- `FuzzMatch(pattern, candidate, option bits)`: no panic; positions
  valid; spans valid and grapheme-aligned; Match and MatchPositions
  agree; work bounded, checked with an internal cell and step counter
  against the documented bound (deterministic, no wall clock).
- `FuzzWithinDistance(a, b, k)`: no panic; agrees with the full table
  when under the limit.
- Seeds: corpus lines, invalid UTF-8, U+FDFA runs, "aaaa…" vs
  "aaa…b", patterns at the limits.

## Comparison with Go packages (API ideas only, no code)

- fzf `src/algo`: the reference; internal API over a slab, not a library.
- github.com/sahilm/fuzzy: `Find` with positions and a `Source`
  interface (our RankFunc); simpler bonuses; allocates per candidate.
- github.com/lithammer/fuzzysearch: subsequence test plus Levenshtein
  rank; no positions or bonuses.
- github.com/ktr0731/go-fuzzyfinder: a TUI around a matcher; we provide
  the matcher only.
- github.com/agnivade/levenshtein: full distance; we offer the bounded
  test only.

## Review findings and how they were handled (revision 2)

1. fzf v0.65.0 pinned; bonus rules rewritten from `bonusFor`
   (delimiters and punctuation get word-start bonuses); "/b" 62.
2. DP: floor at 0, consecutive bonus dropped when `s1+b < s2`, one run
   length per cell; "v2 >= greedy" removed.
3. Earliest end wins; example fixed to 62 at runes [0 3 14].
4. v1 when N × M > MaxCells (whole candidate, before narrowing) or
   M > 1000; N counts source and folded runes; int16 justified.
5. Exact: first occurrence with bonus >= 8; boundary formula with `_`
   deductions documented and checked (98 / 95 / 94).
6. Grammar per `parseTerms`: only lone `$` literal; lone ! ^ ' dropped;
   leading `|` literal, trailing dropped; `'foo$` is exact "foo".
   DiacriticsSmart removed from the differences (fzf smart-folds too).
7. Tie-breaks per result.go: ByBegin uses the smallest end minus
   leading white space; ByPathname uses / and \ as fzf; starts are the
   first occurrence of the first rune; at most three; scores clamped to
   0..65535; empty and negation-only patterns rank in input order.
8. Folded text capped at MaxCandidateBytes runes (U+FDFA → 18), memory
   bound restated; stroke letters added; case and sigma differences
   listed.
9. WithinDistance: early false / true, band, cell limit with error.
10. Compile counts raw pattern runes first.
11. Cut list applied; Reset added; Refines made precise.
12. ByIndex added; nil and empty Tiebreak mean the same; out-of-range
    enums give ErrInvalidOption; negative Limit returns no hits.
13. Conformance rewritten: per-scheme algo generator, fzf binary with
    the env cleared, nested-module generator, LICENSE beside data,
    smaller corpus.
14. Bound in the Matcher godoc; one fold per (case, diacritics) mode.

Documentation gate: package doc rewritten as the planned doc in full
(purpose, quick start with expected output and a score walk-through,
when to use something else, Choosing, full scoring model, text, limits,
concurrency, status); every identifier documents behaviour, errors,
concurrency, retention, zero values and units; the extended and
Refines examples fixed; no reference to this file from the docs.

## Decisions (Library Manager, via coordinator, 2026-12-09)

- radlux's fuzzy matching is to be replaced by text/fuzzy; whether it
  needs frecency hooks is checked later when radlux is read (raised by
  the coordinator with the Library Manager). radlux is not in this
  environment.
- Fold = text/fts's rules plus fzf's stroke letters.
- `internal/fold` shared with text/fts: planned; fts switches only in a
  separate change after a per-rune equivalence test. Not touched now.
- Edit distance: WithinDistance only in v0.1.
- MaxCandidateBytes 64 KiB is fine.
- Prefilter / index: later, as a separate type.
- Positions are byte offsets.

## Open questions

1. Rank returning `([]Hit, error)` only for bad tie-break lists: keep,
   or validate tie-breaks in a constructor (`NewRankOptions`) so Rank
   cannot fail?
2. SchemePath treating `\` as a delimiter on Unix (differs from fzf on
   Unix) — acceptable for radui's cross-platform file picker?

## Pick-up notes (paused 2026-12-09 5:50 AM CST)

Josh paused new toolkit packages and asked to save tokens. The builder was stopped mid-revision; its uncommitted work is committed as is (builds, vets). The full list of review findings to finish is in the foreman session; the revision applies the latest review (see the findings section above if present).

## Implementation (2026-12-11)

Contributed from radlux (radon/radlux#3, radlib #52) as the core
slice Josh picked: everything except `Options.Extended` and
`WithinDistance`, which return an error matching
`errors.ErrUnsupported` until a second change adds them. The package
moved back from `internal/sketch/text/fuzzy` to `text/fuzzy`.

What is done: Compile with limits and option checks; folding (case,
diacritics, NFC in respect mode, invalid bytes); v2 table, greedy v1
and exact terms; Match, MatchPositions, Pattern.Match (pooled
Matchers); Rank and RankFunc with top-K; Refines for plain patterns;
AppendSpans.

Conformance (`conformance_test.go`, data from `testdata/fzfgen`, fzf
licence in `testdata/fzf/LICENSE`): 294 synthetic corpus lines and 203
patterns (123 written, 80 random subsequences of corpus lines). Per
term, v2 score, end and positions, v1 and exact score, start and end
equal fzf's `algo` package on 164,552 pairs in each scheme set;
14,494 pairs are skipped because the folding differs (the known
differences below). `fzf --filter` order equals Rank on 2,886
pattern, scheme and tie-break combinations; 171 are skipped for
folding differences.

Findings while implementing, beyond the known differences above:

1. **Search direction.** fzf runs its algorithms backward when the
   tie-breaks name `end` or `pathname` before `begin` (core.go: the
   earliest of those decides), and computes positions (so the start
   used for tie-breaks is the traced one) for `chunk` and `pathname`.
   The sketch said starts are always the first occurrence; that holds
   only without those tie-breaks. Implemented as fzf: Match uses the
   pattern's tie-breaks (SchemePath's default searches backward), Rank
   its effective list. Documented under "Scoring".
2. **Stale table memory in fzf.** FuzzyMatchV2's backtrace reads run
   lengths of cells left of a row's first possible match, which it
   never writes; with fzf's reused slab they hold values from earlier
   candidates, so fzf's positions and (with `pathname` or `chunk`)
   ordering can depend on the previous line. We zero the table, which
   equals fzf with fresh memory; the generator calls FuzzyMatchV2
   without a slab for the same reason. One ranking ("og", path
   scheme) differs from the fzf binary because of this and is listed
   in `knownRankDiffs`.
3. **Smart diacritics and final sigma.** ς folds to σ, but typing it
   should not switch accent folding off, so the smart check ignores
   that mapping ("σισυφος" matches "ΣΊΣΥΦΟΣ").
4. **Stroke letters.** fzf's table lists mostly small letters; the
   generated table adds the missing capitals (Ł → L) so folding does
   not depend on case.
5. **ByPathname** counts the last separator's position in runes (fzf
   mixes a byte index with rune offsets; equal for ASCII).
6. **Truncated candidates**: lengths for tie-breaks are counted over
   the searched part.
7. **NFC segments** in respect mode: a starter and the runes that may
   compose with it (non-zero combining class, Hangul V/T jamo and the
   35 starters that appear second in a canonical decomposition,
   checked against all of Unicode by `TestComposesBackward`) are
   composed together; their folded runes share the segment's offset.

Measured: ranking 1,000 short paths with Limit 20 takes about 0.9 ms;
the worst case at the default limits (64 KiB candidate, 512-rune
pattern, greedy) about 3 ms per candidate with no allocation.

