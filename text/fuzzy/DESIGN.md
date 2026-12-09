# text/fuzzy: design sketch

Status (2026-12-09): stage 1 sketch. Stub API builds; nothing is
implemented. Branch `sketch/fuzzy`.

## Purpose

Fuzzy matching and ranking of short candidates against a typed pattern,
for pickers, command palettes, file finders and address-bar completion.
First users: the niton browser's address bar (history and bookmarks,
URLs and titles) and radui's completion widgets (command palette, file
picker, combo boxes). PLAN lists it as "text/fuzzy: fuzzy matching and
ranking for pickers (radlux fold-in). S."

## Scope

- Subsequence matching with fzf's v2 scoring (optimal alignment) and
  fzf's v1 greedy algorithm as the bounded fallback.
- Matched positions for highlighting, as byte offsets, plus helpers to
  turn them into grapheme-aligned spans or rune indexes.
- Smart / ignore / respect case; smart / fold / respect diacritics and
  compatibility forms; Unicode-aware character classes.
- fzf's extended query syntax as an option.
- Ranking a candidate list: total, stable order (score, tie-breaks,
  index), top-K in O(n log K), merge of sharded rankings, and
  `Pattern.Refines` for incremental narrowing while typing.
- A reusable `Matcher` that allocates nothing per candidate.
- Edit-distance helpers (Levenshtein, OSA, banded `WithinDistance`,
  Jaro-Winkler), since no radlib package exports any (see Boundary).

## Non-goals

- No index. Candidates are scanned each time; for tens of thousands of
  documents with word search use text/fts. (A trigram prefilter could be
  added later as a separate type; see open questions.)
- No typo tolerance inside fuzzy matching: a subsequence either occurs
  or not. Typo tolerance for words is text/fts (`word~`) and spelling
  suggestions are text/spell.
- No goroutines inside the package. Callers parallelise with one
  `Matcher` per goroutine and `MergeHits`.
- No frecency or history weighting. The address bar combines
  `Result.Score` with its own visit statistics.
- No phonetic matching, no transliteration (that is text/translit, on
  PLAN), no locale-specific collation.

## Reference ("standard")

There is no standard. The reference is fzf (github.com/junegunn/fzf,
MIT), `src/algo/algo.go` (`FuzzyMatchV2`, `FuzzyMatchV1`,
`ExactMatchNaive`, `PrefixMatch`, `SuffixMatch`, `EqualMatch`,
`bonusFor`, `Init(scheme)`), `src/pattern.go` (extended syntax,
per-term smart case) and `src/result.go` (tie-breaks). We read it for
the algorithm and constants; no code is copied. The fzf release used
is pinned in `testdata/FZF_VERSION` when conformance work starts.

### Scoring model (fzf v2)

Constants: match 16; gap start -3; gap extension -1; boundary 8;
non-word 8; camelCase / digit 7 (boundary + gap extension); consecutive
4 (-(gap start + gap extension)); first-rune multiplier 2. Boundary
after white space and after a delimiter depend on the scheme:

| Scheme | after white space | after delimiter | delimiters | text starts after |
|---|---|---|---|---|
| default | 10 | 9 | `/,:;\|` | white space |
| path | 8 | 9 | `/` | delimiter |
| history | 8 | 8 | `/,:;\|` | white space |

Character classes, from the original (unfolded) rune: white
(`unicode.IsSpace`), delimiter (in the delimiter set), non-word (other),
lower (`IsLower`), upper (`IsUpper` or `IsTitle`), letter (other
`IsLetter`), number (`IsNumber`). Bonus of a rune given the class of the
rune before it:

1. a letter/number class after white → boundary-white; after delimiter
   → boundary-delimiter; after non-word → 8;
2. else lower→upper, or non-number→number → 7;
3. else the rune is non-word or delimiter → 8; white → boundary-white;
4. else 0.

DP (Smith-Waterman-like, local alignment constrained to the whole
pattern): H[i][j] = best score with pattern rune i matched at candidate
rune j. A match scores 16 + bonus, where the first pattern rune's bonus
is doubled, and within a consecutive run the bonus becomes
max(bonus, 4, bonus of the run's first rune), unless the rune's own
bonus is >= 8 and greater than the run's first, which restarts the run.
Gaps between matches cost -3 then -1 per further rune; leading and
trailing unmatched runes are free. Score = max over the last row; the
alignment is recovered by backtracking from the best cell (latest
column on ties), preferring the consecutive path where it scored. Before
the DP, fzf narrows the candidate to the window between the first
occurrence of the first pattern rune and the last occurrence of the
last pattern rune (an O(n) scan, also the fast reject); we do the same,
which matters for scores only through MaxCells.

Greedy fallback (fzf v1): forward scan for the first subsequence, then
backward scan from its end for the shortest window ending there, then
score that window with the same per-rune rules. Same match set as v2,
possibly lower score and different positions.

Exact terms: every occurrence is found in linear time (KMP or two-way
over the normalized runes, not fzf's naive O(nm) scan), and the
occurrence with the best bonus at its first rune wins (first occurrence
on ties), scored with the per-rune rules. Prefix/suffix/equal score
their window the same way after trimming white space.

The doc comment on `Pattern` restates this model. Worked example,
default scheme, "fbr" against "FooBar": F after text start (white) is a
boundary, 16 + 2×10 = 36; skip "oo", -3 -1; B is lower→upper, 16 + 7 =
23; skip "a", -3; r, 16 + 0 = 16. Total 68, positions 0, 3, 5. Tests pin
the constants with hand-computed cases like this one and check them
against fzf.

### Normalization

Each candidate rune is classified (from the original), then folded
according to the term's resolved modes into zero, one or two runes,
each carrying the byte offset of its source rune:

- case: simple case folding (`unicode.ToLower`, with `unicode.SimpleFold`
  so that e.g. the Kelvin sign matches k); final sigma to sigma. No
  locale tailoring (Turkic dotless i is not special).
- diacritics/compat (fold mode): NFKD of the rune (unicode/norm
  `Decomposition(r, true)`), drop combining marks that follow a Latin,
  Greek or Cyrillic base, ß/ẞ → ss, ſ → s, drop punctuation produced by
  compatibility decomposition only when the source rune was not
  punctuation. These are text/fts `normalizeTerm` rules; fts keeps its
  own copy (see open questions about an `internal/fold`).
- respect mode: pattern and candidate are NFC (a decomposed "é" in a
  candidate composes and does not match "e").

Positions are the source byte offsets, de-duplicated. `AppendSpans`
widens to grapheme clusters with unicode/segment so highlights never
split clusters. Matching itself is per rune, like fzf; matching per
grapheme cluster was considered and rejected: the patterns people type
are runes, fold mode already removes the main reason (accents as marks),
and fzf compatibility would break.

Invalid UTF-8: each bad byte is one rune (U+FFFD for classification,
non-word) that matches only the same byte in the pattern; its position
is its own byte offset.

## API

```go
const DefaultMaxPatternRunes = 512
const DefaultMaxTerms = 64
const DefaultMaxCandidateBytes = 64 << 10
const DefaultMaxCells = 100 * 1024
const DefaultMaxDistanceCells = 16 << 20
var ErrTooLarge = errors.New("fuzzy: input too large")

type Case int        // CaseSmart (zero), CaseIgnore, CaseRespect
type Diacritics int  // DiacriticsSmart (zero), DiacriticsFold, DiacriticsRespect
type Scheme int      // SchemeDefault (zero), SchemePath, SchemeHistory

type Options struct {
    Case Case; Diacritics Diacritics; Scheme Scheme; Delimiters string
    Extended, Exact bool
    MaxPatternRunes, MaxTerms, MaxCandidateBytes, MaxCells int
}

type Pattern struct{ ... }
func Compile(pattern string, opt *Options) (*Pattern, error)
func (p *Pattern) String() string
func (p *Pattern) Empty() bool
func (p *Pattern) Refines(prev *Pattern) bool
func (p *Pattern) Match(candidate string) (Result, bool)   // pooled, concurrent-safe
func (p *Pattern) NewMatcher() *Matcher

type Result struct { Score, Start, End int; Truncated, Greedy bool }
func Match(pattern, candidate string) (score int, ok bool)

type Matcher struct{ ... }
func (m *Matcher) Pattern() *Pattern
func (m *Matcher) Match(candidate string) (Result, bool)
func (m *Matcher) MatchPositions(candidate string, pos []int) (Result, []int, bool)
func (m *Matcher) MatchBytes(b []byte) (Result, bool)

type Tiebreak int    // ByLength, ByBegin, ByEnd, ByChunk, ByPathname
type RankOptions struct { Limit int; Tiebreak []Tiebreak }
type Hit struct { Index int; Result; keys [5]int32 }
func (m *Matcher) Rank(candidates []string, opt *RankOptions) []Hit
func (m *Matcher) RankFunc(n int, candidate func(int) string, opt *RankOptions) []Hit
func (m *Matcher) AppendRank(dst []Hit, n int, candidate func(int) string, opt *RankOptions) []Hit
func MergeHits(limit int, lists ...[]Hit) []Hit

type Span struct{ Start, End int }
func AppendSpans(dst []Span, s string, pos []int) []Span
func AppendRuneIndexes(dst []int, s string, pos []int) []int

func Levenshtein(a, b string) (int, error)
func OSA(a, b string) (int, error)
func WithinDistance(a, b string, k int, transpositions bool) bool
func JaroWinkler(a, b string) (float64, error)
```

Rationale:

- `Compile` + `*Options` (nil = defaults) follows API.md and
  `fts.New(nil)`; only error is `ErrTooLarge`, like `fts.ParseQuery`
  never failing on syntax.
- `Pattern` (immutable, shareable) vs `Matcher` (scratch, one
  goroutine) mirrors the compiled-regexp / per-goroutine-state split and
  is what makes "no allocation per candidate" possible. `Pattern.Match`
  is the convenience path using a `sync.Pool`.
- `Match` without positions is the hot path for ranking (score rows
  only, O(m) memory beyond the candidate); positions are computed only
  for the visible hits.
- Byte offsets everywhere (API.md: units in the name or doc), with
  `AppendRuneIndexes` for rune-addressed UIs and `AppendSpans` for
  grapheme-safe highlighting.
- `Hit` embeds `Result` so `h.Score` reads naturally; unexported sort
  keys let `MergeHits` merge shards without the candidate text. Index
  is the final key, so ranking is a total, stable order.
- `Refines` encodes the property fzf exploits (filter the previous
  result when the query grows) without exposing a cache policy.
- Enum zero values are the defaults (smart case, smart diacritics,
  default scheme). `Tiebreak` starts at 1 so a zero `Tiebreak` is not a
  valid criterion and a nil slice means "scheme default", while an
  empty non-nil slice means index only.
- Edit-distance functions return `(value, error)` because they are
  quadratic and API.md forbids unbounded work on untrusted input;
  `WithinDistance` is the linear, error-free alternative.

## Error model

- `ErrTooLarge` (sentinel): pattern over `MaxPatternRunes`, terms over
  `MaxTerms`, edit distance over `DefaultMaxDistanceCells`. Wrapped with
  `%w` and context, e.g. `fuzzy: pattern of 900 runes: input too large`.
- No syntax errors: every string is a pattern.
- Over-long candidates are not errors: they are truncated
  (`Result.Truncated`) or matched greedily (`Result.Greedy`).
- Panics only for programmer errors: nil `*Pattern`/`*Matcher`, nil
  `candidate` func with n > 0.

## Limits

| Limit | Default | On excess |
|---|---|---|
| MaxPatternRunes | 512 | Compile: ErrTooLarge |
| MaxTerms | 64 | Compile: ErrTooLarge |
| MaxCandidateBytes | 64 KiB | search only the prefix (rune boundary), Truncated |
| MaxCells | 102,400 (fzf's slab) | greedy v1 for that term, Greedy |
| DefaultMaxDistanceCells | 16 Mi | ErrTooLarge |

Per-candidate work is therefore O(MaxCandidateBytes × terms +
min(cells, MaxCells) × terms) and memory per Matcher is bounded by the
same numbers. Zero option values mean the defaults, never "unlimited";
there is no way to disable a limit except setting it very high.

Why truncate rather than reject a long candidate: address-bar history
contains `data:` URLs of megabytes; their scheme and start are what a
user types. Truncation keeps them findable at bounded cost.

## Concurrency

`Pattern`: immutable, safe for concurrent use (including
`Pattern.Match`). `Matcher`: one goroutine at a time. Package functions:
no state, safe for concurrent use. No package-level mutable state; the
`sync.Pool` is per Pattern.

## Boundary with text/fts and text/spell

- text/fts: document index, word tokenization, BM25, query syntax with
  `word~` typo tolerance via an unexported OSA check
  (`withinEdits`/`withinEditsRunes` in search.go) and its own
  normalization (`normalizeTerm` in tokenize.go). Nothing exported
  overlaps. fuzzy reuses the same fold rules so equivalences agree, and
  `OSA` has the same semantics as fts's check.
- text/spell: Hunspell suggestion port (REP/MAP, edit generators,
  n-gram, LCS, PHONE), all unexported and tied to Hunspell's exact
  behaviour. No overlap; spell must not switch to fuzzy's helpers
  because its scores must stay byte-identical to Hunspell's.
- Neither package may depend on text/fuzzy while it is experimental
  (API.md). A later `internal/fold` shared by fts and fuzzy is an open
  question.

## Conformance plan

Reference: fzf, MIT licence, pinned release built with Go (or the
release binary), invoked only by a generator script; default
`go test` stays hermetic.

`testdata/gen_fzf.sh` (planned):

1. Corpus `testdata/corpus.txt`: about 20,000 lines mixing a Go module
   file list, a synthetic URL/title history, camelCase and snake_case
   identifiers, command lines, and a Unicode slice (accented Latin,
   Greek, Cyrillic, CJK, emoji, NFD text). Generated by a script in
   testdata from permissively licensed or synthetic sources; provenance
   recorded beside it.
2. Patterns `testdata/patterns.txt`: about 500, hand-written (common
   picker queries) plus random subsequences sampled from corpus lines
   and random strings, and extended-syntax queries.
3. For each pattern and each scheme (`default`, `path`, `history`) run
   `fzf --filter=PAT --scheme=S --tiebreak=index` and record the
   matched lines in order with scores (fzf has no score output flag;
   use a small Go program linking fzf's `algo` package at the pinned
   version, run outside this module, to emit score and positions per
   line). Store as `testdata/fzf_<scheme>.txt.gz` with the fzf version.
4. The Go test compares: match sets must be identical; scores and
   positions identical when the case and fold modes coincide (ASCII
   patterns; `DiacriticsFold` vs fzf's Latin-only normalize table differ
   on Greek/Cyrillic, recorded as expected differences in a list, as
   text/regex does for V8); order identical with `Tiebreak: []` vs
   `--tiebreak=index`, and with default tie-breaks vs fzf's defaults.

Known intended differences, to list in the test: Greek/Cyrillic and
compatibility folding; `DiacriticsSmart` (fzf folds a pattern with
accents too); `Delimiters` under the path scheme on Windows; truncation
beyond MaxCandidateBytes; exact-term occurrence search being linear
(same result as fzf's naive search).

Edit distance: table tests from the literature (Levenshtein
"kitten"/"sitting" = 3, OSA "ca"/"abc" = 3, Jaro-Winkler
"MARTHA"/"MARHTA" = 0.9611, "DIXON"/"DICKSONX" = 0.8133) and a
cross-check of `OSA <= k` against fts's internal check over the fts
test words (test-only, through a copy, not an import).

## Property tests

- Positions are strictly increasing, each at a rune start in the
  candidate, and the folded runes at those positions spell the folded
  pattern as a subsequence (for fuzzy terms) or a contiguous run (exact
  terms).
- Monotone: if p matches c, every prefix and every subsequence of a
  plain fuzzy pattern p matches c; `Refines` true implies the match set
  is a subset (checked over the corpus).
- Score of the v2 path >= score of the greedy path on the same input;
  both agree on match/no-match.
- `MatchPositions` and `Match` agree on score and ok.
- Rank: output is sorted by the documented order, is a permutation of
  the matches, top-K equals the first K of the full ranking, and
  `MergeHits` of shards equals ranking the whole.
- Case/diacritic: CaseIgnore result is unchanged by changing the case
  of the candidate; DiacriticsFold result unchanged by NFC/NFD
  conversion of the candidate.
- Edit distance: metric axioms (identity, symmetry, triangle for
  Levenshtein), `WithinDistance(a,b,k)` == (`Levenshtein(a,b) <= k`).

## Fuzz plan

- `FuzzCompile(pattern, opts bits)`: no panic; either ErrTooLarge or a
  pattern whose `String` round-trips.
- `FuzzMatch(pattern, candidate, opts bits)`: no panic; positions valid
  (increasing, in range, rune starts); `Spans` valid and grapheme
  aligned; Match/MatchPositions agree; per-call time bounded (the test
  fails if a single match takes more than a budget derived from the
  limits, measured as DP cells visited by an internal counter, not wall
  time, so it is deterministic).
- `FuzzDistance(a, b, k)`: no panic; ErrTooLarge exactly when over the
  cell limit; `WithinDistance` agrees with the full computation.
- Seeds: corpus lines, invalid UTF-8, huge runs of one rune
  ("aaaa…" vs "aaa…b", the DP's worst case), long patterns at the limit.

## Comparison with Go packages (API ideas only, no code)

- github.com/junegunn/fzf `src/algo`: the reference; internal API over
  `util.Chars` and a slab, not meant as a library.
- github.com/sahilm/fuzzy: `Find(pattern, []string) Matches` with
  positions; simple bonuses, not fzf's; allocates per candidate. We take
  the `Source` idea as `RankFunc`.
- github.com/lithammer/fuzzysearch: substring-subsequence match plus
  Levenshtein rank; no positions, no scoring bonuses.
- github.com/ktr0731/go-fuzzyfinder: a full TUI finder around a
  matcher; we provide only the matcher.
- github.com/agnivade/levenshtein, github.com/hbollon/go-edlib: edit
  distances; we add the bounded `WithinDistance` and the cell limit.

## Open questions (reviewer / Library Manager)

1. radlux fold-in: PLAN's "Repo-survey fold-in candidates" lists radlux
   (Josh's app: calculator, fuzzy matching). radlux is not in this
   environment, so its matcher was not read. Should text/fuzzy absorb
   its behaviour (scoring, query syntax, any ranking extras such as
   frecency) or replace it? Someone with radlux access should diff its
   scoring against the model above before stage 2.
2. Diacritic folding scope: fts rules (Latin/Greek/Cyrillic plus
   compatibility) vs fzf's Latin-only table. Proposed: fts rules, with
   the differences listed in conformance. Agree?
3. Should fold rules move to `internal/fold` shared by text/fts and
   text/fuzzy (fts unchanged in behaviour)? That touches a stable
   package, so it needs a reviewer's yes.
4. Edit-distance helpers returning `(int, error)` vs truncating
   silently: is the error worth the ergonomics? Alternative: drop
   Levenshtein/OSA/JaroWinkler from v0.1 and ship only
   `WithinDistance`.
5. `ByChunk` and the exact tie-break definitions should be checked
   against the pinned fzf release's result.go; drop any criterion that
   fzf version lacks.
6. Default `MaxCandidateBytes` 64 KiB: enough for the address bar?
7. Is a trigram prefilter / index type (for 100k+ history entries) in
   scope for this package later, or a separate one?
8. Should radui's completion widgets get `Result` positions as byte
   offsets (proposed) or rune indexes by default?

## Pick-up notes (paused 2026-12-09 5:30 AM CST)

Josh paused large feature work, sketch/* toolkit packages included (Library Manager, 2026-12-09). Stage: API sketch only; nothing implemented. Not yet sent to the Library Manager for approval.

**Done.** First sketch (27ca7a5). Review verdict: revise and re-review. Findings sent to the builder; revision not started.

**Next (review findings to apply).** Reviewer artefacts (fzf sources, check program) were in the session scratchpad and may be gone; rebuild from fzf v0.65.0.
- [must] Pin fzf v0.65.0 and rewrite scoring from it: boundary bonus also for delimiters; DP cells floored at 0; consecutive bonus dropped when s1+b < s2; ties go to the earliest column; v1 fallback when whole-candidate runes × M > 102400 or M > 1000; exact terms stop at the first occurrence with first-rune bonus ≥ 8; 'boundary' formula; grammar fixes (lone $ only literal, leading | literal); tie-break definitions per fzf result.go; fold expansion up to 18 runes; stroke letters ł ø đ ħ; WithinDistance limits; check raw pattern length first.
- [should] Cut from v0.1: MergeHits, AppendRank, MatchBytes, package-level Match, AppendRuneIndexes, Delimiters, Levenshtein/OSA/JaroWinkler, Result.Start/End. Add Matcher.Reset and ByIndex. Conformance generator in testdata/fzfgen (own go.mod), fzf LICENSE beside the data, small corpus.
- Documentation gate: compiling quick start, score scale, a "Choosing" section, fix the extended and Refines examples.

**Open questions.** radlux: replace with fuzzy (ask the Library Manager; read radlux for frecency hooks later). internal/fold shared with text/fts only in a separate change after a per-rune equivalence test.
