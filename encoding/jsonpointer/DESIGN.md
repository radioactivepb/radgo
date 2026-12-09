# encoding/jsonpointer design (API sketch, revision 2, 2026-12-09)

Status: Sketch approved by review; waiting for Library Manager approval.
`pointer.go` holds the documented API; bodies return `errUnimplemented`
or panic, except trivial accessors. `doc.go` is the planned package doc
in full. The sibling package `encoding/jsonpatch` (same branch) builds on
it.

## 1. Purpose and scope

JSON Pointer, RFC 6901: parse, format, escape, URI fragment form, and
read-only evaluation against decoded documents and JSON text. Users:
`encoding/jsonpatch`, `encoding/jsonc` phase-2 edit paths, JSON Schema
`$ref` resolution, OpenAPI tooling, error locations in validators.

When not to use it (stated in doc.go): mutation (use `encoding/jsonpatch`,
or `encoding/jsonc` for format-preserving edits); JSONPath (RFC 9535) and
Relative JSON Pointer (not implemented); Go structs (no reflection; decode
into `any` first, or marshal and use `GetJSON`).

## 2. Standard followed

| RFC 6901 | Rule | Where |
|---|---|---|
| §3 | Pointer is a Unicode string; `"" / *("/" reference-token)`; `~0` `~1` escapes, decode `~1` before `~0` | `Parse` (rejects invalid UTF-8), `Escape`, `Unescape`, `String` |
| §4 | Evaluation; member names compared code point by code point; index `0 / %x31-39 *DIGIT`; `-` names the nonexistent element after the last; a nonexistent value is an error | `Get`, `GetJSON`, `ParseIndex` |
| §5 | JSON string examples | conformance table |
| §6 | URI fragment form, percent-encoded UTF-8 | `ParseFragment`, `Fragment` |
| §7 | Error conditions are application-defined | sentinels below |

## 3. API

```go
type Pointer struct{ /* tokens []string */ } // zero value = "" (whole document); immutable

func New(tokens ...string) Pointer
func Parse(s string) (Pointer, error)
func MustParse(s string) Pointer
func ParseFragment(s string) (Pointer, error) // "#/c%25d"
func Escape(token string) string
func Unescape(token string) (string, error)
func ParseIndex(token string) (int, error)     // strict RFC 6901 §4 index
func Get(doc any, pointer string) (any, error) // Parse + Pointer.Get

func (Pointer) String() string
func (Pointer) Fragment() string
func (Pointer) Tokens() []string // copy
func (Pointer) Len() int
func (Pointer) Token(i int) string
func (Pointer) IsRoot() bool
func (Pointer) Parent() Pointer
func (Pointer) Last() string
func (Pointer) Append(tokens ...string) Pointer
func (Pointer) AppendIndex(i int) Pointer
func (Pointer) Equal(q Pointer) bool
func (Pointer) HasPrefix(q Pointer) bool
func (Pointer) MarshalText() ([]byte, error)
func (*Pointer) UnmarshalText(b []byte) error
func (Pointer) Get(doc any) (any, error)
func (Pointer) GetJSON(data []byte, opt *Options) ([]byte, error)

type Options struct {
    MaxSize            int64 // bytes; <= 0 means DefaultMaxSize (32 MiB)
    MaxDepth           int   // levels; <= 0 means DefaultMaxDepth (1000)
    AllowDuplicateKeys bool
}
const DefaultMaxSize = 32 << 20, DefaultMaxDepth = 1000

type SyntaxError struct { Offset int64; Line, Column int; Msg string; Err error }
type EvalError   struct { Pointer string; TokenIndex int; Err error }
type LimitError  struct { Limit string; Max int64 } // wraps ErrTooLarge
var ErrNotFound, ErrInvalidIndex, ErrNotContainer, ErrUnsupportedType,
    ErrDuplicateKey, ErrTooLarge error
```

Rationale:

- **Struct, not `[]string`.** Immutable and safe to share (a `Patch`
  holds pointers); zero value is the root. Not comparable and not a map
  key: `Equal` and `String()` (unique per pointer) replace them; the type
  doc says so.
- **Tokens stored unescaped**; the escaped form exists only in
  `String`/`Fragment`.
- **`Parse` does not check indices**: `01` is a fine member name, so index
  checks happen at evaluation (§4).
- **`ParseIndex` exported** so jsonpatch and other packages share one
  strict rule instead of `strconv.Atoi` (which accepts `+1`, `-0`, `01`).
- **`TextMarshaler`** so a `Pointer` is a JSON string field.
- **Options only on `GetJSON`.** It is the one function that reads
  untrusted bulk input. `Parse` and `Get` are linear in their inputs and
  allocate at most the token list, so they need no limits. Options follow
  the shared JSON convention: `opt *Options`, nil, zero or negative field
  = default, no "unlimited" value.

### Document representations (decision)

- `Get(any)`: the types `encoding/json` decodes into `any`
  (`map[string]any`, `[]any`, `string`, `float64`, `json.Number`, `bool`,
  `nil`), both `UseNumber` modes, plus Go integer kinds and `float32` as
  scalars (so Go-built trees work). A nil map or slice is an empty object
  or array. Anything else where a token must be applied
  (`map[string]string`, a struct, a nested `json.RawMessage`) is
  `ErrUnsupportedType`. No reflection.
- `[]byte` documents: **supported through `GetJSON`**, which returns the
  selected value's raw bytes aliasing the input: the cheap way to pull one
  value from a large document and the only lossless way to read a number.
  It validates the whole input (syntax, UTF-8, `MaxSize`, `MaxDepth`)
  before walking, so broken JSON after the target is still rejected. Names
  are compared after unescaping; lone surrogate escapes decode to U+FFFD as
  in `encoding/json`. An object on the path that repeats the selected name
  is `ErrDuplicateKey` unless `AllowDuplicateKeys` (then the last wins).
  Built on `encoding/internal/jsonscan` (owned by the jsonc branch).
  `ErrDuplicateKey` is planned as `jsonscan.ErrDuplicateName`, the same
  value as jsonc's and jsonpatch's, so `errors.Is` matches across the three
  packages; the sketch keeps a local value until jsonscan lands. Its
  message is exactly `"json: duplicate object member"`, a deliberate
  exception to API.md's package-name prefix rule because the value is
  shared by three packages. `LimitError` reads
  `jsonpointer: too large: over MaxDepth (1000 levels)`, matching jsonc.

## 4. Error model

| Error | When |
|---|---|
| `*SyntaxError{Offset, Line, Column, Msg, Err}` | malformed pointer (line 1, column = offset+1) or GetJSON text; `Err` is `ErrDuplicateKey`, a `*LimitError`, or nil |
| `*LimitError{Limit, Max}` wraps `ErrTooLarge` | `MaxSize` (bytes; `Offset` = MaxSize) or `MaxDepth` (levels) |
| `*EvalError{Pointer, TokenIndex, Err}` | evaluation failure, `Err` one of: |
| `ErrNotFound` | missing member; index ≥ len; well-formed index too big for `int` (also from `ParseIndex`); `-` |
| `ErrInvalidIndex` | token on an array that is not an index (`01`, `-1`, `+1`, `1e0`, `""`) |
| `ErrNotContainer` | token applied to a scalar |
| `ErrUnsupportedType` | Go value outside the accepted types (Get only) |

`ErrInvalidIndex` and `ErrNotContainer` do not wrap `ErrNotFound`
(decided): RFC 6901 §4 treats malformed indices as errors of their own,
and json-patch-tests distinguishes them.

## 5. Limits

`GetJSON`: `MaxSize` 32 MiB (higher than jsonpatch's 8 MiB because no tree
is built) and `MaxDepth` 1000 (the repository's JSON/YAML/TOML depth),
memory proportional to depth, time linear. `Parse` and `Get`: linear, no
recursion, no limits needed.

## 6. Concurrency, ownership

`Pointer` is immutable and safe for concurrent use; package functions keep
no state. `New` and `Parse` copy their inputs; `Tokens` returns a copy.
`Get` returns values aliasing `doc`; `GetJSON` returns a subslice of
`data`. Neither modifies its input.

## 7. Conformance plan

- RFC 6901 §5: all 12 JSON-string and 12 fragment examples against the §5
  document, as a Go table in `pointer_test.go` (transcribed with a
  citation; RFC code components are under the IETF Trust's Revised BSD
  licence, TLP §4.e).
- Round trips: `Parse(p.String())` and `ParseFragment(p.Fragment())` equal
  `p`; `String` reproduces every valid input exactly.
- Index cases from json-patch-tests (`01`, `00`, `-1`, `1e0`, past the end,
  `-`, a 30-digit index) repeated as a table for `Get` and `GetJSON`.
- `Get` and `GetJSON` agree on every table entry.

## 8. Fuzz plan

- `FuzzParse(s)`: no panic; success implies `String() == s` and
  `ParseFragment(Fragment())` is `Equal`; failure is a `*SyntaxError` with
  `0 <= Offset <= len(s)`.
- `FuzzParseFragment(s)`: success implies `Fragment()` reparses `Equal`.
- `FuzzGet(doc, ptr)`: decode with and without `UseNumber`; `Get` on both
  trees and `GetJSON` on the bytes give the same error class and
  JSON-equal values; `GetJSON`'s result is a subslice of the input. Seeds:
  RFC §5 document and pointers, json-patch-tests documents.

## 9. README Testing row (draft)

| `encoding/jsonpointer` | RFC 6901 §5 examples (JSON string and URI fragment forms) and the index cases of json-patch-tests; `Get` and `GetJSON` agree on every case; parse/format round trips and evaluation fuzzed. |

## 10. Comparison (API ideas only; no code copied)

- **go-openapi/jsonpointer**: struct pointer, reflection over structs,
  `Set`. We keep the struct, drop reflection and setters.
- **xeipuuv/gojsonpointer**: string-in constructor, untyped errors. We add
  typed errors with token positions.
- **dolmen-go/jsonptr**: handy `Get(doc, ptr)` function (kept) and a
  mutable `Pointer []string` (not kept).
- **evanphx/json-patch**: internal string pointers, optional negative
  indices. We are strict per RFC.

## 11. Decisions (formerly open questions)

1. `ErrInvalidIndex`/`ErrNotContainer` do not wrap `ErrNotFound`.
2. `GetJSON` validates the whole input first (fail closed).
3. No `Has` method; `errors.Is` is enough.
4. `Fragment` always percent-encodes non-ASCII (RFC 6901 §6).

No open questions remain for this package.
