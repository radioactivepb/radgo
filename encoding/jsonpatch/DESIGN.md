# encoding/jsonpatch design (API sketch, 2026-12-09)

Status: sketch. `patch.go`, `merge.go` and `diff.go` hold the documented
API; bodies return `errUnimplemented`. Pointers come from
`encoding/jsonpointer` (same branch, own DESIGN.md).

## 1. Purpose and scope

Apply and create JSON Patch (RFC 6902) and JSON Merge Patch (RFC 7396)
documents, on decoded `any` trees and on JSON text. Users: HTTP `PATCH`
handlers (`application/json-patch+json`, `application/merge-patch+json`),
config overlays, sync/diff tooling, the JS engine's devtools protocol.

Non-goals: Kubernetes strategic merge patch; JSON Patch extensions
(negative indices, `EnsurePathExistsOnAdd`, `_get`, `str_ins`); applying
patches to Go structs by reflection (decode, patch, re-decode instead);
streaming application; JSON Patch for YAML/CBOR documents (callers
convert); minimal-edit array diff (see §7).

## 2. Standards followed

| Section | Rule | Where |
|---|---|---|
| RFC 6902 §3 | Patch is a JSON array of operation objects | `DecodePatch` |
| §4 | `op`/`path` required; unknown members ignored; unknown `op` is an error | `DecodePatch`, `ErrInvalidPatch` |
| §4.1 | add: replace existing member; array insert at index, `-` appends; index > len is an error; parent must exist | `Apply` |
| §4.2–4.3 | remove/replace: target must exist | `Apply` |
| §4.4 | move: `from` must exist; `from` must not be a proper prefix of `path` | `Apply`, `Validate` |
| §4.5 | copy: deep copy of `from` | `Apply` (counts toward `MaxNodes`/`MaxWork`) |
| §4.6 | test: equality rules for strings, numbers, arrays, objects, literals | `Equal` |
| §5 | Error handling: stop and leave the document unchanged | atomic `Apply` |
| App. A | Examples A.1–A.16 | `spec_tests.json` |
| RFC 7396 §2 | MergePatch algorithm | `MergePatch` |
| §3 | Example | conformance table |
| App. A | 15 example test cases | conformance table |
| RFC 8259 §4, §8.1 | Duplicate names undefined; UTF-8 required | `ErrDuplicateKey`, `ErrInvalidJSON` |
| RFC 6901 | Pointer syntax and evaluation | `encoding/jsonpointer` |

## 3. API

```go
type Op string
const OpAdd, OpRemove, OpReplace, OpMove, OpCopy, OpTest Op = ...

type Operation struct {
    Op    Op
    Path  jsonpointer.Pointer
    From  jsonpointer.Pointer // move, copy
    Value any                 // add, replace, test; nil = null
}
type Patch []Operation

type Options struct {
    MaxOperations, MaxDepth, MaxNodes, MaxInputSize int
    MaxWork            int64
    AllowDuplicateKeys bool
    UseNumber          bool
}
const DefaultMaxOperations = 10000, DefaultMaxDepth = 1000,
      DefaultMaxNodes = 1<<22, DefaultMaxInputSize = 32<<20, DefaultMaxWork = 1<<26

func DecodePatch(data []byte, opt *Options) (Patch, error)
func (Patch) MarshalJSON() ([]byte, error)
func (*Patch) UnmarshalJSON([]byte) error
func (Patch) Validate(opt *Options) error
func (Patch) Apply(doc any, opt *Options) (any, error)
func (Patch) ApplyJSON(doc []byte, opt *Options) ([]byte, error)
func ApplyJSON(doc, patch []byte, opt *Options) ([]byte, error)
func Equal(a, b any, opt *Options) (bool, error)

func MergePatch(doc, patch any, opt *Options) (any, error)
func MergePatchJSON(doc, patch []byte, opt *Options) ([]byte, error)
func CreateMergePatch(src, dst any, opt *Options) (any, error)
func CreateMergePatchJSON(src, dst []byte, opt *Options) ([]byte, error)

// optional (§7)
func Diff(src, dst any, opt *Options) (Patch, error)
func DiffJSON(src, dst []byte, opt *Options) ([]byte, error)
```

Rationale:

- **`Patch` is a plain slice of a plain struct.** Patches are built in Go
  as often as decoded (server-side diffs, tests); a slice is easy to build,
  append and range. `Path`/`From` are typed pointers so a malformed pointer
  cannot reach `Apply` from Go, and decoding validates once.
- **Two forms, tree and text.** `Apply(any)` for callers who already hold a
  decoded tree; `ApplyJSON([]byte)` for the HTTP case, where we control
  decoding and can keep number text, member order and reject duplicates.
  `ApplyJSON` (the function) is the one-liner for most callers. The text
  forms use an internal ordered tree (map for lookup plus a key slice);
  it never leaks.
- **One `Options` struct, `*Options` with nil = defaults** (API.md), shared
  by patch, merge and diff, because the limits are the same concern. Field
  names follow the repo's `Max…`/`DefaultMax…` pattern (`auth/jose`,
  `image/webp`) and cbor's `AllowDuplicateKeys`.
- **`Equal` exported**: it is the §4.6 rule `test` uses, and callers need it
  to compare documents the same way (encoding/json trees have no correct
  `reflect.DeepEqual`: `1` vs `1.0` as `json.Number`).
- **`Validate`** lets an HTTP handler reject a malformed Go-built patch
  before reading the document.
- **Go values in `Operation.Value`** that are not tree types (an `int`, a
  struct) are converted with `encoding/json` at apply time so
  `Value: 1` works in Go literals. Documents are not converted: a struct
  document is `ErrUnsupportedType`. (Open question 3.)
- **Names**: `MergePatch`/`CreateMergePatch` match evanphx/json-patch, the
  name most Go users know; `DecodePatch` likewise.

## 4. Semantics decided here

- **Atomicity (§5).** `Apply` never mutates `doc`. Implementation:
  copy-on-write per call: a container is copied the first time an
  operation writes into it, and the set of containers owned by this call
  is tracked so each is copied once; at the end, any container still
  shared with `doc` is copied so the result is fully independent. Cost is
  O(document) per call, counted in `MaxWork`. On error the partial result
  is dropped and `nil` returned.
- **Whole-document operations.** `replace`, `test`, `copy` (as source)
  and `add` with `path: ""` work (json-patch-tests' disabled "toplevel
  scalar" and "whole document" cases are enabled for us). `remove` with
  `path: ""` and `move` with `from: ""` are `ErrInvalidPatch`: the result
  would be no document (`from: ""` is also a prefix of every path).
  (Open question 2.)
- **`move` to itself** is a no-op; `from` a proper prefix of `path` is
  `ErrInvalidPatch`, detected in `Validate` without a document.
- **Indices** use `jsonpointer.ParseIndex`: no leading zeros, signs or
  exponents; `-` only for add (append) and as a `move`/`copy` target.
  `-` in `from`, `remove`, `replace` or `test` is `jsonpointer.ErrNotFound`.
- **Number equality (§4.6).** Each number is reduced to (sign, significant
  digits without leading/trailing zeros, decimal exponent as a big
  integer only when it overflows int64). Two numbers are equal iff the
  triples match; zero has one form, so `-0 == 0`. `json.Number` uses its
  text exactly; `float64` is expanded to its exact decimal value (at most
  767 significant digits), so `json.Number("0.1") != 0.1` — this is the
  only exact rule and it is what the test op sees for mixed trees.
  Exponents are never expanded, so `1e999999999` is cheap. Non-finite
  floats and invalid `json.Number` text are `ErrUnsupportedType`.
  (Open question 4.)
- **Big numbers.** Text forms keep number literals byte for byte
  (`json.Number` internally); tree forms keep whatever the caller decoded.
  `DecodePatch` uses `float64` unless `UseNumber`, matching
  `encoding/json`'s default so values mix with the caller's tree; the
  `ApplyJSON` function forces `UseNumber`.
- **Duplicate member names.** Rejected by default in every JSON text input
  (documents, patches, merge patches) with `ErrDuplicateKey` (wraps
  `ErrInvalidJSON`). This makes json-patch-tests' disabled "duplicate ops"
  and A.13 cases pass as errors. `AllowDuplicateKeys`: last value wins at
  the first position (what a JS `JSON.parse` does).
- **Invalid UTF-8** in text input is `ErrInvalidJSON` (encoding/json would
  silently substitute U+FFFD).
- **Member order** of text forms is preserved; added members go last;
  merge-patch-added members go last in patch order. Output is compact,
  `SetEscapeHTML(false)`.
- **Merge patch** follows RFC 7396 §2 literally: non-object patch replaces
  the target; object patch onto a non-object target starts from `{}`;
  `null` members delete. `CreateMergePatch` fails with
  `ErrNotRepresentable` when `dst` has a null member that the patch would
  need to set (it would delete instead) rather than return a lossy patch.

## 5. Error model

| Error | When |
|---|---|
| `ErrInvalidPatch` | malformed patch or operation, unknown op, bad pointer syntax, move into own child, remove/move of root |
| `ErrTestFailed` | test value not `Equal` |
| `ErrInvalidJSON` | text input not one valid JSON value, invalid UTF-8; wraps `*json.SyntaxError` when present |
| `ErrDuplicateKey` | repeated member name (wraps `ErrInvalidJSON`) |
| `ErrTooLarge` / `*LimitError{Limit, Max}` | over an `Options` limit |
| `ErrNotRepresentable` | `CreateMergePatch` cannot express `dst` |
| `*OperationError{Index, Op, Path, Err}` | wraps any of the above or a `*jsonpointer.EvalError` for the failing operation |
| `jsonpointer.ErrNotFound`, `ErrInvalidIndex`, `ErrNotContainer`, `ErrUnsupportedType` | reached through `*jsonpointer.EvalError` |

Messages start with `jsonpatch:`; everything wraps with `%w`.
jsonpointer's sentinels are not re-exported (one value, one name).

## 6. Limits (untrusted input)

`encoding/yaml` and `encoding/toml` use a fixed internal depth of 1000 with
no options; `auth/jose`, `image/webp` and `doc/pdf` export `DefaultMax…`
constants with zero-means-default option fields and a whole-call work
budget. This package does both: the same depth default, exported and
overridable.

| Limit | Default | Covers |
|---|---|---|
| `MaxInputSize` | 32 MiB | each JSON text input |
| `MaxOperations` | 10000 | decoded patch length; `Apply` and `Diff` output |
| `MaxDepth` | 1000 | every document, value, result (also catches cyclic Go trees) |
| `MaxNodes` | 4 Mi | every document, value, result; **copy doubling** (`copy "" -> /a` repeated) hits this |
| `MaxWork` | 64 Mi units | per call: copy-on-write copies, deep copies, test comparisons, array element shifts (insert/remove at the front of a large array is O(n) each), diff visits |

Zero means the default; there is no "unlimited" value (set a large
number). Tightening a default is not a breaking change (API.md). Nothing
recurses without a depth check; equality and copy are recursive with the
depth bound; decoding uses an iterative tokenizer.

## 7. Diff (optional; the reviewer may defer it)

`Diff(src, dst)` emits add/remove/replace only. Objects: per member, sorted
names (tree form) or dst order then removed src members (text form).
Arrays: strip common prefix and suffix (by `Equal`), recurse into
positions both still have, then remove the extra tail from the back or add
the new tail; correct, linear, not minimal. No LCS (quadratic) and no
move/copy detection (both possible later behind `Options` fields, add-only;
wI2L/jsondiff shows the option set). Guarantee, checked by fuzzing:
`Equal(Apply(src, Diff(src, dst)), dst)`.

## 8. Concurrency

All functions are stateless and safe for concurrent use. `Apply`,
`MergePatch`, `Equal` and `Diff` only read their inputs; concurrent calls
on shared documents and patches are safe while nobody writes them.
Options are read once per call.

## 9. Conformance plan

- **json-patch-tests** — https://github.com/json-patch/json-patch-tests,
  commit `2a928f9044aad35c74e2788d498bcf2c6b91adea`; `tests.json` (95
  records, 31 errors, 3 disabled) and `spec_tests.json` (17 records, the
  RFC 6902 appendix A examples, 5 errors, 1 disabled). Licence:
  **Apache-2.0** ("Copyright 2014 The Authors", stated in its README; the
  repository has no LICENSE file). Vendored as
  `testdata/json-patch-tests/{tests.json,spec_tests.json,README.md}` plus
  `testdata/json-patch-tests.LICENSE` (the Apache-2.0 text and the
  copyright line) and a `SOURCE` line with URL and commit, like
  `encoding/yaml/testdata/yaml-test-suite.LICENSE`. Apache-2.0 test data in
  testdata is compatible with the repo; we keep the README for attribution.
- The runner reads the files raw with our own decoder (Options:
  `AllowDuplicateKeys` false), so duplicate-member patches are visible.
  Each record runs through `Apply` (doc decoded with and without
  `UseNumber`) and `ApplyJSON`; expected results compare with `Equal`;
  `error` records must fail. The four disabled records are run too, with
  the outcomes in §4 (two succeed, two fail with `ErrDuplicateKey`). A
  table in `suite_test.go` maps each error record's comment to the
  sentinel we expect (`ErrNotFound`, `ErrInvalidIndex`, `ErrInvalidPatch`,
  `ErrTestFailed`, …) so a wrong error class fails.
- Atomicity is asserted on every record: the input tree is deep-compared
  with a snapshot after each call, success or failure.
- **RFC 7396** §3 example and all 15 Appendix A cases, transcribed as a Go
  table with citation; each also round-trips through `CreateMergePatch`
  where representable. All 15 are: case 13 (`{"e":null}` + `{"a":1}`)
  keeps a null member, but it is unchanged, so the created patch is
  `{"a":1}`. Extra cases check `ErrNotRepresentable` (a null member added
  or changed in `dst`).
- **RFC 6901 §5** lives in jsonpointer's tests.
- **Gated oracle** (`RADLIB_JSONPATCH_ORACLE=python3`): 50,000 mutated suite
  records applied by Python `jsonpatch` 1.33 (BSD-3) with the same
  accept/reject decision and results, except recorded differences in
  `diff_test.go` (Python treats `true == 1` in test, accepts duplicate
  keys, and compares `1e400` as `inf`). Not run by default.

## 10. Fuzz plan

- `FuzzDecodePatch(data)`: no panic; success implies
  `DecodePatch(MarshalJSON())` equals the patch (via `Equal` on values) and
  `Validate` agrees with what `Apply` reports for structure errors.
- `FuzzApply(doc, patch)` with small limits (`MaxNodes` 4096, `MaxWork`
  1e5): no panic or hang; input unchanged after the call (atomicity);
  `Apply` (both number modes) and `ApplyJSON` agree on success/failure and
  on the result; results respect `MaxDepth`/`MaxNodes`; appending a `test`
  of every changed path with its result value to a successful patch still
  succeeds.
- `FuzzMergePatch(doc, patch)`: no panic; idempotence
  `MergePatch(MergePatch(d, p), p) == MergePatch(d, p)`; tree and text
  forms agree; `CreateMergePatch(d, r)` either returns
  `ErrNotRepresentable` or a patch that reproduces `r`.
- `FuzzEqual(a, b string)` on number literals: agrees with a `big.Rat`
  oracle when exponents are small; reflexive and symmetric.
- `FuzzDiff(src, dst)`: `Equal(Apply(src, Diff(src, dst)), dst)`.
- Seeds: every suite doc/patch, the RFC examples, copy-doubling and
  deep-nesting bombs.

## 11. Comparison with other Go packages (API ideas only; no code copied)

- **evanphx/json-patch v5** — `DecodePatch`, `Patch.Apply([]byte)`,
  `MergePatch`, `CreateMergePatch`, `Equal`. Operates on bytes with its own
  lazy node type; options for negative indices, `EnsurePathExistsOnAdd`,
  `AccumulatedCopySizeLimit`. We take its names and the copy-size idea
  (generalized into `MaxNodes`/`MaxWork`), drop the non-RFC switches, add
  typed errors, a tree form and strict duplicate handling.
- **wI2L/jsondiff** — diff with options (factorize to move/copy, invertible
  `test` ops, rationalize). Model for future `Diff` options.
- **mattbaird/jsonpatch, gomodules.xyz/jsonpatch/v2** — `CreatePatch(a, b)`
  returning `[]Operation`; we keep the plain-struct operation.
- **go-openapi/jsonpointer + k8s strategic merge** — out of scope.
- **Python jsonpatch** — reference implementation for the gated oracle.

## 12. Open questions for the reviewer / Library Manager

1. Result independence costs a full copy per `Apply`. Add
   `Options.ShareUnchanged` (result may share untouched subtrees with
   `doc`, O(changes) per call)? Proposed: later, add-only.
2. `remove ""`: error (proposed) or result `null`? RFC 6902 is silent;
   evanphx errors, some JS libraries return `undefined`.
3. Convert non-tree Go values in `Operation.Value` via encoding/json
   (proposed), or reject with `ErrUnsupportedType` and keep the package
   reflection-free?
4. Mixed `float64`/`json.Number` equality uses the float's exact value, so
   `json.Number("0.1") != 0.1`. Alternative: round the `json.Number` to
   float64 first (what a JS implementation sees). Proposed: exact.
5. Ship `Diff` in the first implementation or defer? Proposed: ship the
   simple linear form.
6. Text forms preserve member order. Is the internal ordered tree worth
   exporting later (an `Object` type), or should it stay internal?
   Proposed: internal.
7. Should `ErrDuplicateKey` also be detected in `Apply` trees decoded by
   callers? Impossible after the fact; proposed: document only (done).

## Pick-up notes (paused 2026-12-09 5:30 AM CST)

Josh paused large feature work, sketch/* toolkit packages included (Library Manager, 2026-12-09). Stage: API sketch only; nothing implemented. Not yet sent to the Library Manager for approval.

**Done.** First sketch (c422be9). Review verdict: revise and re-review. The builder had started the revision (jsonpointer/pointer.go partly rewritten, uncommitted); that work in progress is committed as is. It builds and vets; jsonpatch files and DESIGN.md are not yet revised.

**Next (review findings still to apply or finish).**
- Shared JSON convention with encoding/jsonc: `opt *Options` nil/zero/negative = default; `MaxSize int64` (default 8 MiB here, to fit DefaultMaxNodes); `DefaultMaxDepth = 1000`; `ErrTooLarge` + `*LimitError{Limit, Max}`; `*SyntaxError{Offset int64, Line, Column, Msg, Err}`; scanner in encoding/internal/jsonscan (owned by sketch/jsonc).
- [must] CreateMergePatch must return ErrNotRepresentable for null members it cannot express; MergePatch godoc quotes RFC 7396 §2; move = remove then add; DecodePatch runs Validate; type checks only for members an op defines (§4); mixed float64/json.Number compared after rounding to float64; index too large for int is ErrNotFound everywhere.
- [should] compare names after unescaping; deep-copy once then mutate, running node count; no encoding/json conversion of Go values (numeric kinds only); vendoring: full Apache-2.0 text plus bruth/jsonpatch-js BSD notice.
- Documentation gate: when not to use (Patch vs Merge Patch, jsonc for format-preserving edits), missing godoc items, Example outputs, README Testing row text.

**Open questions (decided).** ShareUnchanged later; remove "" is an error; ship linear Diff; ordered tree internal.
