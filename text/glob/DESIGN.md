# text/glob: design sketch

Status: stage 1 sketch (API stubs, no implementation). Branch
`sketch/glob`.

## Purpose

Path glob matching beyond `path.Match`: `**`, brace alternatives, POSIX
classes, compiled patterns, finding matches in an `fs.FS`, and
gitignore rules exactly as git applies them. Users: build and packaging
tools (`app/pack` file lists), editors and file pickers (include and
exclude filters, "files to search"), sync/backup tools honouring
`.gitignore`, and radui file dialogs.

## Scope

- `Pattern`: compiled glob with `*`, `?`, `[...]` (ranges, `!`/`^`,
  POSIX classes), `**` path elements, `{a,b}` alternatives, `\` escapes.
- `Glob`/`Pattern.Glob`/`Pattern.WalkDir` over `fs.FS` with directory
  pruning.
- `Expand`: bash brace expansion of a pattern.
- `Ignore`: gitignore(5) rules with nested per-directory files, git's
  precedence, `Check` with the deciding rule, `LoadIgnore`, and
  `Ignore.WalkDir` that reads nested files lazily.

## Non-goals

- Shell features beyond braces: extglob (`@(a|b)`, `!(x)`), zsh
  qualifiers (`*(.)`), `~` and variable expansion, sequence expressions
  `{1..9}` (rejected with a `SyntaxError` rather than silently literal).
- Windows-style patterns with `\` as separator. Patterns always use `/`;
  `\` is always an escape.
- Unicode normalization (macOS NFD names) and locale collation in
  ranges. Callers normalize with `unicode/norm`.
- `.gitattributes` and pathspec magic (`:(exclude)`, `:(attr)`). The
  matcher is reusable for them later.
- Reading git config (`core.excludesFile`, `core.ignorecase`) or
  `$GIT_DIR`; the caller passes files and the option.
- Command-line excludes (`git ls-files -x`), which outrank every
  per-directory file. See open questions.

## Standards followed

- gitignore(5) (git 2.47 documentation), section PATTERN FORMAT: every
  paragraph is one rule in `Ignore`'s doc (blank/comment lines, trailing
  spaces and `\ `, `!` and `\!`, `/` anchoring, trailing `/`, `*`/`?`/
  ranges, the four `**` cases), plus DESCRIPTION for precedence
  (command line > per-directory, deeper first > `info/exclude` >
  `core.excludesFile`) and NOTES ("It is not possible to re-include a
  file if a parent directory of that file is excluded").
- git's `wildmatch.c` behaviour with `WM_PATHNAME` (and `WM_CASEFOLD`
  for `IgnoreCase`): `**` only special as a whole element, otherwise
  `*`; `[!` and `[^`; POSIX classes; malformed patterns never match.
  Observed behaviour, not code: wildmatch.c is public domain (rsync
  heritage) but we copy nothing.
- Undocumented git behaviour confirmed with git 2.43 `check-ignore`:
  CRLF line ends and a UTF-8 BOM are stripped; tabs are not trimmed;
  `a/**` does not match `a`; an unclosed `[` or trailing `\` rule never
  matches; `*` and `**` match dot files.
- Bash Reference Manual 5.2, section 3.5.1 Brace Expansion: order of
  results, nesting, empty alternatives, "incorrectly formed brace
  expansion is left unchanged" (a brace pair without a top-level comma
  and a stray `}` stay literal). Deviations: braces inside `[...]` are
  literal (bash expands them textually), an unclosed `{` is an error
  (bash leaves it), sequence expressions are an error.
- POSIX.1-2017 XCU 2.13 (Pattern Matching Notation) for bracket
  expressions and the shell's leading-period rule (`ExplicitDot`).

## Exported API

```go
const DefaultMaxPatternLength = 4096   // bytes
const DefaultMaxBraceExpansions = 1024 // alternatives, counted not expanded
const DefaultMaxBraceDepth = 16
var ErrBadPattern = path.ErrBadPattern
var ErrTooLarge = errors.New("glob: pattern too large")
type SyntaxError struct{ Pos int; Pattern, Msg string } // Unwrap -> ErrBadPattern

type Options struct {
    IgnoreCase, NoBraces, ExplicitDot bool
    MaxPatternLength, MaxBraceExpansions, MaxBraceDepth int
}
type Pattern struct{ ... }
func Compile(pattern string, opt *Options) (*Pattern, error)
func MustCompile(pattern string, opt *Options) *Pattern
func (*Pattern) Match(name string) bool
func (*Pattern) CouldMatchUnder(dir string) bool
func (*Pattern) LiteralPrefix() (prefix string, complete bool)
func (*Pattern) String() string
func (*Pattern) Glob(fsys fs.FS) ([]string, error)
func (*Pattern) WalkDir(fsys fs.FS, fn fs.WalkDirFunc) error
func Match(pattern, name string) (bool, error)
func Glob(fsys fs.FS, pattern string) ([]string, error)
func Expand(pattern string, opt *Options) ([]string, error)
func QuoteMeta(s string) string

const DefaultMaxIgnoreFileSize = 1 << 20
const DefaultMaxRules = 65536
const DefaultMaxIgnoreFiles = 4096
type IgnoreOptions struct {
    IgnoreCase bool; FileName string; WalkGitDir bool
    MaxFileSize int64; MaxRules, MaxFiles, MaxPatternLength int
}
type Rule struct{ Pattern, Source string; Line int; Dir string; Negate, DirOnly, Anchored bool }
type Result struct{ Ignored, Matched bool; Rule Rule; ExcludedDir string }
type Ignore struct{ ... }
func NewIgnore(opt *IgnoreOptions) *Ignore
func LoadIgnore(fsys fs.FS, opt *IgnoreOptions) (*Ignore, error)
func (*Ignore) AddFile(dir, source string, data []byte) error
func (*Ignore) AddLines(dir string, lines ...string) error
func (*Ignore) Match(path string, isDir bool) bool
func (*Ignore) Check(path string, isDir bool) Result
func (*Ignore) Rules() []Rule
func (*Ignore) WalkDir(fsys fs.FS, root string, fn fs.WalkDirFunc) error
```

Rationale:

- **`Compile(pattern, opt *Options)`** follows API.md (`New(required,
  opt)`, nil = defaults) and `regex.Compile`'s shape; `MustCompile`
  because patterns are usually literals. Package `Match` and `Glob`
  mirror `path.Match` and `fs.Glob` so switching is a one-word change.
- **`ErrBadPattern` is `path.ErrBadPattern`** ("if the standard library
  has it, use it"): code that tests `errors.Is(err, path.ErrBadPattern)`
  keeps working, and `*SyntaxError` adds the offset.
- **Separators.** Patterns are slash-only and `\` always escapes, on
  every GOOS, so one pattern means the same everywhere and `fs.FS` paths
  (always slash) match directly. OS paths go through `filepath.ToSlash`
  first; a backslash in a name is an ordinary character. A pattern with
  a leading `/` matches names with a leading `/` (absolute paths after
  ToSlash, `C:/x` too), but never `fs.FS` paths, so `Glob` returns no
  matches for it, as `fs.Glob` does.
- **Case** is an explicit option, never derived from GOOS: an `fs.FS`
  can be an `embed.FS`, a zip, or a case-sensitive APFS volume, and
  deterministic matching across machines matters for build tools.
  Folding is Unicode simple folding (as `strings.EqualFold`, closer to
  APFS and NTFS than ASCII folding). git folds ASCII only, so `Ignore`
  with `IgnoreCase` differs from git for non-ASCII letters (open
  question).
- **Dot files** are ordinary by default: that is what `path.Match`,
  git, gitignore and doublestar do, and it lets the `path.Match`
  cross-check hold. `ExplicitDot` gives the shell's rule for file
  pickers; with it, `**` does not enter dot directories.
- **`a/**` does not match `a`**, as in git (doublestar differs). One
  meaning for `**` in both Pattern and Ignore.
- **Braces are defined by `Expand`**: a pattern matches exactly what one
  of its expansions matches, so `{a/,}**/x` is well defined even where
  `**`'s element-ness depends on the alternative. The implementation
  does not expand (see Algorithm).
- **`CouldMatchUnder`** exposes the automaton's "any live state after
  `dir/`" test, so callers with their own walkers (radui file dialogs,
  `app/pack`) get the same pruning as `Glob`.
- **`Pattern.WalkDir`** gives errors and streaming; `Glob` keeps
  `fs.Glob`'s contract (ignores directory read errors below the start).
  Cancellation is `fs.SkipAll` from fn; no context, as `fs.WalkDir` has
  none (open question).
- **`Ignore` is a separate type**: gitignore lines are not patterns
  (negation, anchoring, directory-only, basename matching, never-
  matching malformed lines, no errors for syntax). `AddFile` takes
  `[]byte` (files are small and bounded); `LoadIgnore` and `WalkDir`
  handle `fs.FS`. `Check`/`Result` mirror `git check-ignore -v -n`,
  which is also the conformance oracle.
- **Precedence by (directory depth, insertion order)**: for a given
  path only its ancestors' files apply and those are ordered by depth,
  so last-match-wins over that order is git's rule; global sources are
  root-level rules added before `.gitignore`.
- **`.git`** is skipped by the walkers (git never enters it), not by
  `Match`, which stays a pure rule evaluation.

## Algorithm and worst case

Compile parses to items: literal rune, `?`, class, `*`, `**`-element,
alternation (braces), and builds a Thompson NFA. `Match` simulates it
with a sparse state set (Pike VM without captures): O(m) memory, O(m*n)
time for m states and an n-byte name, no backtracking, no recursion
over the input. `*` is a self-loop on non-`/`; a `**` element is a
self-loop on any rune constrained to element boundaries (`(.*/)?` at
element start, `/.*` at the end, `.*` alone); with `ExplicitDot` the
loops refuse a `.` right after `/` or at the start.

Brace contexts: whether a `**` is a whole element, and whether a
wildcard sits at an element start (ExplicitDot), can depend on which
alternative precedes or follows. The compiler computes the possible
left and right neighbours of each such item through the brace tree and
emits one copy per distinct context (at most 2 left x 2 right), so
m <= 4 x pattern length + 2 x braces, and the language equals the union
of the `Expand` results. Brace depth is bounded (recursive parser).

Fast paths (no NFA): fully literal, `prefix*` and `*suffix` without `/`
in the wildcard part, `**/literal`. `Ignore` rules without a slash are
matched against the base name only (git's `match_basename`), with the
same fast paths (`*.o` is a suffix test).

Worst case with default limits: m about 16,400 states x n bytes; a
4 KiB name is about 67 M state steps (tens of ms). Typical patterns
take nanoseconds via fast paths. `Ignore.Match` costs at most
(depth + 1) x (applicable rules) rule evaluations; `WalkDir` checks each
entry once (its parent is known not excluded), so a walk costs
entries x applicable rules.

## Error model

- `*SyntaxError{Pos, Pattern, Msg}` wraps `ErrBadPattern`
  (`path.ErrBadPattern`): unclosed `[`, unknown `[:name:]`, trailing
  `\`, unclosed `{`, sequence expression.
- `ErrTooLarge`, wrapped with `%w` and the limit: pattern length, brace
  expansions, brace depth; ignore file size, rule count, file count,
  line length.
- `Ignore` never fails on rule syntax (git doesn't); malformed rules are
  kept and never match. `AddFile` adds nothing on error.
- Invalid `dir` arguments wrap `fs.ErrInvalid`. I/O errors from `fs.FS`
  are returned (LoadIgnore) or passed to fn (WalkDir) wrapped with the
  path.
- Nothing panics on input; `MustCompile` panics with Compile's error.

## Limits (zero means the default; defaults are safe for hostile input)

| Limit | Default | Field |
|---|---|---|
| pattern length | 4096 bytes | `Options.MaxPatternLength`, `IgnoreOptions.MaxPatternLength` |
| brace expansions (counted with saturation, never materialized by Compile) | 1024 | `Options.MaxBraceExpansions` |
| brace nesting | 16 | `Options.MaxBraceDepth` |
| ignore file size | 1 MiB | `IgnoreOptions.MaxFileSize` |
| rules per Ignore | 65,536 | `IgnoreOptions.MaxRules` |
| ignore files per load/walk | 4,096 | `IgnoreOptions.MaxFiles` |

Name length is not limited: matching is linear in it.

## Concurrency

`Pattern` is immutable and safe for concurrent use. `Ignore`: `Add*`
must not run concurrently with anything; afterwards `Match`, `Check`,
`Rules`, `WalkDir` are safe concurrently (`WalkDir` keeps its nested
rules in a per-walk overlay). No package state, no goroutines.

## Conformance plan

1. **Licence check of git's t3070-wildmatch.sh.** git.git is GPLv2
   only, and t3070 carries no other notice. Individual pattern/text/
   result facts are not copyrightable, but the table as a compilation
   arguably is, and this repository is not GPL. Decision: do **not**
   vendor t3070 rows (nor rsync's GPL `wildtest.txt`). We read
   gitignore(5) and wildmatch's documented behaviour, write our own
   corpus covering the same features, and get expectations from git
   itself. Running GPL software as an oracle does not make its output
   (on our inputs) a derivative work. Needs the Library Manager's
   confirmation (open question 1).
2. **Wildmatch oracle (Pattern, NoBraces).** `testdata/oracle/gen_git.sh`
   clones git at pinned tag `v2.47.1` (https://git.kernel.org/pub/scm/git/git.git,
   GPLv2; built, not vendored), builds `t/helper/test-tool`, and runs
   `test-tool wildmatch pathmatch|ipathmatch|wildmatch|iwildmatch`
   over `testdata/wildmatch_corpus.txt` (hand-written: every syntax
   item, dot files, `**` in all positions, escapes, malformed brackets,
   UTF-8 and invalid bytes) plus 50,000 random patterns/names from a
   seeded generator over a small alphabet. Output goes to
   `testdata/wildmatch_git.json` with the git version. Our malformed
   patterns are SyntaxErrors where git says "no match"; the test checks
   both sides agree that nothing matches. `pathmatch` (no
   `WM_PATHNAME`) is recorded only to document differences.
3. **check-ignore oracle (Ignore).** The same script builds temporary
   repositories from `testdata/ignore_cases/*.txtar` (our own: root and
   nested `.gitignore`, `info/exclude`, `core.excludesFile`, negation
   with excluded parents, `dir/` rules on files, trailing spaces and
   `\ `, `\#`, `\!`, CRLF, BOM, `**` forms, malformed lines) plus
   random trees and rule files, then runs
   `git -c core.ignorecase=<b> check-ignore --no-index -v -n --stdin`
   on every path and records rule source, line, pattern and result in
   `testdata/check_ignore_git.json`. Directories are queried as
   directories (they exist in the tree). Non-ASCII letters are excluded
   from the icase runs (folding difference).
4. **Bash braces.** `testdata/oracle/gen_bash.sh` runs
   `bash --norc -c 'set -f; printf "%s\n" PATTERN'` (bash 5.2, pinned
   in the output; GPL tool, run not vendored) over a corpus restricted
   to `[a-z0-9{},\/*?.]` so no shell metacharacter can execute, and
   records `testdata/braces_bash.json` for `Expand`. Our documented
   deviations (unclosed `{`, braces in brackets, sequences) are skipped
   with a reason. zsh is not installed here; its brace rules differ
   (`{a-z}` with BRACE_CCL, `{a}` handling) and are a non-goal; if a
   later machine has zsh we record differences only.
5. Default `go test` is hermetic and reads only the JSON files. The
   generators run only when `GLOB_ORACLE=1`; each JSON records the tool
   versions and the command line. A `testdata/NOTICE` states that the
   expectations were produced by git and bash on our own inputs and
   that no git or bash test data is included.
6. README testing-table row to add once implemented: "`text/glob` |
   N wildmatch cases and M check-ignore paths from git 2.47.1 on our own
   and random corpora; brace expansion against bash 5.2; fuzzed".

## Fuzz plan

- `FuzzCompileMatch(pattern, name)`: never panics; an internal step
  counter asserts work <= c x m x n (no hidden backtracking); every
  error is a `*SyntaxError` or wraps `ErrTooLarge`.
- `FuzzPathMatch`: on patterns from the common subset (no `{`, `}`,
  `**`, `[!`, `[:`, `[]`, `[x-]`), and names without `/` when the
  pattern has a bracket expression, `Match` equals `path.Match`
  whenever `path.Match` returns no error, and Compile errors exactly
  when `path.Match` does.
- `FuzzExpand`: count <= MaxBraceExpansions; `Compile(p).Match(s)`
  equals "some `Compile(e, NoBraces)` for e in `Expand(p)` matches s"
  (checks the brace-context compilation).
- `FuzzReference`: against a deliberately simple recursive backtracking
  matcher written in the test from the documented rules, on inputs of
  at most 12 bytes (bounded exponential cost).
- `FuzzIgnore(file bytes, path)`: AddFile never panics; `Match` equals
  the walk result of `Ignore.WalkDir` over a `fstest.MapFS` built from
  the path; `Check(...).Ignored == Match(...)`.
- `FuzzCouldMatchUnder`: if `Match(dir+"/"+rest)` then
  `CouldMatchUnder(dir)`.

## Comparison with existing Go packages (API ideas only, no code copied)

- `path.Match`, `filepath.Match`, `fs.Glob` (stdlib): no `**`, no
  braces; `fs.Glob`'s contract (lexical order, ignores read errors,
  only `ErrBadPattern`) is kept for `Glob`. We reuse its error value.
- `github.com/bmatcuk/doublestar/v4`: `**`, braces, `Glob(fsys)` with
  options (files only, no follow, fail on I/O). Differences: `a/**`
  matches `a`; recursive matcher can go exponential with many `*`/
  braces; no gitignore. We take `Glob(fsys, pattern)` and pruning.
- `github.com/gobwas/glob`: compile-once matcher with configurable
  separators; `**` is "anything" rather than whole elements. We take
  compile-once and literal fast paths.
- `github.com/go-git/go-git/v5/plumbing/format/gitignore`: Matcher over
  path slices with domains (directories). We take per-directory rule
  bases; we add `Check` with the deciding rule, escapes and trailing
  spaces per gitignore(5), and limits.
- `github.com/sabhiram/go-gitignore`, `github.com/denormal/go-gitignore`:
  regex translation, partial conformance. We avoid regex translation in
  favour of a matcher whose cost is documented.

## Open questions

1. Licence: confirm not vendoring t3070 rows and using git as an oracle
   is the policy; or is deriving vectors from t3070 "as data with
   attribution" acceptable for this private repository?
2. `IgnoreCase` folding: Unicode simple folding everywhere (current),
   or ASCII-only in `Ignore` to equal git exactly?
3. Braces: unclosed `{` is an error (bash: literal). Keep strict, or
   follow bash fully? And should `{a}` (bash: literal) really stay
   literal, as doublestar treats it as `a`?
4. Command-line excludes (highest precedence): add
   `Ignore.AddOverride(lines...)` later, or out of scope?
5. Should `Pattern.WalkDir`/`Ignore.WalkDir` take a `context.Context`
   (API.md: long computations), or is `fs.SkipAll` from fn enough, as
   for `fs.WalkDir`?
6. A helper to write a gitignore line that matches one literal path
   (escaping `#`, `!`, trailing spaces, wildcards), e.g.
   `QuoteIgnore(path, isDir) string`?
7. `Glob` for a pattern ending in `/`: return directories without the
   slash (current) or with it, as bash does?

## Pick-up notes (paused 2026-12-09 5:30 AM CST)

Josh paused large feature work, sketch/* toolkit packages included (Library Manager, 2026-12-09). Stage: API sketch only; nothing implemented. Not yet sent to the Library Manager for approval.

**Done.** First sketch (f332d87). Review verdict: revise and re-review. The builder had started the revision (glob.go rewritten partly, uncommitted); that work in progress is committed as is on top. It builds and vets; ignore.go, doc.go and DESIGN.md are not yet revised.

**Next (review findings still to apply or finish).**
- [must] Ignore is byte-based like git (git's wildmatch: "?a" does not match "éa"); Pattern stays rune-based.
- [must] Ignore folds ASCII only; git's case-insensitive [B] quirk is a documented deliberate difference.
- [must] prove the automaton bound with braces (** formed across braces: a/{*,b}*, *{*,}, ***); product construction position × left-context; FuzzExpand seeds.
- [must] (*Ignore).Load/AddFS on an existing Ignore (global excludes precedence); ignore files: Lstat, regular files only, LimitReader at MaxFileSize+1; MaxTotalRuleBytes (~1 MiB).
- [must] SyntaxError unwraps to both path.ErrBadPattern and filepath.ErrBadPattern; fs.Glob error contract; ErrTooLarge message "glob: limit exceeded".
- [should] gitignore spec gaps (see review list), {a,[} brace/bracket rule, remove the "wildmatch.c public domain" claim, Pattern.WalkDir takes root, Example combining Ignore + Pattern, fail closed on unreadable ignore file.
- Documentation gate: when not to use, plain-words Result docs, zero/nil Ignore, Example outputs.

**Open questions (decided).** git as oracle only, no t3070 rows; unclosed { is an error, {a} literal; AddOverride later; no context; add QuoteIgnore; Glob returns directories without a slash.
