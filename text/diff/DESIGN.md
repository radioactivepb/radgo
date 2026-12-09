# text/diff: design (stage 1 sketch)

Status (2026-12-09): API sketch. Every exported identifier is stubbed with
its documentation; bodies return `errUnimplemented` or panic. Nothing here
is implemented yet.

## Purpose

One package for the whole diff toolchain an editor, a VCS front end, a
code review view or a build tool needs:

- compare any two sequences (generic over comparable elements) and texts
  at line, word, grapheme, rune or byte granularity;
- write unified diffs byte-for-byte like GNU diff and git;
- read unified patches (GNU and git), apply them with GNU patch's offset
  and fuzz rules, and report rejects;
- three-way merge with conflict markers (diff3 / git merge-file).

Three-way merge is the largest optional part. It is in the sketch so the
API is reviewed as a whole, but it can land in a second step (see "Order
of work") without changing anything else.

## Non-goals

- Context (`-c`), normal and ed diff formats, for reading or writing.
  Parse returns `ErrUnsupported` for them. (Easy to add later as new
  writers and parser branches; nobody in radlib/radui needs them now.)
- Git binary patches (literal/delta): recognised, recorded as
  `FilePatch.Binary`, never applied.
- Directory walking (`diff -r`), file system access in Apply (patching a
  tree), and git's rename detection. Callers iterate `Patch.Files` and use
  `FilePatch.Path(strip)`; a later `ApplyFS` helper could sit on top.
- `diff -B` (ignore blank-line-only hunks), `-I RE`, side-by-side and
  `--word-diff` porcelain output. Text with `Words` gives the data for a
  word-diff view; the rendering belongs to the caller (radui).
- Interactive patch behaviour (asking about reversed patches). Apply
  reports `HunkResult.Reversed` instead.
- Move detection and semantic (AST) diffs.

## References

- E. W. Myers, "An O(ND) Difference Algorithm and Its Variations",
  Algorithmica 1(2), 1986: section 3 (greedy forward search), section 4b
  (linear-space middle-snake refinement).
- GNU diffutils 3.10 manual: "Unified Format" and "Detailed Unified",
  "Incomplete Lines" (the `\ No newline at end of file` marker),
  "Merging with diff3" and "Marking Conflicts" (diff3 -m, -A, -E, -L).
  GNU diff's `analyze.c` heuristics are described there and in its
  source comments (`TOO_EXPENSIVE`, `discard_confusing_lines`,
  `shift_boundaries`); we reimplement the behaviour, not the code.
- POSIX.1-2024 `diff` utility, "Diff -u or -U Output Format": the
  normative definition of the hunk header (`@@ -l,s +l,s @@`, a count of
  1 omitted, start 0 for an empty range).
- GNU patch 2.7.6 manual: "Imperfect" (offset, fuzz, `-F`, `-l`),
  "Reversed Patches", "Reject Names" and `--reject-format`.
- git 2.43 documentation: `diff-generate-patch` (the `diff --git` header
  and extended headers, C-style quoted names), `git-apply` (no fuzz by
  default), `git-merge-file` (`--diff3`, `--ours/--theirs/--union`,
  `--marker-size`), `--patience`, `--histogram`, `--minimal`,
  `--indent-heuristic`.
- Patience diff: Bram Cohen's description (2010). Histogram diff: JGit's
  `HistogramDiff` documentation and git's `xdiff/xhistogram.c` behaviour.
- S. Khanna, K. Kunal, B. Pierce, "A Formal Investigation of Diff3",
  FSTTCS 2007: the stable/unstable chunk definition Merge3 follows.
- UAX #29 (via `unicode/segment`) for Words and Graphemes.

## API

Files: `diff.go` (core types, Slices, Options, errors, limits), `text.go`
(units, splitting, Text), `unified.go`, `patch.go` (data model, Parse,
writing), `apply.go`, `merge.go` (optional part).

### Core

```go
type Op uint8                 // Equal, Delete, Insert
type Edit struct { Op Op; AStart, AEnd, BStart, BEnd int }
type Script struct { Edits []Edit; Minimal bool }
func (Script) Dist() int
func (Script) Unchanged() bool
func (Script) Group(context int) [][]Edit
type Algorithm uint8          // Myers (zero), Patience, Histogram
type Space uint8              // SpaceExact (zero), SpaceAtEOL, SpaceChange, SpaceAll
type Options struct {
    Algorithm   Algorithm
    MaxElements int
    MaxCost     int
    MaxWork     int64
    IgnoreCase  bool          // text only
    Space       Space         // text only
    StripCR     bool          // text only
}
func Slices[T comparable](a, b []T, opt *Options) (Script, error)
```

Rationale:

- **`Slices`, not `Diff`.** `diff.Diff` stutters (API.md "No stutter").
  `diff.Slices(a, b, nil)` reads like `slices.Equal`, and leaves room for
  `diff.Text`, `diff.Unified`, `diff.Merge`. Open question 1.
- **Edits cover everything, Equal runs included** (like Python difflib's
  opcodes and x/tools' `lcs`). Consumers rendering a view need the equal
  runs anyway, and the invariant "contiguous, non-empty, no two adjacent
  edits with the same Op, Delete before Insert in a replacement" is easy
  to check in tests and fuzzers. There is no Replace op: a Delete followed
  by an Insert is a replacement, as in diff output.
- **`Script.Minimal`** tells callers when the budget made the result
  non-minimal, so a UI can say "approximate diff" instead of guessing.
- **Generic over `comparable`.** Internally every element is interned
  to an int (a `map[T]int32`) once, so the algorithms run on ints and
  Patience/Histogram can count occurrences. A `func(x, y T) bool`
  equality variant is left out: Patience and Histogram need hashing, and
  callers can map elements to comparable keys. Open question 2.
- **`Group(context)`** is the generic form of hunk building (difflib's
  `get_grouped_opcodes`); `Unified` uses the same rule for lines.
- **Text options sit in `Options`** (ignored by Slices, documented) so
  Unified and Merge can embed one `Options` and stay consistent.

### Text

```go
type Unit uint8               // Lines (zero), Words, Graphemes, Runes, Bytes
func SplitLines(s string) []string
func SplitWords(s string) []string
func SplitGraphemes(s string) []string
func Text(a, b []byte, unit Unit, opt *Options) (Script, error)
```

- Tokens are **strings** because they must be comparable to feed
  `Slices`; split results are substrings, so no copy.
- **`Text` returns byte offsets**, whatever the unit, so a highlighter
  can slice the inputs directly; the intended pattern is Lines first,
  then Words inside each replaced block (as GitHub and VS Code do).
- Words are UAX #29 segments (like `text/buffer`'s word movement), not
  git's whitespace-only words: punctuation changes highlight precisely,
  and CJK works.

### Unified output and the patch model

```go
type Patch struct { Preamble string; Files []*FilePatch; Trailer string }
type FilePatch struct {
    OldName, NewName string
    OldTime, NewTime time.Time
    Git bool
    OldMode, NewMode uint32
    OldHash, NewHash string
    Created, Deleted, Renamed, Copied bool
    Similarity int
    Binary bool
    Extra []string
    Hunks []*Hunk
}
type Hunk struct { OldStart, OldLines, NewStart, NewLines int; Section string; Lines []Line }
type Line struct { Op Op; Text string }
func (*Patch) WriteTo(io.Writer) (int64, error);     func (*Patch) String() string
func (*FilePatch) WriteTo(io.Writer) (int64, error); func (*FilePatch) String() string
func (*FilePatch) Path(strip int) string
func (*FilePatch) Reverse() *FilePatch
type UnifiedOptions struct {
    Options
    Context int; NoContext bool
    Section func(line string) bool
    OldTime, NewTime time.Time
    Git bool; Mode uint32; Abbrev int
}
func Unified(oldName, newName string, a, b []byte, opt *UnifiedOptions) (*FilePatch, error)
func FuncLine(line string) bool
type ParseOptions struct { MaxSize int64 }
func Parse(data []byte, opt *ParseOptions) (*Patch, error)
```

- **One data model for writing and reading.** `Unified` builds a
  `FilePatch`; `Parse` returns the same types; `Apply` consumes them;
  `WriteTo` writes them. Round trip `Parse(p.String())` equals `p` is a
  fuzzed property.
- **`Line.Text` keeps its terminator.** A line without `"\n"` is exactly
  an incomplete last line, so `\ No newline at end of file` needs no
  extra flag and cannot get out of sync; CRLF files round-trip.
- **Hunk numbers are 1-based as in the header**, with POSIX's rule for
  empty ranges, so a parsed and a generated hunk compare equal.
- `Context` zero means 3; `NoContext` is the separate flag for `-U0`,
  per API.md (no -1 sentinel).
- Git output computes the `index` blob names itself (SHA-1 of
  `"blob <n>\x00"` + content, `crypto/sha1`), so output matches
  `git diff --no-index` exactly; `Abbrev` zero is git's 7.
- Timestamps: GNU's format `2006-01-02 15:04:05.000000000 -0700` in the
  `time.Time`'s own location. The caller decides the zone (radlib rule:
  times shown to people are US Central; a caller passes
  `t.In(central)`). Zero omits the timestamp, which is also what
  `diff --label` produces.
- Parse is lenient where GNU patch and git apply are (leading and
  trailing garbage, mail headers, `diff -r` command lines, "Only in"
  lines kept verbatim in `Extra`/`Trailer`), strict where silent
  misreading would follow (hunk counts must match).

### Apply

```go
type ApplyOptions struct {
    Fuzz int; NoFuzz, NoOffset, Reverse bool
    Space Space
    MaxLines int; MaxWork int64
}
type ApplyResult struct { Text []byte; Hunks []HunkResult }
func (*ApplyResult) Rejects(f *FilePatch) *FilePatch
type HunkResult struct { Applied bool; Line, Offset, Fuzz int; Reversed bool }
type RejectError struct { Name string; Hunks []int; Total int; Reason string }
func Apply(text []byte, f *FilePatch, opt *ApplyOptions) (*ApplyResult, error)
```

- Defaults are GNU patch's (offset search, fuzz 2); `NoFuzz` gives
  git apply's behaviour; `NoFuzz`+`NoOffset` is strict.
- **Partial success returns both a result and an error**, documented on
  Apply (API.md allows this when the doc says so). This mirrors patch:
  good hunks apply, bad ones go to a `.rej`. `Rejects` builds the `.rej`
  FilePatch, renumbered like patch's unified reject format.
- The per-hunk report gives the same numbers patch prints ("Hunk #2
  succeeded at 14 with fuzz 1 (offset 3 lines)"), which is what the
  conformance test compares.

### Three-way merge (optional part)

```go
type RegionKind uint8   // Unchanged, ChangedOurs, ChangedTheirs, ChangedBoth, Conflict
type Region struct { Kind RegionKind; BaseStart, BaseEnd, OursStart, OursEnd, TheirsStart, TheirsEnd int }
func Merge3[T comparable](base, ours, theirs []T, opt *Options) ([]Region, error)
type ConflictStyle uint8 // StyleMerge (zero), StyleDiff3
type Favor uint8         // FavorNone (zero), FavorOurs, FavorTheirs, FavorUnion
type MergeOptions struct {
    Options
    Style ConflictStyle; Favor Favor
    OursLabel, BaseLabel, TheirsLabel string
    MarkerSize int
    Refine bool
}
type MergeResult struct { Text []byte; Conflicts int; Regions []Region }
func Merge(base, ours, theirs []byte, opt *MergeOptions) (*MergeResult, error)
```

- A conflict is a result, not an error (git merge-file's exit status is
  the conflict count; ours is `res.Conflicts`).
- Identical changes on both sides are taken once (`ChangedBoth`). This is
  what `diff3 -m -E` and git do; plain `diff3 -m` (`-A`) brackets them,
  which we document as a known, intended difference.
- `Refine` moves lines common to ours and theirs out of a conflict's
  edges, approximating git merge-file's zealous merge level; without it,
  regions are exactly diff3's.

## Algorithms and tie-breaking

All algorithms run on interned ints after stripping the common prefix
and suffix.

- **Myers**: the linear-space middle-snake recursion (paper section 4b),
  O((N+M)·D) time, O(N+M) space. Before the search, lines that occur in
  only one input are set aside (GNU's `discard_confusing_lines`, xdiff's
  `xdl_cleanup_records`); this does not change minimality and makes real
  files with many unique lines fast.
- **Per-split cost cap (`MaxCost`)**: when a middle-snake search passes
  D = MaxCost, it splits at the furthest-reaching diagonal, as GNU diff
  does without `--minimal`. Default `max(1024, isqrt(N+M))`.
- **Total work cap (`MaxWork`)**: counts diagonal steps over the whole
  run. When spent, each remaining region becomes prefix/suffix plus one
  Delete and one Insert, in linear time. Deterministic: no wall clock
  (a time budget would make output depend on machine load, which breaks
  reproducible patches and caching). `Minimal` is false whenever either
  cap fired.
- **Patience** and **Histogram** follow git's xdiff: histogram's chain
  limit of 64 occurrences falls back to Myers for that region; patience
  falls back to Myers where no unique common lines exist.
- **Boundary shifting**: among equal-cost scripts, a change block is slid
  to a canonical position (GNU's `shift_boundaries` rule for Myers; git's
  `xdl_change_compact` for Patience/Histogram). This is what makes
  byte-exact comparison with the reference tools possible. git's indent
  heuristic is not implemented in v1 (open question 3).

## Error model

| Error | When |
|---|---|
| `ErrTooLarge` (wrapped, message names the limit) | `MaxElements`, `ApplyOptions.MaxLines`, `ParseOptions.MaxSize`, `ApplyOptions.MaxWork` |
| `ErrUnsupported` (wrapped) | context/normal/ed diffs in Parse; Apply on a Binary FilePatch |
| `*SyntaxError{Line, Msg}` | malformed unified patch |
| `*RejectError{Name, Hunks, Total, Reason}`, `errors.Is(err, ErrRejected)` | some hunks did not apply; result still returned |

Messages start with `diff:`. Bad input never panics. Programmer errors
that panic, named in the docs: a negative `strip` in `Path`, and
`Rejects` given a different FilePatch than the one applied (documented as
a precondition).

## Limits for untrusted input

| Limit | Default | Field (zero = default) | Over the limit |
|---|---|---|---|
| Elements (lines/tokens) per input | 2,097,152 | `Options.MaxElements` | `ErrTooLarge` |
| Myers per-split cost | max(1024, √(N+M)) | `Options.MaxCost` | non-minimal split (no error) |
| Myers total work | 2^30 diagonal steps | `Options.MaxWork` | linear fallback, `Minimal=false` |
| Patch size | 64 MiB | `ParseOptions.MaxSize` | `ErrTooLarge` |
| Lines of text to patch | 2,097,152 | `ApplyOptions.MaxLines` | `ErrTooLarge` |
| Hunk search work | 2^28 line comparisons | `ApplyOptions.MaxWork` | `ErrTooLarge` |

Parse is linear in its input, so MaxSize bounds hunks, lines and files.
Apply's search is O(lines × hunks) in the worst case; context lines are
compared via interned line ids so each comparison is O(1), and the work
cap bounds the rest. Merge runs two diffs plus a linear walk and uses
the diff limits.

Memory: O(N+M) ints for the diff state plus the interning map; no
quadratic tables anywhere (the O(N·M) LCS table exists only in tests).

## Concurrency

No package-level mutable state. All functions are safe for concurrent
use. Results do not alias inputs except `Split*` (substrings of the
argument, documented). `Patch` values are plain data: concurrent reads
are safe, writes need the caller's synchronisation.

## Conformance plan

Reference implementations (oracles only; we copy no code):

- GNU diffutils 3.10 (`diff`, `diff3`), GPL-3.0-or-later,
  https://www.gnu.org/software/diffutils/
- git 2.43.0 (`git diff --no-index`, `git merge-file`, `git apply`),
  GPL-2.0, https://git-scm.com/
- GNU patch 2.7.6, GPL-3.0-or-later, https://www.gnu.org/software/patch/

All three are installed in the sandbox. Their *outputs* on our own
inputs are facts about those inputs and carry no licence obligation; no
tool source or test suite is vendored. This is recorded in
`testdata/README` with the tool versions.

Layout, following `encoding/ini/testdata/configparser`:

- `testdata/gen.py` (`python3 -I gen.py OUT_DIR SEED COUNT`): writes
  input pairs and triples. Seeds: hand-written texts (prose, code,
  CRLF files, files without a final newline, empty files, single
  lines, long runs of repeated lines, blank-line-heavy files) plus Go
  source files from `$GOROOT/src` (BSD-3-Clause; read at generation time,
  not committed). Mutations: line insert/delete/replace/move/duplicate,
  whitespace and case edits, newline-at-EOF toggling, CRLF toggling,
  small alphabets (2-4 distinct lines) to force many equal-cost scripts.
- `testdata/ref.sh OUT_DIR`: runs the tools over the generated cases:
  `diff -u --minimal` (and `-U0`, `-U1`, `-i`, `-b`, `-w`, `-Z`,
  `--strip-trailing-cr`, `-p`, `--label`), `git diff --no-index
  --no-color --no-indent-heuristic` with `--minimal`, `--patience`,
  `--histogram`; `patch` (with `-F0/1/2/3`, `-R`, `-l`,
  `--reject-format=unified`, `--dry-run --verbose` to capture "Hunk #n
  succeeded at L with fuzz F (offset O lines)" and FAILED lines);
  `diff3 -m -E` and `diff3 -m -A` with `-L` labels; `git merge-file -p`
  with and without `--diff3`, `--ours/--theirs/--union`.
- `diff_test.go` gated by `DIFF_REF=<out dir>` (skips otherwise, so
  `go test ./...` stays hermetic), plus a small committed golden set
  (`testdata/golden/`, a few hundred cases, regenerated by the same
  scripts) that runs in the default test.

Pass criteria:

1. Every Unified output applies to its input with `patch` at fuzz 0 and
   offset 0 and with `git apply --check`, and with our Apply.
2. Myers distance equals the +/- line count of `diff --minimal` on every
   case (minimality cross-check against the reference).
3. Byte-identical output to `diff -u --minimal` (Myers) and to
   `git diff --no-index --{patience,histogram}`; every remaining
   difference is a documented tie-break and is listed in `diff_test.go`
   like `encoding/ini`'s known differences.
4. Apply: same text, same applied/rejected hunks, same line/offset/fuzz
   numbers and same `.rej` contents as GNU patch on patches applied to
   mutated originals (lines added and removed near hunks, context edits
   to force fuzz, already-applied patches for `Reversed`).
5. Parse: round trip on `git log -p` of this repository, `git
   format-patch` series, and `diff -ruN` of directory trees.
6. Merge: equal to `diff3 -m -E` (StyleMerge) and `diff3 -m -A`
   (StyleDiff3, except identical changes), and with `Refine` to
   `git merge-file`; differences classified and listed.

## Property tests (hermetic)

- **Minimality**: for random sequences up to 12 elements over 2-5
  symbols (exhaustive for tiny sizes), `Slices(...).Dist()` with
  `MaxCost` large equals `len(a)+len(b)-2·LCS(a,b)` from an O(N·M)
  dynamic-programming table, and `Minimal` is true.
- **Validity** of every script (all algorithms, all units, and with
  `MaxCost=1` and a tiny `MaxWork` to force the fallbacks): applying the
  edits to a gives b; the invariants on `Script` hold; Equal edits really
  are equal (modulo the text options).
- Patience and Histogram are never shorter than Myers' minimal distance.
- `Group`: groups cover every change, context trimmed, merge rule
  `≤ 2·context`.
- `Apply(a, Unified(a, b)) == b`, `Apply(b, Unified(a, b).Reverse()) ==
  a`, with `NoFuzz`+`NoOffset`.
- Merge laws: `Merge(b, b, x) == Merge(b, x, b) == Merge(b, x, x) == x`
  with no conflicts; swapping ours and theirs swaps the sides of every
  conflict.
- `Split*` tokens join back to the input.

## Fuzz plan

- `FuzzParse`: arbitrary bytes never panic and stay within limits;
  successful parses round-trip `Parse(p.String())` to an equal Patch.
- `FuzzDiffApply`: two byte inputs → `Unified` (each algorithm chosen
  from a fuzz byte) → `String` → `Parse` → `Apply` strict gives b, and
  reversed gives a; also `Text` validity per unit.
- `FuzzApply`: an arbitrary patch against an arbitrary text with fuzz up
  to 3: no panic, work within `MaxWork`, every applied hunk's new lines
  appear in the output at the reported place.
- `FuzzMinimal`: small inputs, Myers distance equals the DP distance.
- `FuzzMerge`: the merge laws above, and the output always parses into
  regions that reproduce ours/theirs where unconflicted.

Seed corpora come from the golden set.

## Comparison with Go packages (ideas only)

- `golang.org/x/tools/internal/diff` (and `.../lcs`): byte-offset edits
  and unified output; internal, so not importable. Taken: byte-offset
  edits for text.
- Go's `internal/diff`: anchored (patience-like) diff for test output.
  Taken: patience as a readable default for code is popular, but we keep
  Myers as default to match GNU/git.
- `github.com/pmezard/go-difflib`: Python difflib port, unified output,
  non-minimal SequenceMatcher. Taken: grouped opcodes (`Group`).
- `github.com/sergi/go-diff`: diff-match-patch, character diffs and
  Bitap fuzzy patching in its own patch format. Not taken: its own format
  and fuzzy matching are not GNU-compatible.
- `github.com/bluekeyes/go-gitdiff`: parses git patches with extended
  headers, strict apply only. Taken: the git header fields in
  `FilePatch`; we add fuzz/offset and rejects.
- `github.com/sourcegraph/go-diff`: unified diff parser with
  extended-header passthrough. Taken: keep unknown headers verbatim
  (`Extra`).
- `github.com/epiclabs-io/diff3`: diff3 merge over strings. Taken:
  region classification exposed separately (`Merge3`).

None offers generic sequences, line/word/grapheme units, GNU patch fuzz
semantics with reject reports, untrusted-input limits and three-way merge
in one consistent API.

## Order of work

1. Myers + Script + Slices + Text + property tests.
2. Unified writer (GNU and git headers) + conformance vs diff/git.
3. Parse + round trip + FuzzParse.
4. Apply + conformance vs GNU patch + FuzzApply.
5. Patience, Histogram + conformance vs git.
6. Merge3/Merge (optional part) + conformance vs diff3/git merge-file.

## Open questions

1. `diff.Slices` vs `diff.Diff` (stutter rule) vs `diff.Compare`?
2. Do we want `SlicesFunc[T any](a, b, eq)` (Myers only), or is "map to
   comparable keys" enough?
3. Which tie-breaking is the default for Myers: GNU diff's (proposed,
   because `diff -u` is the reference format) or git's (xdiff compaction
   plus the indent heuristic, git's default since 2.14)? A
   `Compat`/`Heuristic` option could select later; adding it is
   backwards compatible.
4. Is a deterministic work budget (proposed) enough, or does someone
   need a `context.Context` deadline variant (`SlicesContext`) for
   interactive UIs?
5. Default limits: 2M lines per side and 2^30 steps (about 1 s) - right
   for an editor and for a server diffing uploads?
6. Should Apply also take a whole `Patch` against an `fs.FS`-like
   interface (create, delete, rename), or stay per file?
7. Merge `Refine`: is approximating git's zealous level enough, or should
   we target git merge-file byte-for-byte (its `XDL_MERGE_ZEALOUS_ALNUM`
   level rules) as the only behaviour?
8. Should `Words` also offer git's whitespace-delimited words (a second
   unit, `Fields`) for `--word-diff` compatibility?

## Pick-up notes (paused 2026-12-09 5:30 AM CST)

Josh paused large feature work, sketch/* toolkit packages included (Library Manager, 2026-12-09). Stage: API sketch only; nothing implemented. Not yet sent to the Library Manager for approval.

**Done.** First sketch (3db13e0). Independent review verdict: revise and re-review. Findings were sent to the builder; the revision had not started (no changes in the work tree).

**Next (the whole review, to apply).** Scope v0.1 = Myers, Slices, Text, Group, Unified, Parse, Apply; stage 2 Histogram/Patience; stage 3 Merge.
- [must] one shared MaxWork budget for all algorithms and fallbacks; explicit stacks, no recursion; default 2^28.
- [must] drop or measure the "cost cap 1024 as GNU" claim; Group is for Slices scripts (Text holds byte offsets); "applies to a giving b" false with IgnoreCase/Space/StripCR; keep raw header text instead of time.Time, epoch timestamp marks missing files in GNU -N; ErrUnsupported vs Parse docs; reject out-of-range enums, document unhashable Slices[any] panic and bad hunk counts in WriteTo.
- [must] licence hygiene: write GNU patch's undocumented rules as a black-box spec from running the tools; no GNU/xdiff source reading (JGit HistogramDiff, EDL, is fine).
- [should] Apply details (reverse only on first hunk, CRLF patches, indentation, -l semantics, HunkResult.Line), git header order and TAB rules, empty-range start, Parse leniency on stripped context lines, unify MaxLines/MaxElements.
- Documentation gate: "when not to use", glossary (hunk, context, fuzz, offset), aliasing and concurrency of results.
- Git index hashes stay; let callers supply hashes (SHA-256 repos).

**Open questions (decided by reviewer, foreman agreed).** Keep `Slices`; no SlicesFunc; GNU tie-breaking; no context parameter; Apply per file, ApplyFS later; Refine left out of v0.1 unless it matches git merge-file exactly; Fields unit later.
