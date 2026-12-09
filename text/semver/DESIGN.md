# text/semver design (API sketch, revision 2, 2026-12-09)

Status: stage 1 sketch, revised after the independent review of 4ba7a9b
and the documentation gate (section 12). The Go files hold the full
documented API and the planned package doc (`doc.go`) in full; bodies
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
  `encoding.TextMarshaler`/`TextUnmarshaler`, a deterministic `Sort`.
- Named lenient dialects, opt-in: npm (default and loose) and Go module
  syntax.
- `Range`: node-semver 7.x range syntax and matching semantics, with
  desugaring and normalization identical to node-semver's `Range.range`.

Non-goals (v0.1):

- Cargo requirement syntax (waits for a user, section 11), Python
  PEP 440, Debian/RPM version ordering, Maven, Ruby
  `Gem::Requirement`, CalVer. These are different orderings or
  grammars, not SemVer dialects. `doc.go` "When not to use it" names
  them for users.
- Dependency resolution (MVS, SAT); this package only answers "does v
  satisfy r".
- Range algebra beyond matching: `intersects`, `subset`, `minVersion`,
  `outside`/`gtr`/`ltr`, `simplifyRange`. Add-only later.
- node-semver's `coerce` ("version 1.2 of foo" -> 1.2.0). It is a
  heuristic, not a syntax.
- Text encoding of `Range` (section 4.4).

### 2.1 Relation to app/update

`app/update/version.go` has `Compare(a, b string) int`, a forgiving
comparison for update feeds. It differs from `text/semver` on purpose:

| Input | app/update.Compare | text/semver |
|---|---|---|
| `v1.2.3`, `V1.2.3` | "v"/"V" ignored | `Parse` error; `NPM`/`GoModule` accept `v` (not `V`) |
| `1.2` | equals `1.2.0` | `Parse` error; `GoModule` accepts `v1.2` |
| `2024.10.1.5`, `1.0.0.0` | compared component-wise | error (not SemVer) |
| leading zeros `01.2.3` | numeric, accepted | error; `NPMLoose` accepts |
| pre-release numbers > 2^64 | compared as text | compared numerically as digit strings |
| bad input | always some order | `*SyntaxError` |

app/update may move onto `text/semver` (with a lenient dialect plus its
own fallback for non-SemVer feeds) once `text/semver` is stable; until
then it must not depend on it (API.md: stable packages do not depend on
experimental ones). `doc.go` points users of plain comparisons there.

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
    limit?": no; our limits (section 5) are an explicit implementation
    choice. FAQ "Is v1.2.3 a semantic version?": no; so `Parse` rejects
    it and `ParseWith` accepts it by dialect.
- node-semver 7.x (`npm/node-semver`, README "Ranges", "Advanced Range
  Syntax", "Prerelease Tags", "Functions" for `inc`; `range.bnf`;
  `classes/range.js` for desugaring and normalization). Behaviour in
  this document was checked against semver@7.7.2 (gitHead
  281055e7716ef0415a8826972471331989ede58c).
- golang.org/x/mod/semver (Go modules reference, "Versions"): leading
  `v`, `vMAJOR` and `vMAJOR.MINOR` shorthands, `+incompatible`.

## 4. API and rationale

Files: `doc.go`, `version.go`, `compare.go`, `inc.go`, `range.go`,
`options.go`, `errors.go`, `example_test.go`.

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

- **Unexported fields** (review: agreed). A `Version` cannot hold an
  invalid version; the zero value 0.0.0 is valid.
- **Pre-release and build as strings** (review: agreed). `Version` is
  comparable; `==` means identical including build, `Compare`/`Equal`
  mean precedence, as `time.Time`'s `==` versus `Equal`. Consequence,
  documented on the type: `1.0.0+a` and `1.0.0+b` are distinct map
  keys; `v.WithBuild()` merges them.
- **uint64 numbers**, `ErrOverflow` above; no `MaxNumber` option
  (review decision). node-semver's 2^53-1 cap is a listed difference.
- **`Parse` strict, lenient under a name**: `ParseWith` with
  `Options.Dialect`, zero = `Strict`.
- **`String` always strict**; `Tag` gives the `v` form.
- **TextUnmarshaler strict** (review decision).

### 4.2 Comparison and sorting

```go
func Compare(a, b Version) int                      // section 11, build ignored
func CompareBuild(a, b Version) int                 // total order, 0 iff a == b
func (v Version) Compare(w Version) int
func (v Version) Less(w Version) bool
func (v Version) Equal(w Version) bool              // same precedence
func Sort(vs []Version)                             // by CompareBuild
```

`Compare` has the `slices.SortFunc` signature. Numeric pre-release
identifiers compare by length then bytes (they have no leading zeros, so
this is numeric order) with no size limit.

`CompareBuild` (review finding 5): build identifiers may have leading
zeros, so an all-digit build identifier skips its leading zeros before
the length-then-digits comparison; only when every identifier ties
numerically are the raw bytes compared, so `+01` and `+1` are ordered
but `+01.b` versus `+1.a` is decided by `b`/`a`. Result: a total order
with `CompareBuild(a, b) == 0` exactly when `a == b`.

The `Versions` sort.Interface type was removed (review decision);
`Sort` uses `CompareBuild`; a stable precedence sort is
`slices.SortStableFunc(vs, semver.Compare)`.

### 4.3 Increments

```go
type Part uint8 // Major, Minor, Patch, PreMajor, PreMinor, PrePatch, Prerelease, Release
func (v Version) Inc(p Part, preid string) (Version, error)
func (v Version) IncMajor() (Version, error)
func (v Version) IncMinor() (Version, error)
func (v Version) IncPatch() (Version, error)
```

Copied from node-semver's `inc` (fixtures apply). Errors: `ErrOverflow`
at MaxUint64, `ErrInvalid`. No length limit (finding 6).

`Prerelease` with a preid (finding 4) is node-semver's algorithm and can
lower or keep the version: after incrementing the last numeric
identifier, the pre-release is replaced by `preid.0` unless its first
identifier equals preid and its second is numeric. So
`1.2.4-beta.0` + `alpha` -> `1.2.4-alpha.0` (lower), `1.2.4-alpha.x` +
`alpha` -> `1.2.4-alpha.0` (lower), and a dotted preid never equals one
identifier: `1.2.4-alpha.1.0` + `alpha.1` -> `1.2.4-alpha.1.0` (same).
Dotted preids stay accepted because node-semver's fixtures use them
(`alpha.1.1a`); this is documented on `Prerelease` and `Inc`.
`identifierBase` waits for a later `IncWith` (review decision).

### 4.4 Ranges

```go
type Op uint8 // OpEQ, OpLT, OpLE, OpGT, OpGE
type Comparator struct{ Op Op; Version Version }
func (c Comparator) Matches(v Version) bool
func (c Comparator) String() string
type Range struct{ /* [][]Comparator, includePrerelease */ }
func ParseRange(s string, opt *Options) (Range, error)
func MustParseRange(s string) Range
func (r Range) Contains(v Version) bool
func (r Range) MaxSatisfying(vs []Version) (Version, bool)
func (r Range) MinSatisfying(vs []Version) (Version, bool)
func (r Range) Sets() [][]Comparator
func (r Range) IncludePrerelease() bool
func (r Range) String() string
```

**Syntax decision: node-semver ranges.** Reasons:

1. De facto standard: npm, yarn, pnpm, Deno's `std/semver` and most
   "semver range" libraries in other languages follow it.
2. A large public fixture set (range-include, range-exclude,
   range-parse) under ISC, so behaviour can be checked.
3. Its desugared, normalized output (`Range.range`) is fully specified
   by the implementation, so `String` can be compared byte for byte.
4. Its pre-release rule is what people want from `^1.2.3` (no surprise
   betas); `IncludePrerelease` switches it off.

Masterminds/semver's constraints add `,` and differ on pre-releases and
`^0.0`; hashicorp/go-version uses Ruby's `~>` and `,`. Neither has a
published conformance suite. node-semver also accepts `~>` as tilde.

**Normalization** (finding 2), as `classes/range.js` lines 36-67 and
133-167 in 7.7.2, documented on `ParseRange`:

- `range.trim().replace(/\s+/g, ' ')`: we collapse ASCII blanks only;
  Unicode whitespace that JS `\s` matches (U+00A0, U+FEFF, U+2028...)
  is an error here (listed difference).
- per set: `>=0.0.0` (or `>=0.0.0-0` with IncludePrerelease) becomes
  `*`; duplicate comparators kept once at first position; `*` dropped
  from a set with other comparators; any `<0.0.0-0` collapses its set to
  `<0.0.0-0`;
- across sets: null sets dropped when there are several (first kept if
  all are null); any remaining set equal to `*` makes the range `*`;
- contradictory sets (`1.2.3 2.0.0`) are kept, as node does.
- node's loose mode drops comparators it cannot parse (lines 142-146);
  `NPMLoose` returns an error instead (listed difference).

**IncludePrerelease** (finding 3), documented on the option: `-0` on the
lower bound of x-ranges, partial carets and full carets on `0.x`
(`^1.2.3` unchanged; tildes unchanged in 7.7.2 — checked, the reviewer's
"tilde" reference does not hold for 7.7.2), and on hyphen-range lower
ends without a pre-release; a hyphen range's full upper end without
pre-release becomes exclusive (`1.2.3 - 2.3.4` -> `>=1.2.3-0 <2.3.5-0`),
an `ErrOverflow` when patch is MaxUint64; `>=0.0.0-0` means `*`.

**Dialects for ranges** (finding 1): `Strict` means node's default range
grammar, the same as `NPM` (SemVer defines no ranges; node's grammar
already includes `v1.2.3`, `=1.2.3`, `>= 1.2.3` and partials), so
`ParseRange(s, nil)` accepts exactly what `new Range(s)` accepts.
`NPMLoose` is node's loose range grammar. `GoModule` is
`ErrUnsupported`.

**Zero Range** matches nothing (`String` `<0.0.0-0`); `""` and `*`
parse to "any version" (but no pre-release without IncludePrerelease).

**No text encoding** (finding 10): `Range.MarshalText` was removed
because the text cannot carry IncludePrerelease, and `UnmarshalText`
with it, so `encoding/json` does not silently write `{}` on one side.
Add-only later with an encoding that keeps the option.

The parser is a hand-written linear scanner, not node-semver's regexps
(node-semver had ReDoS CVE-2022-25883 in range parsing).

### 4.5 Options and dialects

```go
type Dialect uint8 // Strict (zero), NPM, NPMLoose, GoModule
type Options struct {
    Dialect           Dialect
    MaxLength         int  // DefaultMaxLength 256
    MaxRangeLength    int  // DefaultMaxRangeLength 4096
    MaxComparators    int  // DefaultMaxComparators 256
    IncludePrerelease bool // ranges only
}
```

`MaxIdentifiers` was dropped (finding 6): `MaxLength` already bounds the
identifier count (each takes at least two bytes).

"Blanks" means ASCII space, tab, LF, VT, FF, CR (finding 7).

| Dialect | `ParseWith` accepts beyond Strict | `ParseRange` |
|---|---|---|
| `Strict` | nothing | node default range grammar (`v`, `=`, blanks after operators, partials) |
| `NPM` | surrounding blanks, one leading `v` | same as Strict |
| `NPMLoose` | runs of `v`/`=`/blanks; leading zeros in numbers and numeric pre-release identifiers, always dropped; `1.2.3beta` | node loose range grammar; unparseable comparator is an error |
| `GoModule` | required `v`; `vX`, `vX.Y` shorthands | `ErrUnsupported` |

## 5. Limits (untrusted input)

Limits apply only when parsing strings (`ParseWith`, `ParseRange`,
`UnmarshalText`); `New`, `With*`, `Inc`, `String` and `MarshalText`
have none (finding 6), since their inputs are the program's own.

| Limit | Default | Error |
|---|---|---|
| version string length | 256 bytes (node-semver `MAX_LENGTH`) | `ErrTooLarge` |
| range string length | 4096 bytes | `ErrTooLarge` |
| comparators after desugaring | 256 | `ErrTooLarge` |
| X, Y, Z | `math.MaxUint64` | `ErrOverflow`, never wrap |
| desugared bounds (`^MaxUint64.0.0`, IncludePrerelease hyphen upper end) | `math.MaxUint64` | `ErrOverflow` |
| Inc past MaxUint64 | | `ErrOverflow` |

Zero or negative option fields mean the default; an unknown `Dialect`
fails every parse with `ErrUnsupported` (fail closed). Parsing is one
pass, O(n), no recursion. `Contains` is O(comparators).

## 6. Error model

- Sentinels: `ErrInvalid`, `ErrTooLarge`, `ErrOverflow`, `ErrUnsupported`.
- Typed: `*SyntaxError{Input, Offset, Msg, Err}`, `Unwrap() = Err`.
  `Input` is truncated to 64 bytes plus `...`.
- Messages: `semver: "1.02.3": offset 2: leading zero in minor version`.
- `WithPrerelease`, `WithBuild`, `Inc` return plain wrapped sentinels.
- Nothing panics on input; `Must*` panic by design.

### 6.2 Listed differences from the references

Each is an expected-difference row in the conformance tests, with the
reason.

- node-semver rejects X, Y, Z above 2^53-1 (invalid-versions "too big"
  rows); we accept up to 2^64-1.
- node-semver loose keeps leading zeros of numeric pre-release
  identifiers of 2^53 or more (`1.2.3-099999999999999999999`); we
  always strip them.
- node-semver trims and collapses Unicode whitespace (JS `\s`); we take
  ASCII blanks only and reject the rest.
- node-semver loose drops unparseable range comparators; we return an
  error.
- x/mod/semver accepts numbers of any length; we return `ErrOverflow`
  above 2^64-1. x/mod's `Canonical` drops build metadata; `Tag` keeps
  it.

## 7. Concurrency and memory

`Version`, `Range`, `Comparator` are immutable values, safe for
concurrent use. No function retains its arguments; returned slices are
newly allocated. No package state, no `init`.

## 8. Conformance plan

All data lives in `text/semver/testdata/` with a `README` naming source,
commit or version, licence and how to regenerate. Default `go test` is
hermetic.

1. **semver.org spec examples.** Every example in sections 9, 10 and 11
   (`1.0.0-x-y-z.--`, `1.0.0+21AF26D3----117B344092BD`, the 11.4 chain).
   The spec text is CC BY 3.0 (stated at the end of `semver.md`; no
   separate LICENSE file in the repository, checked 2026-12-09); the
   examples are quoted with attribution.
2. **Our own valid/invalid list** (finding 8). The regex101 lists are
   only linked from `semver.md` and are not spec text, so we do not copy
   them. `testdata/versions.txt` is written by us from the BNF: one case
   per production and per rule of sections 2, 9 and 10 (leading zeros in
   each position, `0` alone, empty identifiers, `-` and `--`
   identifiers, `+` without identifiers, `..`, letters in X/Y/Z, `v`
   prefix, blanks, 2^64-1 and 2^64, maximum length +/-1), and a
   `"1.2.3\n"` case: Go's `$` (without `(?m)`) does not match before a
   final newline but PCRE's does, so the regex oracle must not be read
   with PCRE semantics. The FAQ regex is the oracle: Go's `regexp`
   compiles it unchanged (checked), and `Parse` must agree with it on the
   list and in fuzzing, including the five captures.
3. **node-semver 7.7.2 fixtures** (ISC, Isaac Z. Schlueter and
   Contributors; LICENSE copied to `testdata/node/LICENSE`):
   `valid-versions`, `invalid-versions`, `comparisons`, `equality`,
   `increments`, `range-include`, `range-exclude`, `range-parse`.
   `testdata/node/gen.mjs` runs with Node and `semver@7.7.2` installed by
   `npm ci` from a committed lockfile in a scratch directory, `require`s
   the fixtures and writes JSON with options normalized to
   `{loose, includePrerelease}`. The JSON header records the npm version,
   the gitHead (281055e7716ef0415a8826972471331989ede58c) and the
   generator's seed. Rows using features we omit (`identifierBase`,
   RegExp or object inputs) carry a `skip` reason. The same script
   writes `node_diff.json`: about 20,000 versions and ranges mutated
   from the fixtures with a fixed-seed PRNG (seed recorded, so a rerun
   gives identical output), with node-semver's `valid`, `compare`,
   `satisfies` and `Range.range` results.
4. **golang.org/x/mod/semver cross-check.** `testdata/xmod/` is a
   separate module (own `go.mod` and `go.sum` pinning x/mod; ignored by
   `go build ./...` because it is under `testdata`) whose `main.go`
   reads `corpus.txt` and writes `xmod.json` with `IsValid`,
   `Canonical`, `Major`, `MajorMinor`, `Prerelease`, `Build` and
   pairwise `Compare`. The test checks `ParseWith(GoModule)` validity,
   `Tag()` against `Canonical` (build stripped), and `Compare` sign.
   Regenerate with `cd testdata/xmod && go run . > ../xmod.json`. Only
   x/mod's output is stored.
5. Unit tests for limits, overflow at exactly 2^64-1 and 2^64, error
   types and offsets, `TextMarshaler` through `encoding/json`, zero
   values, and every normalization rule of section 4.4.

## 9. Fuzz plan

- `FuzzParse`: never panics and agrees with the official regex (limits
  applied first). On success `String() == input` and
  `Parse(String()) == v`.
- `FuzzParseDialects`: each dialect never panics; on success
  `Parse(v.String()) == v`; NPM acceptance implies NPMLoose acceptance
  with the same value.
- `FuzzCompare`: three fuzzed strings: `Compare(a,a)==0`; antisymmetry
  `sign(Compare(a,b)) == -sign(Compare(b,a))`; transitivity of `<=`;
  `Compare(a,b)==0` iff `a.Core()==b.Core() && a.Prerelease()==
  b.Prerelease()`; the same three laws for `CompareBuild`, plus
  `CompareBuild(a,b)==0` iff `a==b`; `Sort` output sorted and a
  permutation.
- `FuzzInc` (finding 4): the result is valid and has no build;
  `Compare(result, v) > 0` for Major, Minor, Patch, PreMajor, PreMinor,
  PrePatch, Release, and Prerelease with an empty preid; for Prerelease
  with a preid only: same or next Core as for an empty preid, and the
  pre-release starts with preid's identifiers.
- `FuzzParseRange`: never panics, bounded time; on success
  `ParseRange(r.String())` has the same `Sets`; `Contains` agrees with a
  direct evaluation of `Sets` plus the pre-release rule; the
  normalization invariants of 4.4 hold on `Sets`.
- Seeds: all fixture and list strings.

## 10. Comparison with other Go packages (ideas only, no code copied)

| Package | Notes |
|---|---|
| golang.org/x/mod/semver | String functions only; `v` required; no ranges; cannot say why input is invalid. |
| github.com/Masterminds/semver/v3 | `*Version`, lenient by default plus `StrictNewVersion`; node-like but not identical constraints. We take the strict/lenient split, strict by default. |
| github.com/blang/semver/v4 | Value `Version` with exported fields; own range syntax without caret/tilde. We take value semantics but hide fields. |
| github.com/hashicorp/go-version | Not SemVer-strict, Ruby-style constraints. |

## 11. Decisions from review, and remaining questions

Decided (coordinator, 2026-12-09): unexported fields; strings for
pre-release and build; `==` versus `Compare` kept (time.Time precedent);
no `MaxNumber`; Cargo waits for a user (it would be a `Cargo` Dialect
read by `ParseRange`, add-only); `UnmarshalText` strict; own valid list;
`IncWith` later; `Range.Max`/`Min` renamed `MaxSatisfying`/
`MinSatisfying`; `ParseWith`, `Tag`, `Part` constant names kept;
`Versions` removed, `Sort` on `CompareBuild`; zero `Range` matches
nothing; `testdata/xmod` module; `text/` is the domain.

Remaining:

1. node-semver 7.7.2 adds no `-0` to tilde lower bounds with
   IncludePrerelease (checked: `~1.2.3` stays `>=1.2.3 <1.3.0-0`),
   contrary to the review note; the sketch follows 7.7.2. Confirm.
2. Should `NPM` also accept node's `=` prefix for versions in
   `ParseWith`? node's non-loose `valid("=1.2.3")` is null, so the
   sketch says no.

## 12. Revision 2 changes (review of 4ba7a9b, documentation gate)

| # | Finding | Handling |
|---|---|---|
| 1 | Strict ranges = node default | `Dialect` docs, `ParseRange` doc, table 4.5 |
| 2 | Normalization | Listed on `ParseRange` and in 4.4; Unicode whitespace and loose-drop listed as differences |
| 3 | IncludePrerelease | Full rules on `Options.IncludePrerelease`; MaxUint64 hyphen overflow; tilde checked (question 1) |
| 4 | FuzzInc / preid | Property restricted; lowering and dotted preids documented on `Prerelease` and `Inc` |
| 5 | CompareBuild leading zeros | Skip zeros, bytes as last tie-break |
| 6 | Limits | `MaxIdentifiers` removed; limits only on string parsing |
| 7 | NPMLoose, blanks | Always strip pre-release zeros, ASCII blanks; both listed |
| 8 | regex101 | Own list from BNF; regex as oracle; `"1.2.3\n"` case |
| 9 | app/update | Section 2.1; `doc.go` "When not to use it" |
| 10 | Range text | `MarshalText` and `UnmarshalText` removed from `Range` |
| 11 | range.bnf | Copied verbatim into `ParseRange` doc |
| 12 | Generator | Fixed seed and gitHead recorded |
| 13 | Docs | time.Time cited; distinct map keys documented |
| gate | Documentation | `doc.go` has purpose, when to use / not (with alternatives), standalone quick start; every exported identifier documented (behaviour, errors, concurrency, aliasing, zero values, units); runnable `Example` with expected output in comments |

## Pick-up notes (paused 2026-12-09 5:30 AM CST)

Josh paused large feature work, sketch/* toolkit packages included (Library Manager, 2026-12-09). Stage: API sketch only; nothing implemented. Not yet sent to the Library Manager for approval.

**Done.** Revision 0675cf2 handles all 13 review findings (range Strict = node default grammar, node range normalisation documented, IncludePrerelease rules, CompareBuild leading zeros, MaxIdentifiers removed, own valid/invalid list, Range MarshalText/UnmarshalText removed, Versions type removed, Max/Min renamed MaxSatisfying/MinSatisfying) and the documentation gate.

**Next.** Re-review was started and cut off by a usage limit before a verdict. Restart it: verify the 13 findings, and rule on the builder's correction to finding 3 (node-semver 7.7.2 does not add -0 to tilde lower bounds with includePrerelease; carets only for partials and 0.x). Then send to the Library Manager.

**Open questions.** (1) Follow node 7.7.2 tilde behaviour as above? (2) Should the NPM dialect in ParseWith accept "=1.2.3"? (node's non-loose valid rejects it; sketch says no.)
