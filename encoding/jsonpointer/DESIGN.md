# encoding/jsonpointer design (API sketch, 2026-12-09)

Status: sketch. `pointer.go` holds the documented API; bodies return
`errUnimplemented` or panic, except trivial accessors. The sibling package
`encoding/jsonpatch` (same branch) builds on it; its DESIGN.md holds the
shared decisions on numbers, duplicate keys and limits.

## 1. Purpose and scope

JSON Pointer, RFC 6901: parse, format, escape, URI fragment form, and
read-only evaluation against JSON documents. Users: `encoding/jsonpatch`,
JSON Schema `$ref` resolution, OpenAPI tooling, error locations in
validators, the JS engine's devtools.

Non-goals: mutation (set, insert, delete live in `encoding/jsonpatch`, which
has the atomicity rules); reflection over Go structs (go-openapi does this;
it ties pointers to `json` tag rules and is slow and surprising); Relative
JSON Pointer (draft-bhutton-relative-json-pointer, could be added later as
`ParseRelative`); JSONPath (RFC 9535, a different package if ever needed).

## 2. Standard followed

| RFC 6901 | Rule | Where |
|---|---|---|
| §3 | `"" / *("/" reference-token)`, `~0` `~1` escapes, decode `~1` before `~0` | `Parse`, `Escape`, `Unescape`, `String` |
| §4 | Evaluation; object member names compared code point by code point; array index `0 / %x31-39 *DIGIT`; `-` names the nonexistent element after the last; evaluating a nonexistent value is an error | `Get`, `GetJSON`, `ParseIndex` |
| §5 | JSON string examples | conformance table |
| §6 | URI fragment form, percent-encoding of UTF-8 | `ParseFragment`, `Fragment` |
| §7 | Error conditions are application-defined | sentinels below |
| §8 | Pointers must be valid Unicode | `Parse` rejects invalid UTF-8 |

## 3. API

```go
type Pointer struct{ /* tokens []string */ }   // zero value = "" (whole document); immutable

func New(tokens ...string) Pointer
func Parse(s string) (Pointer, error)
func MustParse(s string) Pointer
func ParseFragment(s string) (Pointer, error)  // "#/c%25d"
func Escape(token string) string
func Unescape(token string) (string, error)
func ParseIndex(token string) (int, error)      // strict RFC 6901 §4 index
func Get(doc any, pointer string) (any, error)  // Parse + Pointer.Get

func (Pointer) String() string
func (Pointer) Fragment() string
func (Pointer) Tokens() []string               // copy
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
func (Pointer) GetJSON(data []byte) ([]byte, error)
```

Rationale:

- **Struct, not `[]string`.** A named slice type would let callers alias and
  mutate tokens that a `Patch` holds; the struct keeps `Pointer` immutable
  and safe to share, and its zero value is the root pointer. `Equal`
  replaces `==`.
- **Tokens stored unescaped.** Every consumer wants the member name; the
  escaped form exists only in `String`/`Fragment`.
- **`Parse` does not check indices.** Whether `01` is an index depends on
  the document (it is a fine object member name), so index checks happen at
  evaluation (RFC 6901 §4).
- **`ParseIndex` exported** so other packages (`jsonpatch`, schema tools)
  share one strict index rule instead of `strconv.Atoi`, which accepts
  `+1`, `-0` and `01`.
- **`TextMarshaler`** so a `Pointer` is a JSON string field in
  `encoding/json` structs (and in `jsonpatch.Operation`'s encoding).

### Document representations (decision)

- `Get(any)` supports exactly the types `encoding/json` decodes into an
  `any`: `map[string]any`, `[]any`, `string`, `float64`, `json.Number`,
  `bool`, `nil`. Both `UseNumber` modes work because pointers never look at
  numbers. Anything else on the path (a `map[string]string`, a struct, a
  `json.RawMessage`, a NaN) is `ErrUnsupportedType`. No reflection: it would
  bring `json` tag semantics, embedded structs and unexported fields into a
  pointer package.
- `[]byte`/`json.RawMessage` documents: **supported, as a separate method
  `GetJSON`**, which returns the selected value's raw bytes aliasing the
  input. This is the cheap way to pull one value out of a large document
  and the only way to read a number without any decoding loss. It validates
  the whole input first (`json.Valid` plus UTF-8), then walks with a small
  scanner that skips non-path values. Because raw text can repeat a member
  name, an object on the path whose selected name occurs twice is
  `ErrDuplicateKey` (fail closed); the scanner must therefore read the rest
  of each object on the path, which stays linear.
- A `json.RawMessage` nested inside an `any` tree is not decoded (it is a
  `[]byte`, so `ErrUnsupportedType`). Decoding it would need number and
  duplicate policies that belong to the caller.

## 4. Error model

- `*SyntaxError{Offset, Msg}` for `Parse`, `ParseFragment`, `Unescape`:
  missing leading `/` (or `#`), `~` not followed by `0`/`1`, bad `%`
  escape, invalid UTF-8, a character not allowed in a fragment.
- `*EvalError{Pointer, Token, Err}` for `Get`/`GetJSON`; `Err` wraps one of
  the sentinels:

| Sentinel | Meaning |
|---|---|
| `ErrNotFound` | missing member; index ≥ len (including indices too big for `int`); `-` |
| `ErrInvalidIndex` | token on an array that is not a valid index (`01`, `-1`, `1e0`, `""`, `+1`) |
| `ErrNotContainer` | token applied to a scalar |
| `ErrUnsupportedType` | Go value outside the JSON tree types |
| `ErrInvalidJSON` | `GetJSON` input invalid |
| `ErrDuplicateKey` | `GetJSON`: object on the path repeats the selected name |

`ErrInvalidIndex` and `ErrNotContainer` deliberately do **not** wrap
`ErrNotFound`: json-patch-tests treats "bad number" as its own failure, and
callers asking "does this exist?" can test all three. (Open question 1.)

## 5. Limits

Parse is one pass; Get is one map or slice lookup per token; GetJSON is one
validation pass plus one scan. All are linear in their inputs, need no
recursion (Get is a loop; GetJSON's skip is iterative or bounded by
`encoding/json`'s 10000-level nesting limit applied by `json.Valid`), and
allocate at most the token list. So the package has no `Options` and no
`DefaultMax…` constants; callers bound input size. This matches
`encoding/yaml`/`encoding/toml`, which have fixed internal depth limits and
no options. A future `Options` would be add-only.

## 6. Concurrency

`Pointer` is immutable and safe for concurrent use; package functions keep
no state. `Get` reads `doc` only; concurrent `Get`s on one tree are safe
while nobody writes it.

## 7. Conformance plan

- RFC 6901 §5: all 12 JSON-string examples and all 12 fragment examples
  against the §5 document, as a Go table in `pointer_test.go` (transcribed
  with a citation; RFC code components are under the IETF Trust's Revised
  BSD licence, TLP §4.e).
- Round trips: `Parse(p.String())` and `ParseFragment(p.Fragment())` equal
  `p` for every table entry; `String` reproduces every valid input exactly
  (the escaping is canonical).
- Index cases from json-patch-tests (`01`, `00`, `-1`, `1e0`, past the end,
  `-`) are exercised through `encoding/jsonpatch`'s suite; the jsonpointer
  table repeats them for `Get` and `GetJSON` so the package tests stand
  alone.
- `Get` and `GetJSON` agree on every table entry (same error class, equal
  value).

## 8. Fuzz plan

- `FuzzParse(s string)`: no panic; on success `String()` equals `s` and
  `Parse(String())` is `Equal`; `ParseFragment(Fragment())` is `Equal`;
  on failure the error is a `*SyntaxError` with `0 <= Offset <= len(s)`.
- `FuzzParseFragment(s string)`: on success `Fragment()` reparses `Equal`.
- `FuzzGet(doc []byte, ptr string)`: decode `doc` with and without
  `UseNumber`; `Get` on both trees and `GetJSON` on the bytes give the same
  error class and JSON-equal values; `GetJSON`'s result is a subslice of the
  input. Seeds: RFC §5 document and pointers, json-patch-tests documents.

## 9. Comparison (API ideas only; no code copied)

- **go-openapi/jsonpointer**: struct pointer, `Get(document)` over structs
  by reflection, `Set`. We drop reflection and setters; keep the struct.
- **xeipuuv/gojsonpointer**: similar, string-in `NewJsonPointer`; unclear
  errors. We add typed errors with token positions.
- **evanphx/json-patch**: pointers are internal strings; lenient indices
  (negative with an option). We are strict per RFC.
- **dolmen-go/jsonptr**: `Get(doc, ptr)` plus a `Pointer []string` type
  with `Append`/`Pop`; mutable slice. We keep its handy `Get` function.
- **Python jsonpointer** (reference for the gated oracle in jsonpatch):
  `resolve_pointer`, strict `-` handling.

## 10. Open questions

1. Should `ErrInvalidIndex` and `ErrNotContainer` wrap `ErrNotFound` so a
   single `errors.Is` answers "absent"? Proposed: no (see §4).
2. `GetJSON` validates the whole input first. Alternative: validate only
   what is scanned (faster for large documents, but accepts broken JSON
   after the target). Proposed: whole input (fail closed).
3. Add `Has(doc any) bool`? Proposed: not now; `errors.Is` is enough.
4. Should `Fragment` leave non-ASCII as-is for IRIs? Proposed: no; always
   percent-encode, as RFC 6901 §6 shows.

## Pick-up notes (paused 2026-12-09 5:30 AM CST)

See encoding/jsonpatch/DESIGN.md "Pick-up notes": this package is on the same branch and its revision (pointer.go partly rewritten) is in progress.
