# text/glob: design sketch

Status: implemented in `text/glob` (Stable since radgo 0.4, radlib #343). This
file is the design record; where the code and this file differ, the
package doc (`doc.go`) is right. The design was approved by the lead
(2026-12-17) with the two rules below changed to match git.

## Changed at implementation: follow git

The git 2.43.0 oracle (`testdata/oracle`, check-ignore) disagreed with
this sketch in two corners. The lead decided (2026-12-17, DECISIONS.md)
that `text/glob` follows git, since `Ignore` promises "as git does" and
one matcher serves both `Pattern` and `Ignore`:

1. **Reversed range.** `[z-a]` matches its first character (`z`) only,
   as git's wildmatch does. The sketch said a reversed range matches
   nothing.
2. **`**` before an escaped slash.** `**\/x` is a `**` that crosses `/`
   followed by a literal `/`: it matches `a/x` and `a/b/x`, not `x` (no
   zero-directory case). The sketch read `\/` as `/` and so treated
   `**\/x` like `**/x`, which matches `x`.

Both are stated in `doc.go` ("Pattern syntax") and pinned by the oracle
corpus and `glob_test.go`.

## Purpose

Path glob matching beyond `path.Match`: `**`, brace alternatives, POSIX
classes, compiled patterns, finding matches in an `fs.FS`, and
gitignore rules exactly as git applies them. Users: build and packaging
tools (`app/pack` file lists), editors ("files to search", include and
exclude filters), sync and backup tools that honour `.gitignore`, and
radui file dialogs.

When not to use it (also in `doc.go`): `path.Match`/`filepath.Match`/
`fs.Glob` for single names and patterns without `**` or braces;
`regexp` or `text/regex` for text that is not a path; other ignore
formats (`.dockerignore`, `.npmignore`) whose rules differ, which
`IgnoreOptions.FileName` does not emulate.

## Scope

- `Pattern`: compiled glob with `*`, `?`, `[...]` (ranges, `!`/`^`,
  POSIX classes), `**` path elements, `{a,b}` alternatives, `\` escapes.
- `Glob`, `Pattern.Glob`, `Pattern.WalkDir` over `fs.FS` with directory
  pruning; `Pattern.CouldMatchUnder` for callers' own walkers.
- `Expand`: brace expansion with bash's order; it defines brace
  semantics.
- `Ignore`: gitignore rules, nested per-directory files, git's
  precedence, `Check` with the deciding rule, `AddFS`/`LoadIgnore`,
  `Ignore.WalkDir` that reads nested files as it goes, `QuoteIgnore`.

## Non-goals

- Shell features beyond braces: extglob (`@(a|b)`), zsh qualifiers,
  `~` and variables, sequence expressions `{1..9}` (a `SyntaxError`,
  not silently literal).
- Windows-style patterns with `\` as separator.
- Unicode normalization of names (callers use `unicode/norm`) and
  locale collation in ranges.
- `.gitattributes`, pathspec magic, other ignore formats.
- Reading git configuration or locating `.git`: the caller passes the
  per-user and `info/exclude` files to `AddFile`.
- Command-line excludes (`git ls-files -x`), which outrank every file.
  Decided: a later `AddOverride` as an extra, highest precedence level
  (add-only).

## Standards and references

- gitignore(5), git 2.47 documentation (`gitignore.txt`), sections
  DESCRIPTION (sources and precedence), PATTERN FORMAT (every bullet is
  a bullet of `Ignore`'s doc), NOTES (no re-inclusion below an excluded
  directory; symbolic links not followed for `.gitignore`), EXAMPLES
  (`foo/` does not match a file or a symbolic link `foo`).
- git's matcher is used as an oracle only (see Conformance); its
  source is not read for the implementation.
- Behaviour confirmed with git 2.43 `check-ignore --no-index` and
  written into the docs: CRLF ends and a leading UTF-8 BOM are removed;
  tabs and leading spaces are kept; `foo\\ ` loses its trailing space;
  `a/**` does not match `a`; an unclosed `[` or trailing `\` rule never
  matches; `*` and `**` match dot files; `***/d` acts as `**/d`;
  `[a-c-e]` treats the second `-` as a member; matching is byte-based
  (`?a` does not match `éa`); with `core.ignorecase` ranges fold
  (`[A-C]x` matches `bx`) but single bracket letters do not (`[B]x`
  matches neither `bx` nor `Bx`); `check-ignore -v` prints the pattern
  with its `!` and trailing `/` and 1-based line numbers; a symbolic
  link to a directory is not matched by `lnk/`.
- Bash Reference Manual 5.2, section 3.5.1 Brace Expansion: result
  order, nesting, empty alternatives, malformed expansions left
  unchanged. Deviations, all documented: braces inside `[...]` are
  literal; an unclosed `{` is an error; sequences are an error.
- POSIX.1-2017 XCU 2.13 (Pattern Matching Notation) for bracket
  expressions and the leading-period rule (`ExplicitDot`).

## Exported API

```go
const DefaultMaxPatternLength = 4096   // bytes
const DefaultMaxBraceExpansions = 1024 // counted, not expanded
const DefaultMaxBraceDepth = 16
var ErrBadPattern = path.ErrBadPattern
var ErrTooLarge = errors.New("glob: limit exceeded")
type SyntaxError struct{ Pos int; Pattern, Msg string }
func (*SyntaxError) Error() string
func (*SyntaxError) Unwrap() []error // path.ErrBadPattern, filepath.ErrBadPattern

type Options struct {
    IgnoreCase, NoBraces, ExplicitDot bool
    MaxPatternLength, MaxBraceExpansions, MaxBraceDepth int
}
type Pattern struct{ ... } // zero value matches only ""
func Compile(pattern string, opt *Options) (*Pattern, error)
func MustCompile(pattern string, opt *Options) *Pattern
func (*Pattern) Match(name string) bool
func (*Pattern) CouldMatchUnder(dir string) bool
func (*Pattern) LiteralPrefix() (prefix string, complete bool)
func (*Pattern) String() string
func (*Pattern) Glob(fsys fs.FS) ([]string, error)
func (*Pattern) WalkDir(fsys fs.FS, root string, fn fs.WalkDirFunc) error
func Match(pattern, name string) (bool, error)
func Glob(fsys fs.FS, pattern string) ([]string, error)
func Expand(pattern string, opt *Options) ([]string, error)
func QuoteMeta(s string) string

const DefaultMaxIgnoreFileSize = 1 << 20
const DefaultMaxRules = 65536
const DefaultMaxTotalRuleBytes = 1 << 20
const DefaultMaxIgnoreFiles = 4096
type IgnoreOptions struct {
    IgnoreCase bool; FileName string; WalkGitDir bool
    MaxFileSize int64; MaxRules, MaxTotalRuleBytes, MaxFiles, MaxPatternLength int
}
type Rule struct{ Pattern, Source string; Line int; Dir string; Negate, DirOnly, Anchored bool }
type Result struct{ Ignored, Matched bool; Rule Rule; ExcludedDir string }
type Ignore struct{ ... } // zero value ready to use; nil ignores nothing
func NewIgnore(opt *IgnoreOptions) *Ignore
func LoadIgnore(fsys fs.FS, opt *IgnoreOptions) (*Ignore, error)
func (*Ignore) AddFS(fsys fs.FS) error
func (*Ignore) AddFile(dir, source string, data []byte) error
func (*Ignore) AddLines(dir string, lines ...string) error
func (*Ignore) Match(path string, isDir bool) bool
func (*Ignore) Check(path string, isDir bool) Result
func (*Ignore) Rules() []Rule
func (*Ignore) WalkDir(fsys fs.FS, root string, fn fs.WalkDirFunc) error
func QuoteIgnore(p string, isDir bool) string
```

Rationale:

- **Stable shape from the start**: `Compile(pattern, opt *Options)`
  with nil meaning defaults (API.md), `MustCompile` for literals,
  sentinels plus a typed `*SyntaxError`, every zero value documented.
  Package `Match` and `Glob` have the signatures of `path.Match` and
  `fs.Glob`.
- **Errors**: `ErrBadPattern` is `path.ErrBadPattern`, and
  `SyntaxError.Unwrap` returns both `path.ErrBadPattern` and
  `filepath.ErrBadPattern`, so existing `errors.Is` checks for either
  keep working. Compile's limit errors match both `ErrTooLarge` and
  `ErrBadPattern` (two `%w`), so `Glob` keeps `fs.Glob`'s contract
  (every returned error is a bad-pattern error; file system errors are
  ignored). `SyntaxError.Offset` is a byte offset, unlike
  `regex.SyntaxError.Pos` (pattern characters); documented on the field.
- **Separators**: `/` only in patterns, `\` always escapes, every GOOS.
  Names are matched as given; `filepath.ToSlash` for OS paths.
  `Match("a/", "a")` is false and `Match("a", "a/")` is false.
- **Case**: explicit option, never derived from GOOS (an `fs.FS` may be
  `embed.FS`, a zip, a case-sensitive APFS volume). `Pattern` folds with
  Unicode simple folding. `Ignore` folds ASCII only, as git does, and
  folds single bracket letters too, a deliberate, documented difference
  from git's `[B]` behaviour.
- **Characters**: `Pattern` works on UTF-8 runes; `Ignore` works on
  bytes like git (`?a` does not match `éa`). Both documented, with the
  contrast stated in `doc.go` and on `Ignore`.
- **Dot files** ordinary by default (path.Match, gitignore, doublestar
  agree); `ExplicitDot` for shell behaviour.
- **`a/**` does not match `a`** (git); `x/**` matches `x/`. doublestar
  matches `a`; noted in the comparison.
- **Braces defined by `Expand`**; `{a}` literal as in bash (doublestar
  treats it as `a`); unclosed `{` an error; `{a,[}` an error (unclosed
  `[`), `{[,a}b]` an error (the bracket `[,a}b]` swallows the `}`, so
  the `{` is unclosed). Compile and Expand share the parser and reject
  exactly the same patterns.
- **`Pattern.WalkDir(fsys, root, fn)`** has `fs.WalkDir`'s shape and
  path convention; `Glob` keeps `fs.Glob`'s. Neither follows symbolic
  links, unlike `fs.Glob` over `os.DirFS`; documented.
- **No context** on the walkers (decided): `fs.WalkDir` has none, and
  `fs.SkipAll` or an error from fn cancels.
- **`Ignore` separate from `Pattern`**: negation, anchoring,
  directory-only rules, basename matching, malformed rules that never
  match instead of errors, bytes and ASCII folding.
- **`AddFS` on an existing `Ignore`**: the per-user file and
  `.git/info/exclude` are added first with dir `""`, then `AddFS`, and
  precedence (deeper directory first, then insertion order) gives git's
  order. `LoadIgnore` = `NewIgnore` + `AddFS`.
- **Ignore-file reading**: only entries the directory listing shows as
  regular files; an optional `Lstat` method on the `fs.FS` is used when
  present (Go 1.24 has no `fs.ReadLinkFS`); the opened file is checked
  with `Stat` to be regular; `io.LimitReader` at `MaxFileSize+1`. Named
  pipes are never opened (opening one would block).
- **Fail closed on unreadable ignore files**: `WalkDir` reports the
  error to fn and does not visit that directory's entries, whatever fn
  returns; `AddFS` returns the error.
- **`Result`** explained in plain words: ignored or not, the deciding
  rule, and the ignored parent directory if that was the reason.
- **`QuoteIgnore`** (decided): an anchored, escaped line matching one
  literal path.
- **`Glob` returns directories without a trailing slash** (decided).

## Matching algorithm and its bound

Parsing gives a brace tree whose leaves are items: a literal character
(an escaped character is a literal; `\/` is the literal `/`), `?`, a
bracket expression, or a single `*` (a run of k stars in the text is k
star items). Let P be the set of item positions. A Glushkov-style
construction gives first, last and follow sets over P, with each brace
offering its alternatives. Every path start → p1 → … → pk → end
through follow spells exactly one expansion e of the pattern (one
alternative chosen per brace met), and every expansion has such a
path.

**Meaning of a star run in one expansion.** A maximal run of k star
items, with left neighbour L (start, `/`, or another item) and right
neighbour R (end, `/`, or another item), is a doublestar when k ≥ 2,
L ∈ {start, `/`} and R ∈ {end, `/`}; otherwise it is a single `*`.
A doublestar followed by `/` matches `(e/)*` for elements e without
`/` (then the `/` itself is skipped), so `a/**/b` matches `a/b`; at the
end it matches anything, so `x/**` matches `x/` and `x/a/b`; alone it
matches everything.

**Product automaton.** States are pairs (position, note):

- a non-star position has one state; its item determines the context
  it gives its successor (`/` → separator, else other);
- a star position has four states:
  - `s`: the run is being read as a single `*` (loop on any character
    except `/`);
  - `d1`: guessed doublestar, run started after start or `/`, one star
    so far, nothing consumed;
  - `d2b`: guessed doublestar, two or more stars, at an element
    boundary (nothing consumed yet, or the last consumed character was
    `/`);
  - `d2m`: guessed doublestar, two or more stars, inside an element.

Entering a star position from a non-star predecessor (or start): `s`
always, plus `d1` if the predecessor is `/` or start. From a star
predecessor: `s` → `s`; `d1`/`d2b` → `d2b`; `d2m` → `d2m`. `d2b` and
`d2m` consume any character (going to `d2b` after `/`, `d2m`
otherwise). Leaving the run toward position r or end: `s` always; `d2b`
when r is `/` (skipping r) or end; `d2m` only at end. `d1` never leaves
(a one-star run is not a doublestar). Star lengths saturate at 2
because only k ≥ 2 matters, which is why `***` behaves as `**`.

**Correctness.** Along any path the notes track exactly the left
context and saturated length of the current run of the expansion that
path spells, and the leave rules apply that expansion's meaning. Where
an expansion's run is a doublestar, the `s` reading adds no strings,
because each single-star reading is contained in the doublestar
reading (`a/*/b` ⊂ `a/(e/)*b`, `x/*` ⊂ `x/.*`, `*/b` ⊂ `(e/)*b`, `*` ⊂
`.*`, empty elements included). So the language is the union of the
expansions' languages, as `Expand` defines. Cases this covers, and
fuzz seeds: `a/{*,b}*` (forms `a/**` and `a/b*`), `*{*,}` (`**` and
`*`), `***`, `{a/,}**/x`, `**\/x`, `{*,}{*,}/x`, `a/{**,b}/c`,
`x{/,}**`, `{,/}**{/,}y`, `\**/x` (escaped star: run of one).

**Bound.** At most 4 states per star item, 1 per other item, plus
start and accept: m ≤ 4|P| + 2 ≤ 4·len(pattern) + 2. Braces add no
states (they only add follow edges), so `MaxBraceExpansions` bounds
`Expand`'s output and keeps patterns sane but is not needed for the
time bound. `ExplicitDot` needs no extra states: whether a character
starts an element is a property of the input (position 0 or after
`/`), checked on the consuming transitions.

**Simulation.** A sparse state set (Pike VM without captures): O(m)
memory, O(m·n) time for an n-byte name, no backtracking, no recursion
over the input. With default limits, m ≤ 16,386; a 4 KiB name is at
most about 67 M steps (tens of ms). Fast paths skip the automaton for
literal, `prefix*`, `*suffix` and `**/literal` patterns.

**Ignore cost.** Per rule O(m·n) with m ≤ 4·len(rule) + 2 and n the
base name (unanchored rules) or the path below the rule's directory.
One `Match` is at most (depth+1) · (4·MaxTotalRuleBytes + 2·MaxRules)
· n steps; `MaxTotalRuleBytes` (1 MiB) is the budget that bounds it.
The walkers evaluate each entry once.

## Error model

- `*SyntaxError{Pos, Pattern, Msg}`; `Unwrap() []error` gives
  `path.ErrBadPattern` and `filepath.ErrBadPattern`. Cases: unclosed
  `[` (including inside braces), unknown `[:name:]`, trailing `\`,
  unclosed `{`, sequence expression.
- `ErrTooLarge` ("glob: limit exceeded"), wrapped with `%w` and a
  message naming the limit. From Compile/Expand it also wraps
  `ErrBadPattern`; from `Ignore` it does not.
- `Ignore` never fails on rule syntax; malformed rules never match.
  `AddFile`/`AddLines` add nothing on error; `AddFS` keeps earlier rules
  and adds none of the failing call's.
- Invalid `dir` wraps `fs.ErrInvalid`. File system errors are wrapped
  with the path (`AddFS`) or passed to fn (`WalkDir`).
- Nothing panics on input. `MustCompile` panics with Compile's error;
  the `Add` methods panic on a nil `*Ignore` (programmer error).

## Limits (zero means the default, negative means no limit)

| Limit | Default | Field |
|---|---|---|
| pattern / rule length | 4096 bytes | `Options.MaxPatternLength`, `IgnoreOptions.MaxPatternLength` |
| brace expansions (counted with saturation) | 1024 | `Options.MaxBraceExpansions` |
| brace nesting | 16 | `Options.MaxBraceDepth` |
| ignore file size | 1 MiB (read through `io.LimitReader` at limit+1) | `IgnoreOptions.MaxFileSize` |
| rules per Ignore | 65,536 | `IgnoreOptions.MaxRules` |
| total rule bytes per Ignore | 1 MiB | `IgnoreOptions.MaxTotalRuleBytes` |
| ignore files per AddFS / LoadIgnore / WalkDir call | 4,096 | `IgnoreOptions.MaxFiles` |

Name length is not limited: matching is linear in it.

Two ceilings hold even for negative values: brace nesting stops at 1,000
(the parser recurses, and braces without a comma cost time quadratic in
the depth), and brace expansions at `math.MaxInt32` on every platform.

## Concurrency

Package functions are safe for concurrent use. `Pattern` is immutable.
`Ignore`: the `Add` methods must not run concurrently with anything;
afterwards `Match`, `Check`, `Rules` and `WalkDir` are safe
concurrently (`WalkDir` keeps the rules it reads in a per-walk
overlay). No package state, no goroutines.

## Conformance plan

1. **Licence.** git.git is GPLv2 only, and `t/t3070-wildmatch.sh`
   carries no other notice. Decided: no rows of t3070 (nor of rsync's
   GPL `wildtest.txt`) are vendored, even with attribution. Rule for
   corpus authors: they do not look at t3070 (or rsync's tests) while
   writing our corpus; features to cover come from gitignore(5), this
   design and the package docs. Expectations come from running git on
   our own inputs; running a GPL program as an oracle does not make its
   output on our inputs a derivative of its tests. git's source is not
   read for the implementation.
2. **Matcher oracle (Pattern with NoBraces, ASCII and UTF-8; Ignore
   byte mode).** `testdata/oracle/gen_git.sh` builds git at pinned tag
   `v2.47.1` (https://git.kernel.org/pub/scm/git/git.git, GPLv2; built
   in a scratch directory, never vendored), then runs its
   `t/helper/test-tool wildmatch` in the `wildmatch` and `iwildmatch`
   modes (slash-aware, case-sensitive and case-insensitive) over
   `testdata/wildmatch_corpus.txt` (our own: every syntax item, dot
   files, `**` in all positions, escapes, malformed brackets) plus
   50,000 seeded random pattern/name pairs. Output:
   `testdata/wildmatch_git.json` with the git version and command line.
   - For `Ignore` (bytes, ASCII folding) every case is compared,
     non-ASCII included, except the icase cases with a single letter in
     brackets (our deliberate difference).
   - For `Pattern` (runes, Unicode folding) cases with non-ASCII bytes
     in `?` or bracket positions, and icase cases with non-ASCII
     letters, are skipped; the rest must agree.
   - Where git says "no match" for a malformed pattern, `Compile` must
     return a `*SyntaxError`.
3. **check-ignore oracle (Ignore).** The same script builds temporary
   repositories from `testdata/ignore_cases/*.txtar` (our own: root and
   nested `.gitignore`, `info/exclude`, a per-user file, negation under
   excluded parents, `dir/` rules on files and on symbolic links,
   trailing spaces and escapes, `\#`, `\!`, CRLF, BOM, `**` forms,
   malformed lines, symbolic-link `.gitignore` files, walk roots inside
   excluded directories) plus random trees and rule files, runs
   `git -c core.ignorecase=<b> check-ignore --no-index -v -n --stdin`
   on every path, and records source, line, pattern and result in
   `testdata/check_ignore_git.json`.
4. **Bash braces.** `testdata/oracle/gen_bash.sh` runs
   `bash --norc -c 'set -f; printf "%s\n" PATTERN'` (bash 5.2, version
   recorded; run, not vendored) over a corpus restricted to
   `[a-z0-9{},\/*?.]` so nothing can execute, into
   `testdata/braces_bash.json` for `Expand`. Documented deviations are
   skipped with a reason. zsh is not installed here and is a non-goal.
5. Default `go test` is hermetic and reads only the JSON files; the
   generators run only with `GLOB_ORACLE=1`. `testdata/NOTICE` says the
   expectations were produced by git and bash on our own inputs and
   that no git or bash test data is included.
6. README testing-table row once implemented: "`text/glob` | N matcher
   cases and M check-ignore paths from git 2.47.1 on our own and random
   corpora; brace expansion against bash 5.2; fuzzed".

## Fuzz plan

- `FuzzCompileMatch(pattern, name)`: never panics; a step counter
  asserts work ≤ c·m·n with m ≤ 4·len+2 (no hidden backtracking); every
  error is a `*SyntaxError` or matches `ErrTooLarge` and
  `ErrBadPattern`.
- `FuzzPathMatch`: on patterns of the common subset (no `{`, `}`, `**`,
  `[!`, `[:`, `[]`, `[x-]`), and names without `/` when the pattern has
  a bracket expression, `Match` equals `path.Match` whenever
  `path.Match` returns no error, and Compile errors exactly when
  `path.Match` does.
- `FuzzExpand`: count ≤ MaxBraceExpansions; Compile and Expand reject
  the same patterns; `Compile(p).Match(s)` equals "some
  `Compile(e, NoBraces)` for e in `Expand(p)` matches s". Seeds: the
  cases listed under Correctness, plus `{a,[}`, `{[,a}b]`, `{a}`, `}{`.
- `FuzzReference`: against a deliberately simple recursive matcher in
  the test, written from the documented rules, on inputs ≤ 12 bytes.
- `FuzzIgnore(file bytes, path)`: AddFile never panics;
  `Check(...).Ignored == Match(...)`; `Match` agrees with what
  `Ignore.WalkDir` visits over an `fstest.MapFS` built from the path.
- `FuzzCouldMatchUnder`: `Match(dir+"/"+rest)` implies
  `CouldMatchUnder(dir)`.

## Comparison with existing Go packages (API ideas only, no code copied)

- `path.Match`, `filepath.Match`, `fs.Glob`: no `**`, no braces;
  `fs.Glob`'s contract is kept for `Glob` and its error value reused.
- `github.com/bmatcuk/doublestar/v4`: `**`, braces, `Glob(fsys)` with
  options. Differences: `a/**` matches `a`; `{a}` is `a`; recursive
  matcher, can be exponential; no gitignore. We take `Glob(fsys,
  pattern)` and pruning.
- `github.com/gobwas/glob`: compile once, configurable separators; `**`
  means "anything", not whole elements. We take compile-once and
  literal fast paths.
- `github.com/go-git/go-git/v5/plumbing/format/gitignore`: matcher with
  per-directory domains. We take rule bases per directory and add
  `Check`, gitignore escapes, byte semantics and limits.
- `github.com/sabhiram/go-gitignore`, `github.com/denormal/go-gitignore`:
  translation to regular expressions, partial conformance. We use an
  automaton with a documented bound instead.

## Review findings and how they were handled (2026-12-09 revision)

1. Byte-based git matching: `Ignore` is byte-based like git, `Pattern`
   rune-based; documented on `Ignore`, `IgnoreOptions.IgnoreCase` and in
   `doc.go`; oracle split accordingly.
2. git's `[B]` icase quirk: `Ignore` folds ASCII only and folds single
   bracket letters (deliberate difference, recorded on
   `IgnoreOptions.IgnoreCase`; oracle skips those cases).
3. Automaton bound: product construction and proof above
   (m ≤ 4·len+2); seeds listed.
4. `(*Ignore).AddFS` added; `LoadIgnore` defined through it; precedence
   for per-user and `info/exclude` files documented.
5. Ignore files: regular files only per the listing, optional `Lstat`,
   `Stat` after open, `io.LimitReader` at limit+1, no symbolic links,
   no pipes.
6. `MaxTotalRuleBytes` (1 MiB) added; per-rule and per-Match cost
   documented on `Ignore`.
7. `SyntaxError.Unwrap() []error` with both `ErrBadPattern`s; Compile's
   limit errors also match `ErrBadPattern`; message "glob: limit
   exceeded".
8. Spec gaps documented: 2+ stars, `**\/`, `x/**` vs `x/`, leading
   spaces, `\\ `, `[a-c-e]`, `[]-a]`, `Rule.Pattern` keeps `!` and `/`,
   `Rule.Line` 1-based, `\n` in `AddLines`, symbolic links pass
   `isDir` false, walk root inside an ignored directory.
9. `{a,[}` and `{[,a}b]` are SyntaxErrors in both Compile and Expand.
10. Public-domain claim removed; corpus-author rule added.
11. `Pattern.WalkDir` takes root; symbolic links not followed by `Glob`
    (unlike `fs.Glob` over `os.DirFS`) documented; "one-word change"
    dropped.
12. `Example_filesToSearch` combines `Ignore.WalkDir`, `Match` and
    `CouldMatchUnder`.
13. Unreadable ignore file: the directory's entries are skipped (fail
    closed), documented on `WalkDir` and `AddFS`.
14. `CouldMatchUnder` documented as "never false when a match exists";
    `SyntaxError.Offset` (then `Pos`) bytes versus regex characters documented.
- Documentation gate: when-not-to-use and quick start in `doc.go`;
  git configuration explained in plain words; `Result` documented
  without reference to git's flags; zero and nil `Ignore`, zero
  `Pattern` and package-level concurrency documented; every Example
  states its expected output.

## Open questions

None blocking. Decided by the Library Manager: git as oracle with no
t3070 rows; `Ignore` folds ASCII, `Pattern` Unicode; unclosed `{` is an
error and `{a}` literal; `AddOverride` later as an extra precedence
level; no context on walkers; `QuoteIgnore` added; `Glob` returns
directories without a slash. For the re-review: is the deliberate
difference on `[B]` under `IgnoreCase` acceptable, or should `Ignore`
reproduce git exactly there too?
