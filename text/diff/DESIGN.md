# text/diff: design (sketch, revision 2)

Status (2026-12-09): API sketch, revised after the independent review
and the documentation gate. Every exported identifier is stubbed with
full documentation; nothing is implemented. The planned package doc is
`doc.go` in full.

## Purpose

One package for the diff toolchain an editor, a code review view, a test
helper or a build tool needs: compare two versions of a text (or of any
sequence), write the result as a unified diff that patch and git apply
accept, read such patches, and apply them with patch's tolerance for
texts that have moved on a little.

## Stages

| Stage | Contents | Stubs in this sketch |
|---|---|---|
| 1 (v0.1) | Myers, `Slices`, `Text`, `Split*`, `Script.Group`, `Unified`, `Parse`, `FilePatch.WriteTo`/`Reverse`/`Path`, `Apply`, `Rejects` | yes |
| 2 | `Patience`, `Histogram` algorithms | constants only, documented "stage 2, returns ErrUnsupported" |
| 3 | three-way merge: `Merge3`, `Merge` | yes, documented "stage 3", return `ErrUnsupported` |

Later stages are add-only: new constants and functions, no change to
stage 1 signatures or meanings.

## Non-goals

- Context (`-c`), normal and ed diff formats (Parse: `ErrUnsupported`).
- Git binary patches: recognised and recorded as `FilePatch.Binary`,
  never applied (`ErrUnsupported`).
- Directory trees, file system access, git rename detection. An
  `ApplyFS` helper may come later on top of per-file Apply.
- `diff -B` (blank-line-only hunks), `-I RE`, side-by-side output,
  git `--word-diff` porcelain. `Text` with `Words` gives the data for a
  word view; rendering is the caller's.
- Interactive behaviour of patch (asking about reversed patches): Apply
  reports instead.
- Move detection, semantic diffs.

## References and licence hygiene

Specifications and papers (read freely):

- E. W. Myers, "An O(ND) Difference Algorithm and Its Variations",
  Algorithmica 1(2), 1986: section 3 (greedy search), section 4b
  (linear space, middle snake).
- POSIX.1-2024, `diff` utility, "Diff -u or -U Output Format": hunk
  line syntax, a count of 1 omitted, the start of an empty range being
  the line before it (0 only at the top of the file).
- GNU diffutils 3.10 manual (user documentation, not source): "Unified
  Format", "Incomplete Lines", "Merging with diff3", "Marking Conflicts".
- GNU patch 2.7 manual and man page: offset, fuzz, `-F`, `-l`, `-R`,
  `-N`, reject files.
- git 2.43 documentation: `diff-generate-patch`, `git-apply`,
  `git-merge-file`, `--patience`, `--histogram`.
- Bram Cohen's description of patience diff; JGit's `HistogramDiff`
  (Eclipse Distribution Licence, BSD-style: may be read).
- S. Khanna, K. Kunal, B. Pierce, "A Formal Investigation of Diff3"
  (2007) for stage 3.
- UAX #29 through `unicode/segment`.

**The implementer has not read and must not read the source of GNU
diffutils, GNU patch or git's xdiff (GPL/LGPL).** Every behaviour we
match that the manuals leave out is specified below as a black-box rule,
found by running the installed tools (diffutils 3.10, patch 2.7.6, git
2.43.0) on small inputs, and is checked by the conformance tests. Where
a rule is not known yet, the conformance harness finds it the same way
and this file is updated before the code.

## API (stage 1)

### Core: `diff.go`

```go
var ErrTooLarge, ErrUnsupported, ErrInvalid, ErrRejected error
type LimitError struct { Limit string; Max int64 }        // Is(ErrTooLarge)
const DefaultMaxElements = 1<<21; DefaultMaxCost = 4096; DefaultMaxWork = 1<<28
const DefaultContext = 3; DefaultMaxPatchSize = 64<<20; DefaultFuzz = 2
const DefaultMaxApplyWork = 1<<28; DefaultMarkerSize = 7
type Op uint8                                               // Equal (zero), Delete, Insert
type Edit struct { Op Op; AStart, AEnd, BStart, BEnd int }
type Script struct { Edits []Edit; Minimal bool }
func (Script) Dist() int
func (Script) Unchanged() bool
func (Script) Group(context int) [][]Edit
type Algorithm uint8                                        // Myers (zero); Patience, Histogram: stage 2
type Space uint8                                            // SpaceExact (zero), SpaceAtEOL, SpaceChange, SpaceAll
type Options struct {
    Algorithm Algorithm; MaxElements int; MaxCost int; MaxWork int64
    IgnoreCase bool; Space Space; StripCR bool              // text comparisons only
}
func Slices[T comparable](a, b []T, opt *Options) (Script, error)
```

- **Name `Slices`** (decided): `diff.Diff` stutters; `diff.Slices` reads
  like `slices.Equal`. No `SlicesFunc` (decided): Patience/Histogram need
  hashing; callers map elements to comparable keys.
- **Edits cover everything**, Equal runs included: contiguous, non-empty,
  no two neighbours with the same Op except Delete-then-Insert (a
  replacement). Easy to render and to check in tests.
- **`Group` counts in the script's unit**: it is for Slices scripts
  (lines from `SplitLines`); on a Text script it would count bytes, as
  its doc says.
- **`Slices` with an interface type** panics if an element's dynamic type
  is not comparable, exactly like a map key. Documented as a programmer
  error.
- **Options are a pointer, nil = defaults**, copied by every call, so
  one value can be shared.

### Text: `text.go`

```go
type Unit uint8                                             // Lines (zero), Words, Graphemes, Runes, Bytes
func SplitLines(s string) []string
func SplitWords(s string) []string
func SplitGraphemes(s string) []string
func Text(a, b []byte, unit Unit, opt *Options) (Script, error)
```

- Tokens are strings (comparable, so they go straight into `Slices`;
  substrings, so no copy).
- `Text` returns byte offsets for direct highlighting. With ignore
  options an Equal edit may join ranges of different lengths
  (documented on `Edit` and `Text`).
- Words are UAX #29 segments, as `text/buffer` uses for word movement.

### Patches: `patch.go`, `unified.go`

```go
type Patch struct { Preamble string; Files []*FilePatch; Trailer string }
type FilePatch struct {
    Before string
    OldName, NewName string
    OldStamp, NewStamp string                              // raw header text after the tab
    Git bool
    OldMode, NewMode uint32
    OldHash, NewHash string
    Created, Deleted, Renamed, Copied bool
    Similarity, Dissimilarity int
    Binary bool
    Extra []string
    Hunks []*Hunk
}
type Hunk struct { OldStart, OldLines, NewStart, NewLines int; Section string; Lines []Line }
type Line struct { Op Op; Text string }                    // Text keeps its line end
func (*Patch) WriteTo(io.Writer) (int64, error);     func (*Patch) String() string
func (*FilePatch) WriteTo(io.Writer) (int64, error); func (*FilePatch) String() string
func (*FilePatch) Path(strip int) string
func (*FilePatch) Reverse() *FilePatch
type ParseOptions struct { MaxSize int64; KeepCR bool }
func Parse(data []byte, opt *ParseOptions) (*Patch, error)
type SyntaxError struct { Line int; Msg string }
func FormatTimestamp(t time.Time) string
func ParseTimestamp(s string) (time.Time, error)
type UnifiedOptions struct {
    Options
    Context int; NoContext bool
    Section func(line string) bool; NoSection bool
    OldStamp, NewStamp string
    Git bool; OldMode, NewMode uint32; OldHash, NewHash string; Abbrev int
}
func Unified(oldName, newName string, a, b []byte, opt *UnifiedOptions) (*FilePatch, error)
func FuncLine(line string) bool
```

- **One data model** for writing, reading and applying.
  `Parse(p.String())` equals `p` (fuzzed).
- **`Line.Text` keeps its line end**: no `"\n"` means "incomplete last
  line", so the `\ No newline at end of file` marker needs no flag that
  could get out of sync; CRLF files round-trip.
- **Stamps are raw strings** (review finding 5): headers keep their exact
  text whatever format a tool used; `FormatTimestamp`/`ParseTimestamp`
  convert. Callers choose the zone (radlib rule: times shown to people are
  US Central, so a caller passes `FormatTimestamp(t.In(central))`).
- **Created/Deleted** come from git's mode lines, `/dev/null`, or, as
  `diff -N` writes a missing file (observed: the file's own name with
  stamp `1970-01-01 00:00:00.000000000 +0000` under UTC and
  `1969-12-31 18:00:00.000000000 -0600` under `TZ=America/Chicago`: the
  epoch in diff's local zone), an epoch stamp together with empty `-0,0` /
  `+0,0` ranges on that side.
- **Git hashes**: computed SHA-1 blob names by default (matches `git diff
  --no-index`), or supplied by the caller (SHA-256 repositories).
- `Context` zero means 3, `NoContext` is the separate flag for `-U0`
  (API.md: no -1 sentinels).
- `Unified` with `IgnoreCase`/`Space`/`StripCR`: equal-comparing lines are
  context from `a`, so Apply gives `b` only up to the ignored differences
  (documented; such cases are excluded from round-trip tests).

### Apply: `apply.go`

```go
type ApplyOptions struct {
    Fuzz int; NoFuzz, NoOffset, Reverse, IgnoreBlanks bool
    MaxElements int; MaxWork int64
}
type ApplyResult struct { Text []byte; Hunks []HunkResult }
func (*ApplyResult) Rejects(f *FilePatch) *FilePatch
type HunkResult struct { Applied bool; Line, Offset, Fuzz int; Reversed bool }
type RejectError struct { Name string; Hunks []int; Total int; Reason string } // Is(ErrRejected)
func Apply(text []byte, f *FilePatch, opt *ApplyOptions) (*ApplyResult, error)
```

- Defaults are patch's (offset search, fuzz 2); `NoFuzz` is git apply's
  behaviour; `NoFuzz`+`NoOffset` is strict.
- Partial success returns a result **and** a `*RejectError`, as the doc
  states (API.md allows this when documented).
- `IgnoreBlanks` replaces `Space` here (finding 9): patch `-l` only
  treats spaces and tabs, which differs from diff's white space set.
- `MaxElements` (finding 13) uses the same name as `Options`.

### Three-way merge (stage 3): `merge.go`

```go
type RegionKind uint8   // Unchanged, ChangedOurs, ChangedTheirs, ChangedBoth, Conflict
type Region struct { Kind RegionKind; BaseStart, BaseEnd, OursStart, OursEnd, TheirsStart, TheirsEnd int }
func Merge3[T comparable](base, ours, theirs []T, opt *Options) ([]Region, error)
type ConflictStyle uint8 // StyleMerge (zero), StyleDiff3
type Favor uint8         // FavorNone (zero), FavorOurs, FavorTheirs, FavorUnion
type MergeOptions struct { Options; Style ConflictStyle; Favor Favor; OursLabel, BaseLabel, TheirsLabel string; MarkerSize int }
type MergeResult struct { Text []byte; Conflicts int; Regions []Region }
func Merge(base, ours, theirs []byte, opt *MergeOptions) (*MergeResult, error)
```

- A conflict is a result, not an error (`res.Conflicts`).
- Identical changes on both sides are taken once (`ChangedBoth`).
  Observed: `diff3 -m -E` and `git merge-file` do this; plain `diff3 -m`
  (`-A`) brackets identical changes as a conflict. StyleMerge is compared
  with `diff3 -m -E`, StyleDiff3 with `git merge-file --diff3`.
- `Refine` (git's "zealous" conflict shrinking) is left out (decided): it
  would have to match `git merge-file` exactly, which needs a black-box
  spec first. It can be added later as a new field.

## Bad input and errors

| Error | When |
|---|---|
| `*LimitError` (matches `ErrTooLarge`) | `Options.MaxElements`, `ApplyOptions.MaxElements`, `ParseOptions.MaxSize`, `ApplyOptions.MaxWork` |
| `ErrUnsupported` (wrapped) | Parse: context, normal, ed diffs. Apply: Binary FilePatch. Stage 2/3 features before they land. |
| `ErrInvalid` (wrapped) | enum option outside its constants (`Algorithm`, `Space`, `Unit`, `ConflictStyle`, `Favor`); FilePatch that cannot be written or applied (counts not matching lines, unordered/overlapping hunks, unknown `Line.Op`, misplaced `"\n"`, empty Text); merge label with a newline; `ParseTimestamp` on an unknown format |
| `*SyntaxError{Line, Msg}` | malformed unified patch, including line numbers that overflow `int` |
| `*RejectError` (matches `ErrRejected`) | some hunks did not apply; result still returned |

Git binary patches are **not** an error in Parse (they give a Binary
FilePatch); the old inconsistency between the `ErrUnsupported` and
`Parse` docs is gone (finding 6).

Panics, all documented programmer errors: `Path` with a negative strip,
`Rejects` with a FilePatch whose hunk count differs from the result,
`Slices`/`Merge3` with incomparable dynamic element types.

## Limits and the shared work budget

| Limit | Default | Field (zero = default) | Over the limit |
|---|---|---|---|
| Lines/tokens per input | 2,097,152 | `Options.MaxElements`, `ApplyOptions.MaxElements` | `*LimitError` |
| Rounds per Myers split | 4096 | `Options.MaxCost` | split at the furthest point; `Minimal=false` |
| Total diff work | 2^28 units | `Options.MaxWork` | linear finishing pass; `Minimal=false` |
| Patch size | 64 MiB | `ParseOptions.MaxSize` | `*LimitError` |
| Hunk placement work | 2^28 comparisons | `ApplyOptions.MaxWork` | `*LimitError` |

**One budget per call** (finding 1). `Options.MaxWork` is a single counter
charged by every part of a call: interning (one unit per element), the
removal of common prefix and suffix, Myers search steps, and in stage 2
the Patience/Histogram occurrence counting, longest-increasing-run search
and their Myers fallbacks; Merge's two diffs share one counter. When it
reaches zero, every region not yet compared is finished by the linear
pass (common prefix and suffix kept, the rest one Delete plus one
Insert). That pass costs O(remaining N+M), is not charged, and cannot
fail, so a diff never errors for lack of work and its result is
deterministic.

Cost of a call is therefore bounded by MaxWork + O(N+M), with memory
O(N+M) plus the interning table. Example worst case: reversed input
(every line distinct, b = a reversed) has no common subsequence longer
than one, so Patience finds no anchors and falls back to Myers over the
whole input, with D = N+M; the budget makes that cost at most MaxWork
before the linear pass.

**No recursion** (finding 1). Myers' divide and conquer, Patience and
Histogram all keep an explicit stack of pending regions on the heap
(bounded by O(N+M) entries), because exhausting the goroutine stack is a
fatal error in Go and recursion depth would depend on the input.

**`MaxCost` default, measured** (finding 2). The first sketch's claim
"1024, as GNU diff does" is dropped. Black-box measurement with diffutils
3.10: pairs of random 20-symbol line sequences of length N each, counting
changed lines of `diff` against `diff --minimal`:

| N | diff | diff --minimal |
|---|---|---|
| 6000 | 7694 | 7694 |
| 8000 | 10234 | 10232 |
| 12000 | 15354 | 15338 |
| 16000 | 20500 | 20460 |

The first non-minimal result appears when the top split needs about
D/2 = 5100 rounds and not at about 3850, consistent with a fixed cap near
4096 at these sizes. We take 4096 as our own default and **do not claim
to reproduce GNU's split choice** past the cap; conformance compares with
`diff --minimal`, where no cap applies. Our cap does not grow with input
size; a reviewer who wants GNU's growth for huge inputs can measure it the
same way.

Apply: line comparisons use interned line ids (O(1) each); the search is
O(lines × hunks) at worst, which `ApplyOptions.MaxWork` bounds, including
the reversed check of the first hunk.

Parse: linear; `MaxSize` bounds files, hunks and lines.

## Black-box specification: diff and git output

Observed with diffutils 3.10 and git 2.43.0; the conformance harness
extends this list.

- Tie-breaking: of equal-length scripts, both tools put an inserted or
  deleted block as late as it can slide (`x` → `x x` inserts line 2;
  `a b c` → `a b c b c` inserts lines 4-5; `{ A }` → `{ A } { B }`
  inserts lines 4-6). Our Myers output slides change blocks down the
  same way after the search; the exact rule is pinned by the
  small-alphabet conformance cases (`diff -u --minimal`).
- Empty range start: insertion after line 1 is `@@ -1,0 +2 @@`; deleting
  line 1 is `@@ -1 +0,0 @@`.
- `diff -p` section text: at most 40 bytes. git's: at most 80 bytes, and
  git shows a section by default with the same "starts with a letter,
  `_` or `$`" rule (`FuncLine`).
- Names: diff 3.10 puts names containing a space in double quotes
  (`--- "x2/s p"<TAB>stamp`); git does not quote spaces but ends such
  names with a TAB on `---`/`+++` lines. Both quote C-style for `"`,
  `\` and control characters.
- git headers: a `/dev/null` side gives `diff --git a/n b/n` (the
  existing name on both sides), `new file mode 100644` /
  `deleted file mode 100644`, `index 0000000..45b983b` without a mode,
  and `--- /dev/null`. A new empty file has no `---`/`+++` lines at all.
  A mode change gives `old mode`/`new mode` lines and an `index` line
  without a mode; a mode-only change has no `index` line and no hunks.
  Order: mode lines, similarity/dissimilarity, rename/copy, index.
- diff writes nothing for equal files; a non-git FilePatch with no hunks
  writes nothing.

## Black-box specification: patch (Apply)

Observed with GNU patch 2.7.6 (`--dry-run --verbose`):

1. Printed line: "Hunk #n succeeded at L" gives L = the hunk's
   `NewStart` plus its offset, i.e. the line in the **patched** text
   (`@@ -27,7 +30,7 @@` applied one line lower prints 31).
   `HunkResult.Line` is that number.
2. Offset search then fuzz: a hunk that fits exactly elsewhere applies
   with "(offset N lines)"; one whose outer context changed applies with
   "with fuzz N"; `-F1` vs default `-F2` limits it.
3. Short context means anchored: a hunk with 1 line of context before
   and 3 after (made at the top of a file) applied to the file with one
   extra line on top needs fuzz 2 ("succeeded at 2 with fuzz 2 (offset 1
   line)") and fails with `-F1`; symmetric for the end of the file.
4. Reversal is checked on the first hunk only: a two-hunk patch whose
   second hunk is already applied gives "Hunk #2 FAILED", no reversal
   message. With `-N`, a fully applied patch gives "Reversed (or
   previously applied) patch detected! Skipping patch." and every hunk
   "ignored". Apply follows `-N`: nothing applied, `Reversed` set,
   `RejectError.Reason` says so.
5. Creating an existing file: with `-N`, "which already exists! Skipping
   patch." whether or not the content already equals the new file; with
   `-f`, the creation hunk fails. Apply rejects all hunks, setting
   `Reversed` when the text equals the file to be created.
6. CRLF patches: a patch whose lines end in `\r\n` applied to an LF file
   prints "(Stripping trailing CRs from patch; use --binary to
   disable.)" and succeeds. A CRLF patch made from CRLF files applies to
   the CRLF file. Parse strips per file section when its header line ends
   in `\r\n` (`KeepCR` disables), which reproduces both cases; the exact
   trigger is pinned by conformance cases.
7. Line ends must match: an LF patch on a CRLF file fails ("FAILED at 1
   (different line endings)"); Apply rejects such hunks too.
8. Indented patches: a patch indented 3 spaces prints "(Patch is indented
   3 spaces.)" and applies. Parse removes the indent of the first file
   header line from every line of the patch that has it.
9. `-l`: a run of spaces/tabs matches any non-empty run (`a  b` =
   `a\tb`); trailing blanks are ignored (`f` = `f `); a missing leading
   run does not match (` e` ≠ `e`); deleted lines are compared the same
   way (`F` ≠ `f` fails). `IgnoreBlanks` implements exactly this.

## Concurrency and memory

No package-level mutable state; every function is safe for concurrent
use. Results never alias inputs (`Parse` copies into strings,
`ApplyResult.Text` and `MergeResult.Text` are new slices, `Unified` copies
lines), except `Split*`, which return substrings. `Rejects` and
`Reverse` build new values and can be called repeatedly and concurrently.
Patch values are plain data: concurrent reads are safe; writes need the
caller's synchronisation.

## Conformance plan

Reference implementations, used only as black boxes:

- GNU diffutils 3.10 (`diff`, `diff3`), GPL-3.0-or-later,
  https://www.gnu.org/software/diffutils/
- git 2.43.0 (`git diff --no-index`, `git apply`, `git merge-file`),
  GPL-2.0, https://git-scm.com/
- GNU patch 2.7.6, GPL-3.0-or-later, https://www.gnu.org/software/patch/

All three are installed in the sandbox. No tool source or test suite is
vendored; their outputs on our own inputs are facts about those inputs.
`testdata/README` records the versions and this note.

Layout, as `encoding/ini/testdata/configparser`:

- `testdata/gen.py` (`python3 -I gen.py OUT_DIR SEED COUNT`): input pairs
  and patch targets. Seeds: hand-written texts (prose, code, CRLF, no
  final newline, empty, one line, repeated lines, blank-heavy) and Go
  files from `$GOROOT/src` (BSD-3-Clause, read at generation time, not
  committed). Mutations: insert/delete/replace/move/duplicate lines,
  white space and case edits, newline-at-end and CRLF toggles, 2-4
  symbol alphabets to force ties.
- `testdata/ref.sh OUT_DIR`: `diff -u --minimal` (also `-U0`, `-U1`, `-i`,
  `-b`, `-w`, `-Z`, `--strip-trailing-cr`, `-p`, `--label`, `-N`);
  `git diff --no-index --no-color --no-indent-heuristic --minimal`;
  `patch --dry-run --verbose` plus a real run with `-F0..3`, `-R`, `-l`,
  `-N`, `--reject-format=unified`, recording printed hunk lines and
  `.rej` files; stage 2: `git diff --patience/--histogram`; stage 3:
  `diff3 -m -E`, `git merge-file -p [--diff3] [--ours|--theirs|--union]`.
- `diff_test.go` gated by `DIFF_REF=<out dir>` (skips otherwise, so `go
  test ./...` stays hermetic), plus a committed golden set
  (`testdata/golden/`, a few hundred cases from the same scripts) that the
  default test runs.

Pass criteria:

1. Every Unified output (without ignore options) applies with `patch`
   at fuzz 0 and offset 0, with `git apply --check`, and with Apply.
2. Myers `Dist` equals the changed-line count of `diff --minimal` on
   every case.
3. Byte-identical to `diff -u --minimal` and to `git diff --no-index
   --minimal --no-indent-heuristic` (Git mode); remaining differences are
   listed in `diff_test.go` with their cause, as `encoding/ini` does.
4. Apply: same text, same applied/rejected hunks, same printed line,
   offset and fuzz, same `.rej` content as patch.
5. Parse: round trip on `git log -p` and `git format-patch` output of this
   repository and on `diff -ruN` of directory trees; CRLF and indented
   variants.

## Property tests (hermetic)

- Minimality: random sequences up to 12 elements over 2-5 symbols
  (exhaustive for the smallest sizes): `Dist` with a large `MaxCost`
  equals `len(a)+len(b)-2·LCS` from an O(N·M) table, and `Minimal` is
  true.
- Validity of every script (all units; `MaxCost=1`; tiny `MaxWork` to
  force the fallback): applying the edits to `a` gives `b`; the Script
  invariants hold.
- Work bound: a counter-instrumented build checks that no call does more
  than MaxWork + c·(N+M) steps on adversarial inputs (reversed, all
  equal, alternating).
- `Group`: covers every change, trims context, merges within
  `2·context`.
- `Apply(a, Unified(a, b)) == b` and `Apply(b, Unified(a, b).Reverse())
  == a` with `NoFuzz`+`NoOffset`, ignore options off.
- `Split*` tokens join back to the input.
- Stage 3: `Merge(b, b, x) == Merge(b, x, b) == Merge(b, x, x) == x`
  without conflicts.

## Fuzz plan

- `FuzzParse`: no panic, limits hold; successful parses round-trip
  through `String`.
- `FuzzDiffApply`: two inputs → `Unified` → `String` → `Parse` →
  `Apply` (strict) gives `b`; reversed gives `a`; `Text` validity per
  unit.
- `FuzzApply`: arbitrary patch on arbitrary text, fuzz up to 3: no
  panic, work within MaxWork, reported places consistent with the output.
- `FuzzMinimal`: small inputs, Myers equals the DP distance.
- Stage 3 `FuzzMerge`: the merge laws.

Seed corpora come from the golden set.

## Comparison with Go packages (ideas only, no code copied)

- `golang.org/x/tools/internal/diff`: byte-offset edits, unified output;
  internal. Taken: byte offsets for text.
- `github.com/pmezard/go-difflib`: Python difflib port. Taken: grouped
  opcodes (`Group`).
- `github.com/sergi/go-diff`: diff-match-patch, character diffs and its
  own fuzzy patch format. Not taken: not compatible with patch/git.
- `github.com/bluekeyes/go-gitdiff`: git patch parsing, strict apply.
  Taken: git header fields; we add offset, fuzz and rejects.
- `github.com/sourcegraph/go-diff`: parser keeping unknown headers.
  Taken: `Extra`.
- `github.com/epiclabs-io/diff3`: diff3 over strings. Taken: regions
  exposed separately (`Merge3`).

## Review findings and how they were handled

1. Shared MaxWork, no recursion: one counter charged everywhere,
   linear uncharged finishing pass, explicit stacks; reversed-input
   example; default 2^28.
2. "1024 as GNU": dropped; measured (table above); default 4096 as our
   own value, no GNU claim.
3. Group units: documented as for Slices scripts.
4. Unified with ignore options: documented; excluded from round trips.
5. Stamps: raw strings plus Format/ParseTimestamp; epoch + empty range
   sets Created/Deleted.
6. ErrUnsupported vs Parse: consistent (binary recorded, not an error;
   context/normal/ed unsupported).
7. Bad input: `ErrInvalid` for enums out of range and invalid
   FilePatches in WriteTo/Apply; incomparable dynamic types documented.
8. Licence hygiene: no reliance on tool source; black-box specs above;
   implementer note.
9. Apply details: reversal on first hunk only (charged), creation onto
   existing text, CRLF patches, indentation, `-l` as `IgnoreBlanks`,
   `HunkResult.Line` pinned (spec items 1-9).
10. git output rules documented on `FilePatch.WriteTo` and above;
    `Dissimilarity` added.
11. Empty-range start fixed (line before; 0 only at the top).
12. Bare-newline context lines accepted; overflowing numbers give
    `*SyntaxError`.
13. `ApplyOptions.MaxElements`.
D1-D3. `doc.go`: when (not) to use with alternatives, self-contained
quick start, glossary, plain-words options, aliasing/concurrency of
results, `Rejects` repeatable.

## Decided questions

Keep `Slices`; no `SlicesFunc`; GNU tie-breaking as default (a
`Heuristic` option may come later, add-only); no context parameter
(deterministic budget instead); 2M lines and MaxWork 2^28; Apply per
file, `ApplyFS` later; `Refine` left out of v0.1; a git-style
whitespace-word unit (`Fields`) later; git hashes computed or supplied.

## Open questions

1. Should `MaxCost`'s default grow with input size for very large
   inputs (needs measurement above 16M lines to say what GNU does)?
2. Stage 1 Parse: is per-file CR stripping (spec item 6) the right
   granularity, or whole-patch as patch appears to do?
