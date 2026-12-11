# encoding/jsonpatch design (API sketch, revision 2, 2026-12-09)

Status: Sketch approved by review; waiting for Library Manager approval.
`patch.go`, `merge.go` and `diff.go` hold the documented API; bodies
return `errUnimplemented`. `doc.go` is the planned package doc in full.
Pointers come from `encoding/jsonpointer` (same branch, own DESIGN.md).
The JSON scanner comes from `encoding/internal/jsonscan`, owned by the
`sketch/jsonc` branch; this package only depends on it.

## 1. Purpose and scope

Apply and create JSON Patch (RFC 6902) and JSON Merge Patch (RFC 7396)
documents, on JSON text and on decoded `any` trees, and compare JSON
values by RFC 6902 §4.6 (`Equal`). Users: HTTP `PATCH` handlers, config
overlays, sync/diff tooling.

When not to use it (stated in doc.go, with Patch-vs-Merge-Patch
guidance): format-preserving edits of files people maintain
(`encoding/jsonc`); Go structs (`encoding/json`; no reflection here);
reading one value (`encoding/jsonpointer`); Kubernetes strategic merge
patch and non-RFC JSON Patch extensions (negative indices,
`EnsurePathExistsOnAdd`), which are errors.

## 2. Standards followed

| Section | Rule | Where |
|---|---|---|
| RFC 6902 §3 | Patch is a JSON array of operation objects | `DecodePatch` |
| §4 | exactly one `op` and one `path` (enforced even with `AllowDuplicateKeys`); members not defined for the op MUST be ignored (no type checks on them); unknown `op` is an error | `DecodePatch`, `ErrInvalidPatch` |
| §4.1 | add: replace existing member; array insert, `-` appends; index > len is an error; parent must exist | `Apply` |
| §4.2–4.3 | remove/replace: target must exist | `Apply` |
| §4.4 | move = remove at `from` then add at `path` (path evaluated after removal); `from` must exist; `from` not a proper prefix of `path` | `Apply`, `Validate` |
| §4.5 | copy: deep copy of `from` added at `path` | `Apply` |
| §4.6 | test equality rules | `Equal` |
| §5 | stop at the first error, document unchanged | atomic `Apply` |
| App. A | A.1–A.16 | `spec_tests.json` |
| RFC 7396 §2 | MergePatch pseudocode (quoted in godoc) | `MergePatch` |
| §3, App. A | example and 15 test cases | conformance table |
| RFC 8259 §4, §8.1 | duplicate names undefined; UTF-8 | `ErrDuplicateKey`, `*SyntaxError` |

## 3. API

```go
type Op string
const OpAdd, OpRemove, OpReplace, OpMove, OpCopy, OpTest Op = "add", ...

type Operation struct {
    Op    Op
    Path  jsonpointer.Pointer
    From  jsonpointer.Pointer // move, copy
    Value any                 // add, replace, test; nil = null
}
type Patch []Operation

type Options struct {
    MaxOperations      int   // operations
    MaxDepth           int   // nesting levels
    MaxNodes           int   // values per document/value/result (running count)
    MaxSize            int64 // bytes per JSON text input
    MaxWork            int64 // work units per call
    AllowDuplicateKeys bool
    UseNumber          bool  // DecodePatch only
}
const DefaultMaxOperations = 10000, DefaultMaxDepth = 1000,
      DefaultMaxNodes = 1<<22, DefaultMaxSize = 8<<20, DefaultMaxWork = 1<<26

type SyntaxError    struct { Offset int64; Line, Column int; Msg string; Err error }
type LimitError     struct { Limit string; Max int64 } // wraps ErrTooLarge
type OperationError struct { Index int; Op Op; Path string; Err error }
var ErrInvalidPatch, ErrTestFailed, ErrDuplicateKey, ErrTooLarge, ErrNotRepresentable error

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

func Diff(src, dst any, opt *Options) (Patch, error)       // linear, ships (decided)
func DiffJSON(src, dst []byte, opt *Options) ([]byte, error)
```

Rationale:

- **`Patch` is a plain slice of a plain struct**, easy to build in Go.
  Typed `Path`/`From` keep malformed pointers out of `Apply`.
- **Two forms.** Text forms keep number text and member order and see
  duplicates; tree forms serve callers that already decoded. The text
  forms use an internal ordered tree (map plus key slice) that never
  leaks (decided: stays internal).
- **Shared JSON convention** (with `encoding/jsonc` and
  `encoding/jsonpointer`): `opt *Options` last (no stdlib counterpart to
  mirror; jsonc keeps `json.Unmarshal`'s shape with methods on `*Options`
  instead), nil/zero/negative field = default with no "unlimited" value,
  `MaxSize int64`, `DefaultMaxDepth = 1000`, `ErrTooLarge` plus
  `*LimitError{Limit, Max}` with units documented per limit, and
  `*SyntaxError{Offset int64, Line, Column, Msg, Err}` whose `Err` is
  `ErrDuplicateKey`, a `*LimitError`, or nil.
- **`ErrDuplicateKey` shared.** Planned as
  `var ErrDuplicateKey = jsonscan.ErrDuplicateName`, the same value as
  jsonc's and jsonpointer's, so `errors.Is` works across packages. The
  sketch keeps a local `errors.New` because jsonscan is not on this branch
  yet; the godoc already states the shared identity. Its message is
  exactly `"json: duplicate object member"`: a deliberate exception to
  API.md's package-name prefix rule, because one value is shared by
  jsonc, jsonpatch and jsonpointer.
- **`LimitError` text** matches jsonc's form:
  `jsonpatch: too large: over MaxNodes (4194304 values)`, the unit named
  per limit.
- **`Equal` exported**: the §4.6 rule, which `reflect.DeepEqual` gets
  wrong for `json.Number`.
- **`Validate`** runs inside `DecodePatch` and `Apply` and is exported for
  Go-built patches.
- **Go values in trees**: a type switch accepts the encoding/json types
  plus Go integer kinds and `float32` as numbers; anything else is
  `jsonpointer.ErrUnsupportedType`. No encoding/json conversion (decided),
  which also removed the ErrInvalidPatch-vs-ErrUnsupportedType conflict.
- **Names** `DecodePatch`, `MergePatch`, `CreateMergePatch` match
  evanphx/json-patch, the API Go users know.

## 4. Semantics decided here

- **Atomicity.** `Apply` validates the patch, then deep-copies `doc` once
  (checking depth, which also catches Go cycles, nodes and work), then
  mutates the copy in place; on error the copy is dropped and `nil`
  returned. `MaxNodes` is a running count as the result grows (copy
  doubling stops there). The result shares nothing with inputs. Empty or
  nil patch: a copy of `doc`. `Options.ShareUnchanged` (O(changes)
  instead of O(doc)) may come later, add-only (decided).
- **Whole document.** `add`/`replace` with path `""` replace the document;
  `test ""` and `copy` from `""` work. `remove ""` and `move` from `""`
  are `ErrInvalidPatch` (decided: the result would be no document; `""` is
  also a prefix of every path).
- **move** is remove then add, path evaluated after the removal:
  `/a/0 → /a/2` on `[x,y,z]` gives `[y,z,x]`; `/a/0 → /a/3` fails with
  `ErrNotFound`. Moving to itself requires `from` to exist and changes
  nothing. `from` a proper prefix of `path` is `ErrInvalidPatch`, caught
  by `Validate` (so by `DecodePatch`) without a document.
- **Indices** via `jsonpointer.ParseIndex`: malformed → `ErrInvalidIndex`;
  index > len for add, ≥ len otherwise, or too big for `int` →
  `jsonpointer.ErrNotFound`; `-` appends for add (and as move/copy target)
  and is `ErrNotFound` elsewhere.
- **§4 member rules.** Only members the op defines are type-checked
  (`{"op":"add","from":5,"path":"/a","value":1}` is valid); a second
  `op` or `path` is `ErrInvalidPatch` even with `AllowDuplicateKeys`
  (§4: "exactly one").
- **Number equality.** `json.Number`/`json.Number` (and integer kinds):
  exact decimal compare on (sign, significant digits, exponent), exponents
  never expanded, `-0 == 0`. A `float32` becomes its shortest 32-bit
  decimal (`strconv.FormatFloat(f, 'g', -1, 32)`) and is compared as a
  `json.Number`, matching what `ApplyJSON` writes. If either side is
  `float64`, the other is rounded to nearest `float64`
  (`strconv.ParseFloat`; overflow gives ±Inf, equal to no finite float)
  and compared as floats (decided).
  Mixed rounding makes `Equal` non-transitive across forms
  (`json.Number` 9007199254740993 = `float64` 9007199254740992 =
  `json.Number` 9007199254740992, yet the two `json.Number`s differ);
  documented in the godoc. Non-finite floats and invalid `json.Number`
  text are
  `ErrUnsupportedType`.
- **Big numbers.** Text forms keep literals byte for byte. `DecodePatch`
  without `UseNumber` uses `float64` (encoding/json's default) and rejects
  a value that overflows it (`1e400`) with `ErrInvalidPatch`; the
  `ApplyJSON` function forces `UseNumber`.
- **Output formatting** (text forms): compact; strings re-escaped without
  HTML escaping; numbers from the input verbatim; patch values:
  `json.Number` verbatim, integers decimal, floats as encoding/json formats
  them (shortest round-trip text, exponent below 1e-6 or from 1e21).
- **Duplicate names** compared after unescaping (`"a"` = `"a"`), lone
  surrogates decode to U+FFFD as in encoding/json; rejected by default,
  last wins with `AllowDuplicateKeys`. Duplicates in caller-decoded trees
  cannot be seen; documented only (decided).
- **Member order.** Text forms keep input order; added members go last.
  `CreateMergePatchJSON` and `DiffJSON` both emit changed/added members in
  dst order, then removed members in src order.
- **Patch.UnmarshalJSON(null)** is a no-op (encoding/json convention);
  `DecodePatch("null")` is `ErrInvalidPatch`.
- **Merge patch** follows the RFC 7396 §2 pseudocode, quoted in the godoc.
  `CreateMergePatch` returns `ErrNotRepresentable` for any null in `dst`
  reached through objects only, unless `src` has a null at the same path
  with every ancestor an object (src `1`, dst `{"a":null}`; src
  `{"a":1}`, dst `{"a":{"b":null}}` both fail). A null root in `dst` is
  fine (patch `null`).

## 5. Error model

| Error | When |
|---|---|
| `*SyntaxError` | JSON text not one valid value, invalid UTF-8; `Err` = `ErrDuplicateKey` or `*LimitError` (MaxSize with `Offset` = MaxSize, MaxDepth, MaxNodes) |
| `*LimitError{Limit, Max}` → `ErrTooLarge` | over a limit; units: operations, levels, values, bytes, work units |
| `*OperationError{Index, Op, Path, Err}` | decode/validate/apply failure of operation `Index` (array position at decode time) |
| `ErrInvalidPatch` | malformed patch or operation (list in godoc) |
| `ErrTestFailed` | test value not `Equal` |
| `ErrNotRepresentable` | `CreateMergePatch` cannot express `dst` |
| `*jsonpointer.EvalError` | `ErrNotFound`, `ErrInvalidIndex`, `ErrNotContainer`, `ErrUnsupportedType` on a path |
| `jsonpointer.ErrUnsupportedType` | unsupported Go value not on a path |

Bare (unwrapped by `OperationError`): `*SyntaxError`, a not-an-array
`ErrInvalidPatch`, and `*LimitError` for the patch length or input
document.

## 6. Limits (untrusted input)

| Limit | Default | Unit | Covers |
|---|---|---|---|
| `MaxSize` | 8 MiB | bytes | each JSON text input |
| `MaxOperations` | 10000 | operations | decoded, validated, applied, produced by Diff |
| `MaxDepth` | 1000 | levels | every document, value, result; catches Go cycles |
| `MaxNodes` | 4 Mi | values | every document, value, result; running count |
| `MaxWork` | 64 Mi | units | per call: values copied or compared, array elements shifted, values visited by Diff/CreateMergePatch |

The defaults agree: 8 MiB of `[0,0,...]` is 4 Mi values. This follows
`encoding/yaml`/`encoding/toml` (depth 1000) and `auth/jose`, `image/webp`,
`doc/pdf` (exported `DefaultMax…` with zero meaning default, whole-call
work budget). Recursion (copy, equality, merge) is depth-bounded; scanning
is iterative. Tightening a default is not a breaking change.

## 7. Diff (ships, linear form)

Add/remove/replace only. Objects member by member (sorted names in tree
form; dst then removed-src order in text form). Arrays: strip common
prefix and suffix by `Equal`, recurse into shared positions, then remove
surplus from the back or add at the end. Linear, correct, not minimal. No
LCS, no move/copy detection (possible later as Options fields). Fuzz
oracle: `Equal(Apply(src, Diff(src, dst)), dst)`.

## 8. Concurrency and ownership

All functions are stateless and safe for concurrent use; they only read
their inputs. Results share no maps or slices with inputs (tree forms)
and do not alias input bytes (text forms). Options are read once per call.

## 9. Conformance plan

- **json-patch-tests**, https://github.com/json-patch/json-patch-tests at
  commit `2a928f9044aad35c74e2788d498bcf2c6b91adea`: `tests.json` (95
  records, 31 errors, 3 disabled) and `spec_tests.json` (17 records =
  RFC 6902 appendix A, 5 errors, 1 disabled). Licence Apache-2.0,
  "Copyright 2014 The Authors", stated in the README (no LICENSE file
  upstream); the seed tests came from bruth/jsonpatch-js (BSD-2-Clause,
  "Copyright (c) 2011-2014 Byron Ruth").
- **Vendored in this revision**, unmodified:
  `testdata/json-patch-tests/{tests.json,spec_tests.json,README.md}`, a
  `SOURCE` file (URL, commit, date), and
  `testdata/json-patch-tests.LICENSE` (copyright line, the full Apache-2.0
  text from apache.org, and the jsonpatch-js BSD notice).
- **Runner** (`suite_test.go`): reads the files with our own decoder
  (default Options), so duplicate-member patches are visible. Each record
  runs through `Apply` (doc decoded with and without `UseNumber`) and
  `ApplyJSON`. Records with `expected` compare with `Equal`; records with
  `error` must fail, and a table keyed by comment gives the expected
  sentinel (`ErrNotFound`, `ErrInvalidIndex`, `ErrInvalidPatch`,
  `ErrTestFailed`, `ErrDuplicateKey`) so a wrong error class fails;
  records with neither (such as "Whole document") must succeed. The four
  disabled records run too: "Toplevel scalar values OK?" and "Whole
  document" succeed, "duplicate ops" and A.13 fail with `ErrDuplicateKey`.
  Comment-only records are skipped. After every call the input tree is
  deep-compared with a snapshot (atomicity).
- **RFC 7396** §3 example and the 15 appendix A cases as a Go table, each
  also round-tripped through `CreateMergePatch`: all 15 are representable
  (case 13 keeps an unchanged null). Extra cases for `ErrNotRepresentable`:
  src `1` / dst `{"a":null}`, src `{"a":1}` / dst `{"a":null}`, src
  `{"a":1}` / dst `{"a":{"b":null}}`; and a passing one: src
  `{"a":{"b":null}}` / dst `{"a":{"b":null},"c":1}`.
- **Move cases**: `[x,y,z]` `/0→/2` = `[y,z,x]`, `/0→/3` fails, move to
  itself with a missing `from` fails.
- **Gated oracle** (`RADLIB_JSONPATCH_ORACLE=python3`): 50,000 mutated
  suite records through Python `jsonpatch` 1.33 (BSD-3), same
  accept/reject and results except recorded differences in
  `diff_test.go` (Python: `true == 1` in test, duplicate keys accepted,
  `1e400` as inf). Not run by default.

## 10. Fuzz plan

- `FuzzDecodePatch(data)`: no panic; success implies
  `DecodePatch(MarshalJSON())` equals the patch and `Validate` is nil.
- `FuzzApply(doc, patch)` with small limits (`MaxNodes` 4096, `MaxWork`
  1e5): no panic or hang; input unchanged (atomicity); `Apply` in both
  number modes and `ApplyJSON` agree; results within limits; appending a
  `test` of each changed path with its result value still succeeds.
- `FuzzMergePatch(doc, patch)`: idempotence `MergePatch(MergePatch(d, p),
  p) == MergePatch(d, p)`; tree and text forms agree;
  `CreateMergePatch(d, r)` is `ErrNotRepresentable` exactly when the null
  rule says so, else reproduces `r`.
- `FuzzEqual(a, b)` on number literals: agrees with a `big.Rat` oracle
  for small exponents (and with float64 rounding in mixed mode);
  reflexive, symmetric.
- `FuzzDiff(src, dst)`: `Equal(Apply(src, Diff(src, dst)), dst)`.
- Seeds: every suite record, the RFC examples, copy-doubling and
  deep-nesting bombs.

## 11. README Testing row (draft)

| `encoding/jsonpatch` | Every record of json-patch/json-patch-tests (`tests.json`, `spec_tests.json` = RFC 6902 appendix A), including the four upstream-disabled ones, through the tree and text forms with the expected error class, input unchanged after each call; RFC 7396 §3 and appendix A, each also re-created with `CreateMergePatch`; Python `jsonpatch` 1.33 agrees on 50,000 mutated records except the differences in `diff_test.go`; decode, apply, merge, equality and diff round trips fuzzed. |

## 12. Comparison with other Go packages (API ideas only; no code copied)

- **evanphx/json-patch v5**: `DecodePatch`, `Patch.Apply([]byte)`,
  `MergePatch`, `CreateMergePatch`, `Equal`; options for negative
  indices, `EnsurePathExistsOnAdd`, `AccumulatedCopySizeLimit`. We take
  the names and the copy-size idea (generalised into `MaxNodes`/`MaxWork`),
  drop the non-RFC switches, add typed errors, a tree form and strict
  duplicate handling.
- **wI2L/jsondiff**: diff options (move/copy factorising, invertible
  tests); model for future `Diff` options.
- **mattbaird/jsonpatch, gomodules.xyz/jsonpatch/v2**: `CreatePatch(a, b)`
  returning plain operation structs, as ours.
- **Python jsonpatch**: reference for the gated oracle.

## 13. Decisions (review of c422be9) and remaining questions

Decided: `ShareUnchanged` later; `remove ""` is an error; numeric Go kinds
only, no encoding/json conversion; mixed float64/json.Number rounds to
float64; linear `Diff` ships with its fuzz oracle; ordered tree internal;
duplicates in caller trees documented only.

Remaining for the reviewer: none blocking. The `ErrDuplicateKey` value
becomes `jsonscan.ErrDuplicateName` when `encoding/internal/jsonscan`
lands from the jsonc branch; if that slips, jsonpatch can implement first
with a local scanner behind the same internal API.
