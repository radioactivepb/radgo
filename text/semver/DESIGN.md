# text/semver design (API sketch, revision 1, 2026-12-09)

Status: stage 1 sketch. The Go files hold the full documented API; bodies
that need real work panic with "unimplemented". Nothing is vendored yet;
section 8 says what will be and under which licence.

## 1. Purpose

Parse, compare, format and increment Semantic Versioning 2.0.0 versions,
and match them against version ranges, for: update checks against a
release feed, plugin and protocol compatibility checks, package-manager
style dependency constraints, reading `package.json`, git tags and Go
module versions.

## 2. Scope and non-goals

In scope:

- `Version`: SemVer 2.0.0 exactly, strict parse, exact section 11 order,
  byte-exact `String` round trip of strict input, increments,
  `encoding.TextMarshaler`/`TextUnmarshaler`, sort helpers.
- Named lenient dialects, opt-in: npm (default and loose) and Go module
  syntax.
- `Range`: node-semver 7.x range syntax and matching semantics,
  desugared form identical to node-semver's `Range.range`.

Non-goals (v0.1):

- Cargo requirement syntax (section 6.3), Python PEP 440, Debian/RPM
  version ordering, Maven, Ruby `Gem::Requirement`, CalVer. These are
  different orderings or grammars, not SemVer dialects.
- Dependency resolution (MVS, SAT); this package only answers "does v
  satisfy r".
- Range algebra beyond matching: `intersects`, `subset`, `minVersion`,
  `outside`/`gtr`/`ltr`, `simplifyRange`. Add-only later (section 10).
- node-semver's `coerce` ("version 1.2 of foo" -> 1.2.0). It is a
  heuristic, not a syntax; a caller can do it with a regexp.

## 3. Standards followed

- Semantic Versioning 2.0.0, https://semver.org/spec/v2.0.0.html
  (source `semver.md` in github.com/semver/semver).
  - Section 2: normal version `X.Y.Z`, non-negative integers, no leading
    zeros.
  - Section 9: pre-release, `-` then dot-separated identifiers of
    `[0-9A-Za-z-]`, non-empty, numeric identifiers without leading zeros.
  - Section 10: build metadata, `+` then dot-separated identifiers of
    `[0-9A-Za-z-]`, non-empty, leading zeros allowed; ignored for
    precedence.
  - Section 11: precedence (11.2 numeric X, Y, Z; 11.3 pre-release lower
    than release; 11.4 identifier-wise rules 11.4.1-11.4.4).
  - The Backus-Naur grammar and the FAQ's suggested regular expression
    (the one with numbered capture groups). FAQ "Does SemVer have a size
    limit?": no; our limits (section 5) are an explicit, documented
    implementation choice. FAQ "Is v1.2.3 a semantic version?": no; so
    `Parse` rejects it and `ParseWith` accepts it by dialect.
- node-semver 7.x (`npm/node-semver`, README "Ranges", "Advanced Range
  Syntax", "Prerelease Tags", "Functions" for `inc`). Behaviour was
  checked against semver@7.7.2 while writing this sketch.
- golang.org/x/mod/semver (Go modules reference, "Versions"): leading
  `v`, `vMAJOR` and `vMAJOR.MINOR` shorthands, `+incompatible`.

## 4. API and rationale

Files: `version.go`, `compare.go`, `inc.go`, `range.go`, `options.go`,
`errors.go`, `doc.go`.

### 4.1 Version

```go
type Version struct{ /* major, minor, patch uint64; pre, build string */ }

func New(major, minor, patch uint64) Version
func Parse(s string) (Version, error)               // strict
func ParseWith(s string, opt *Options) (Version, error)
func MustParse(s string) Version
func IsValid(s string) bool

func (v Version) Major() uint64
func (v Version) Minor() uint64
func (v Version) Patch() uint64
func (v Version) Prerelease() string                // "rc.1"
func (v Version) Build() string                     // "build.7"
func (v Version) PrereleaseIdentifiers() []string
func (v Version) BuildIdentifiers() []string
func (v Version) IsPrerelease() bool
func (v Version) Core() Version                     // X.Y.Z only
func (v Version) WithPrerelease(ids ...string) (Version, error)
func (v Version) WithBuild(ids ...string) (Version, error)
func (v Version) String() string                    // strict form, no "v"
func (v Version) Tag() string                       // "v" + String()
func (v Version) MarshalText() ([]byte, error)
func (v *Version) UnmarshalText([]byte) error       // strict
```

- **Unexported fields.** A `Version` cannot hold an invalid version:
  every constructor validates. blang/semver exports fields and lets
  callers build `1.0.0-01`; Masterminds hides them. Hiding them is
  API.md's "hard to misuse", and the zero value 0.0.0 is valid, so the
  zero value stays useful.
- **Pre-release and build as strings, not slices.** `Version` stays
  comparable (usable as a map key, `==` means identical including
  build), copies are cheap, and the strict `String` is just
  concatenation. Compare walks the dot-separated strings without
  allocating. `==` versus precedence is spelled out in the type doc and
  `Equal`.
- **uint64 numbers.** As the task asks; Go module and node-semver
  numbers beyond that are covered in 6.2.
- **`Parse` strict, lenient under a name.** `ParseWith` with
  `Options.Dialect`, zero = `Strict`: lenience is never the accidental
  default, and every dialect produces the same `Version`. A separate
  `ParseLoose` was considered; one entry point with a dialect enum
  scales to Cargo later without new functions and matches the
  options-struct rule of API.md (`ini.Options`, `fts.New(nil)`).
- **`String` always strict.** Lenient input is normalized (`v1.2` ->
  `1.2.0`, npm loose `01.2.3beta` -> `1.2.3-beta`). `Tag` gives the `v`
  form for git and Go.
- **TextUnmarshaler is strict.** Configuration files that should accept
  `v1.2.3` parse a string field with `ParseWith`. (Open question 5.)

### 4.2 Comparison and sorting

```go
func Compare(a, b Version) int                      // section 11, build ignored
func CompareBuild(a, b Version) int                 // total order, 0 iff a == b
func (v Version) Compare(w Version) int
func (v Version) Less(w Version) bool
func (v Version) Equal(w Version) bool              // same precedence
func Sort(vs []Version)                             // by CompareBuild
type Versions []Version                             // sort.Interface by Compare
```

`Compare` has the `slices.SortFunc` signature. Numeric pre-release
identifiers compare by length then bytes (no leading zeros, so this is
numeric order) with no size limit and no conversion. `CompareBuild`
orders build identifiers like pre-release identifiers (node-semver's
`compareBuild`), then by bytes for `01` versus `1`, so it is a total
order consistent with `==`; `Sort` uses it so output is deterministic.
`Versions` exists because API.md asks for `sort.Interface` where
natural; with `sort.Stable` it keeps input order among equals.

### 4.3 Increments

```go
type Part uint8 // Major, Minor, Patch, PreMajor, PreMinor, PrePatch, Prerelease, Release
func (v Version) Inc(p Part, preid string) (Version, error)
func (v Version) IncMajor() (Version, error)
func (v Version) IncMinor() (Version, error)
func (v Version) IncPatch() (Version, error)
```

The spec only says "increment and reset lower parts" (sections 6-8);
how increments interact with pre-releases is convention, so we copy
node-semver's `inc` (each `Part` documents its examples) and get its
144-line fixture for free. Increments return an error because
`MaxUint64 + 1` must be `ErrOverflow`, not 0. node-semver's
`identifierBase` argument ("start numbering at 1") is not offered
(open question 7).

### 4.4 Ranges

```go
type Op uint8 // OpEQ, OpLT, OpLE, OpGT, OpGE
type Comparator struct{ Op Op; Version Version }
func (c Comparator) Matches(v Version) bool
type Range struct{ /* [][]Comparator, includePrerelease */ }
func ParseRange(s string, opt *Options) (Range, error)
func MustParseRange(s string) Range
func (r Range) Contains(v Version) bool
func (r Range) Max(vs []Version) (Version, bool)
func (r Range) Min(vs []Version) (Version, bool)
func (r Range) Sets() [][]Comparator
func (r Range) IncludePrerelease() bool
func (r Range) String() string
func (r Range) MarshalText() ([]byte, error)
func (r *Range) UnmarshalText([]byte) error
```

**Syntax decision: node-semver ranges.** Reasons:

1. It is the de facto standard: npm, yarn, pnpm, Deno's `std/semver`,
   Composer (close), and most "semver range" libraries in other
   languages follow it. Users who type `^1.2` expect its meaning.
2. It has a large public fixture set (range-include, range-exclude,
   range-parse) under a permissive licence, so behaviour can be
   checked, which API.md requires for a stable package.
3. Its desugaring to primitive comparators is fully specified by its
   output (`Range.range`), so `String` can be compared byte for byte.
4. Its pre-release rule (a pre-release matches only when the range names
   a pre-release of the same `X.Y.Z`) is the behaviour people want from
   "^1.2.3" (no surprise betas), and `IncludePrerelease` switches it off.

Masterminds/semver's constraint syntax is node-like but adds `,` as AND
and differs in pre-release and `^0.0` handling; hashicorp/go-version
uses `~>` and `,` (Ruby/Terraform). Neither has a published conformance
suite. node-semver also accepts `~>` as tilde, so Ruby-style users are
partly served.

Range zero value matches nothing (fail closed), unlike `""`/`*`. The
parser is a hand-written linear scanner, not node-semver's regexps
(node-semver had ReDoS CVE-2022-25883 in range parsing); limits in
section 5.

### 4.5 Options and dialects

```go
type Dialect uint8 // Strict (zero), NPM, NPMLoose, GoModule
type Options struct {
    Dialect           Dialect
    MaxLength         int  // DefaultMaxLength 256
    MaxIdentifiers    int  // DefaultMaxIdentifiers 64
    MaxRangeLength    int  // DefaultMaxRangeLength 4096
    MaxComparators    int  // DefaultMaxComparators 256
    IncludePrerelease bool // ranges only
}
```

One struct for versions and ranges because ranges contain versions and
must apply the same dialect and limits to them.

| Dialect | Version accepts beyond Strict | Ranges |
|---|---|---|
| `Strict` | nothing | node-semver grammar, versions strict |
| `NPM` | surrounding blanks, one leading `v` | as node-semver default (`=`, `v`, blanks after operators) |
| `NPMLoose` | runs of `v`/`=`/blanks, leading zeros (dropped), `1.2.3beta` | as node-semver `{loose: true}` |
| `GoModule` | required `v`; `vX`, `vX.Y` shorthands | `ErrUnsupported` |

## 5. Limits (untrusted input)

| Limit | Default | Error |
|---|---|---|
| version string length | 256 bytes (node-semver `MAX_LENGTH`) | `ErrTooLarge` |
| pre-release + build identifiers | 64 | `ErrTooLarge` |
| range string length | 4096 bytes | `ErrTooLarge` |
| comparators after desugaring | 256 | `ErrTooLarge` |
| X, Y, Z | `math.MaxUint64` | `ErrOverflow`, never wrap |
| desugared bounds (`^MaxUint64.0.0` needs MaxUint64+1) | `math.MaxUint64` | `ErrOverflow` |
| Inc past MaxUint64 | | `ErrOverflow` |

Zero or negative option fields mean the default; an unknown `Dialect`
fails every parse with `ErrUnsupported` (fail closed). Parsing is one
pass, O(n), no recursion, so no depth limit is needed. `Contains` is
O(comparators). Numeric pre-release identifiers need no limit: they are
compared as digit strings, and Inc increments them as digit strings.

## 6. Error model

- Sentinels: `ErrInvalid`, `ErrTooLarge`, `ErrOverflow`, `ErrUnsupported`.
- Typed: `*SyntaxError{Input, Offset, Msg, Err}`, `Unwrap() = Err`, one
  of the sentinels. `Input` is truncated to 64 bytes plus `...`.
- Messages: `semver: "1.02.3": offset 2: leading zero in minor version`.
- `WithPrerelease`, `WithBuild`, `Inc` return plain wrapped sentinels
  (`fmt.Errorf("semver: pre-release identifier %q: %w", id, ErrInvalid)`).
- Nothing panics on input; `Must*` panic by design.

### 6.2 Known, intended divergences

- node-semver rejects X, Y, Z above 2^53-1 (`MAX_SAFE_INTEGER`, its
  invalid-versions "too big" rows, e.g. `90071992547409910.0.0`); we
  accept up to 2^64-1. Those fixture rows are listed as expected
  differences in the test, with this reason.
- x/mod/semver accepts numbers of any length; we return `ErrOverflow`
  above 2^64-1. x/mod's `Compare` ranks invalid strings below all valid
  ones; we have no invalid `Version`, so the case does not arise.
- x/mod's `Canonical` drops build metadata; `Tag` keeps it (documented).

## 7. Concurrency

`Version`, `Range`, `Comparator` are immutable values, safe for
concurrent use. No package state, no `init`.

## 8. Conformance plan

All data lives in `text/semver/testdata/` with a `README` naming source,
commit or version, licence and how to regenerate. Default `go test` is
hermetic.

1. **semver.org spec.** Every example in sections 9, 10 and 11
   (`1.0.0-x-y-z.--`, `1.0.0+21AF26D3----117B344092BD`, the 11.4 chain
   `1.0.0-alpha < 1.0.0-alpha.1 < 1.0.0-alpha.beta < 1.0.0-beta <
   1.0.0-beta.2 < 1.0.0-beta.11 < 1.0.0-rc.1 < 1.0.0`). The spec text is
   CC BY 3.0 (stated at the end of `semver.md`; the repository has no
   separate LICENSE file, checked 2026-12-09). Short version strings are
   quoted with attribution in `testdata/README`.
2. **The FAQ regular expression's valid/invalid lists.** The FAQ links
   regex101.com/r/Ly7O1x/3 and /r/vkijKf/1, whose test strings are the
   commonly reproduced list of valid and invalid versions (exact counts
   to be recorded when transcribed).
   They are not in the semver repository; we transcribe them into
   `testdata/semver_org.txt` with attribution under the spec's CC BY 3.0
   (open question 6). Beyond the list, the regex itself is an oracle:
   Go's `regexp` (RE2) compiles it unchanged, so `Parse` is tested
   against it on the list and in fuzzing, including the five captures.
3. **node-semver 7.x fixtures** (ISC, Isaac Z. Schlueter and
   Contributors; LICENSE copied to `testdata/node/LICENSE`):
   `valid-versions`, `invalid-versions`, `comparisons`, `equality`,
   `increments`, `range-include`, `range-exclude`, `range-parse`. They
   are JS modules; `testdata/node/gen.mjs` (run with Node and a pinned
   `semver@7.7.2` from `npm ci` in a scratch directory) `require`s them
   and writes JSON with options normalized to
   `{loose, includePrerelease}`, mapped to `Dialect` NPM/NPMLoose and
   `IncludePrerelease`. Rows using features we omit (`identifierBase`,
   RegExp or object inputs) are written with a `skip` reason, so
   coverage is visible. The same script also writes `node_diff.json`:
   about 20,000 generated versions and ranges (mutations of the
   fixtures) with node-semver's `valid`, `compare`, `satisfies` and
   `Range.range` results, for a wider differential test.
4. **golang.org/x/mod/semver cross-check.** We cannot import it, so
   `testdata/xmod/` is a separate tiny module (its own `go.mod`
   requiring a pinned x/mod; ignored by `go build ./...` because it is
   under `testdata`) whose `main.go` reads `corpus.txt` (the spec list,
   Go-style variants, `+incompatible` cases, shorthands, overflow cases)
   and writes `xmod.json` with `IsValid`, `Canonical`, `Major`,
   `MajorMinor`, `Prerelease`, `Build` and pairwise `Compare`. The test
   checks `ParseWith(GoModule)` validity, `Tag()` against `Canonical`
   (build stripped), and `Compare` sign, with section 6.2's overflow
   rows as expected differences. Regenerate with
   `cd testdata/xmod && go run . > ../xmod.json` (needs network once).
   Only x/mod's output is stored, not its code (it is BSD-3 anyway).
5. Unit tests for limits, overflow at exactly 2^64-1 and 2^64, error
   types and offsets, `TextMarshaler` through `encoding/json`, and the
   zero values (`Version{}` = 0.0.0, zero `Range` matches nothing).

README testing row, once done: "semver.org examples and FAQ regex lists
plus the regex itself as an oracle; node-semver 7.7.2 fixtures (N rows,
M skipped) and 20,000 generated cases; x/mod/semver on K versions."

## 9. Fuzz plan

- `FuzzParse`: for any input, `Parse` never panics and agrees with the
  official regex (with the limits applied first). On success
  `String() == input` and `Parse(String())` is `==` the value.
- `FuzzParseDialects`: each dialect never panics; on success
  `Parse(v.String())` succeeds and is `==` v (strict normal form), and
  NPM acceptance implies NPMLoose acceptance with the same value.
- `FuzzCompare`: three fuzzed strings parsed (skipping failures):
  `Compare(a,a)==0`; `sign(Compare(a,b)) == -sign(Compare(b,a))`;
  transitivity of `<=` across a, b, c; `Compare(a,b)==0` iff
  `a.Core()==b.Core() && a.Prerelease()==b.Prerelease()`;
  `CompareBuild(a,b)==0` iff `a==b`; `Sort` result is sorted and a
  permutation.
- `FuzzInc`: on success the result is valid, `Compare(result, v) > 0`
  for Major/Minor/Patch/Pre* and Prerelease, and has no build.
- `FuzzParseRange`: never panics, bounded time (limits); on success
  `ParseRange(r.String())` has the same `Sets`; `Contains` agrees with a
  direct evaluation of `Sets` plus the pre-release rule.
- Seeds: all fixture strings. Nightly long run as other packages do.

## 10. Comparison with other Go packages (ideas only, no code copied)

| Package | Notes |
|---|---|
| golang.org/x/mod/semver | String functions only (`IsValid`, `Compare`, `Canonical`); `v` required; no ranges. Its string-in, string-out style is simple but re-parses each call and cannot say why input is invalid. |
| github.com/Masterminds/semver/v3 | `*Version` pointer, lenient `NewVersion` by default plus `StrictNewVersion`; `Constraints` with node-like but not identical syntax; `Inc*` methods. We take the strict/lenient split but make strict the default and lenience named. |
| github.com/blang/semver/v4 | Value `Version` with exported fields and `[]PRVersion`; ranges with its own syntax (`>1.0.0 <2.0.0 || >=3.0.0`), no caret/tilde. We take value semantics but hide fields. |
| github.com/hashicorp/go-version | Not SemVer-strict (any number of segments), Ruby-style constraints. Shows the cost of no spec: ordering surprises. |

Later add-only candidates: `Range.Intersects`, `Range.Subset`,
`Range.MinVersion`, a `Cargo` dialect, `Options`-aware text unmarshal
helper.

## 11. Open questions for the reviewer / Library Manager

1. Unexported fields with accessors (always valid) versus exported
   fields (blang style, simpler literals). Sketch chooses unexported.
2. Pre-release and build stored as strings (comparable, cheap) versus
   slices (faster repeated Compare on long pre-releases). Sketch chooses
   strings.
3. Numbers: uint64 with `ErrOverflow`, diverging from node-semver's
   2^53-1 cap and x/mod's unbounded digits (6.2). Add an
   `Options.MaxNumber` for exact node-semver parity, or leave it?
   Sketch leaves it.
4. **Cargo**: recommended out of scope for v0.1. Its grammar is close to
   node-semver (bare `1.2.3` means `^1.2.3`, `,` is AND, no `||`, no
   hyphen ranges, `*` rules and pre-release matching differ slightly),
   so it fits later as a `Cargo` Dialect read by `ParseRange`, add-only.
   Its test data (the `semver` crate's tests) is MIT/Apache-2.0. Do it
   now, or wait for a user?
5. `UnmarshalText` strict only. Should there be a way to unmarshal
   `v1.2.3` from config (a `Lenient` wrapper type, or accept NPM dialect
   by default in `UnmarshalText`)? Sketch: strict, callers use
   `ParseWith`.
6. Licence of the regex101 valid/invalid lists: treat as part of the
   CC BY 3.0 spec material with attribution (sketch's plan), or write
   our own list from the BNF and use the regex only as an oracle?
7. node-semver `inc` `identifierBase` ("rc.1" instead of "rc.0"): add a
   parameter now, an `IncWith(p, preid, base)` later, or never?
8. Names: `ParseWith` (versus `ParseOptions`/`ParseDialect`), `Tag`
   (versus `VString`), `Range.Max`/`Min` (versus node's
   `MaxSatisfying`), consts `Major`... for `Part`.
9. `Sort` uses `CompareBuild` (deterministic) while `Versions.Less` uses
   `Compare` (precedence, stable sort keeps order). Acceptable, or make
   `Versions` use `CompareBuild` too?
10. Is `text/` the right domain, or would a future `pkg/` or `dep/`
    domain (with Cargo, PEP 440, Debian versions) be better?
