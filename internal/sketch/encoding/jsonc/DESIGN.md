# encoding/jsonc design (API sketch, revision 4, 2026-12-09)

Status: sketch, revision 4: approved by re-review with changes, which
this revision applies (section 14). `doc.go`, `jsonc.go` and
`decoder.go` hold the documented API; every body returns a "not
implemented" error. `example_test.go` compiles and shows intended use (no
`// Output:` yet).

Documentation gate: `doc.go` is the planned package doc in full (purpose,
what JSONC is, when to use it and when not with the alternatives, a
standalone quick start, how it works, errors, limits, concurrency). Every
exported identifier's godoc states behaviour, errors, concurrency,
ownership/aliasing, zero values and units. Each example in
`example_test.go` carries its expected output in an "Intended output"
comment, to become `// Output:` when implemented.

## 1. Purpose

Read the JSON-with-comments files that tools write and people edit: VS Code
`settings.json`, `keybindings.json`, `launch.json`, `tsconfig.json`,
`jsconfig.json`, `devcontainer.json`, `.eslintrc.json`, Deno and Biome
config. Callers want their usual `encoding/json` structs and tags, plus
error messages that name a line and column of the file the user edited.

## 2. Scope and non-goals

In scope (phase 1, this sketch):

- `Standardize` / `StandardizeInPlace`: JSONC to plain JSON, **same
  length, same line breaks, same byte offsets** (comments, trailing commas
  and a BOM become spaces).
- Full validation before `encoding/json` sees anything (RFC 8259 grammar,
  UTF-8, unique keys, depth and size limits).
- `Unmarshal`, `Valid` and a streaming `Decoder` on top of `encoding/json`.
- `Strict` mode that accepts exactly RFC 8259 JSON (for the JSONTestSuite
  conformance run and for callers that want one entry point for both).
- `AllowEmpty` for empty or comment-only documents (default off).
- Errors with byte offset, line and column (columns in bytes).

Phase 2 (designed below, not stubbed): a syntax tree with offsets and a
format-preserving edit API (section 8).

Non-goals:

- Encoding. Writing JSONC is `json.MarshalIndent`; comments come only from
  the phase-2 edit API.
- A token-level streaming API (`json.Decoder.Token`). The Decoder buffers
  one top-level value at a time.
- JSON5 (section 7: a separate package later).
- Whitespace beyond RFC 8259's space, tab, LF and CR (node-jsonc-parser's
  scanner accepts the same set).

## 3. Standards followed

- RFC 8259 (= ECMA-404 2nd ed. grammar): section 2 (grammar, the four
  whitespace characters, top-level scalars allowed), 4 (objects; names
  SHOULD be unique), 6 (numbers), 7 (strings, escapes, control
  characters), 8.1 (UTF-8 required; parsers MAY ignore a BOM), 8.2 (lone
  surrogate escapes are grammatical; encoding/json turns them into
  U+FFFD, which we document rather than reject), 9 (parsers may limit
  size, depth, number range and string length).
- JSONC has no formal standard. The behavioural reference is
  microsoft/node-jsonc-parser (`scanner.ts`, `parser.ts`) as VS Code uses
  it: whitespace is space, tab, LF and CR; `//` comments end at LF or CR;
  `/* */` do not nest; an unterminated block comment is an error; one
  trailing comma per array or object. Deliberate differences are listed in
  section 9.

## 4. API

```go
const DefaultMaxSize = 32 << 20 // bytes
const DefaultMaxDepth = 1000 // levels

var ErrTooLarge, ErrDuplicateKey error

type LimitError struct { Limit string; Max int64 } // wraps ErrTooLarge

type Options struct {
    Strict                 bool  // RFC 8259 only: no comments, trailing commas, BOM
    DisallowTrailingCommas bool  // comments yes, trailing commas no
    AllowDuplicateKeys     bool  // zero: reject
    AllowEmpty             bool  // zero: empty/comment-only input is an error
    DisallowUnknownFields  bool  // as json.Decoder
    UseNumber              bool  // as json.Decoder
    MaxSize                int64 // zero/negative: DefaultMaxSize
    MaxDepth               int   // zero/negative: DefaultMaxDepth
}

// Package-level functions use the defaults.
func Standardize(src []byte) ([]byte, error)
func StandardizeInPlace(b []byte) error
func Valid(src []byte) bool
func Unmarshal(data []byte, v any) error

// The same, configured. Pointer receivers; a nil *Options means defaults.
func (o *Options) Standardize(src []byte) ([]byte, error)
func (o *Options) StandardizeInPlace(b []byte) error
func (o *Options) Valid(src []byte) bool
func (o *Options) Unmarshal(data []byte, v any) error

type Decoder struct{ /* unexported */ }
func NewDecoder(r io.Reader, opt *Options) *Decoder
func (d *Decoder) Decode(v any) error
func (d *Decoder) More() bool
func (d *Decoder) InputOffset() int64

type SyntaxError struct { Offset int64; Line, Column int; Msg string; Err error }
type DecodeError struct { Offset int64; Line, Column int; Err error }
```

Rationale:

- **Name `Standardize`.** tailscale/hujson's term, already familiar to Go
  users for exactly this operation; "Strip" suggests removing bytes, which
  is what we promise not to do.
- **Offset preservation.** It is what makes "Standardize, then
  encoding/json" honest: positions encoding/json reports are positions in
  the original file, and so is every position a caller computes over a
  `json.RawMessage`. LF and CR inside block comments are kept so line
  numbers computed on the output also match. Multi-byte characters inside
  comments become one space per byte.
- **`StandardizeInPlace`** (Q5, accepted): hujson's default form, free
  given offset preservation. Validation finishes before the first write,
  so on error the buffer is untouched.
- **Two-argument package functions plus `*Options` methods** (O3,
  decided). Repository consistency: encoding/yaml, toml, cbor and ini all
  have a two-argument `Unmarshal(data, v)`, so the package-level
  functions use the defaults and keep that shape. Configured calls are
  the same names as methods on `*Options`, as in cbor and ini, but with
  **pointer receivers where a nil `*Options` means the defaults**, which
  keeps the Library Manager's "pointer Options, nil means defaults" rule:
  `var o *jsonc.Options; o.Unmarshal(data, &v)` works, and
  `jsonc.Unmarshal(data, &v)` is literally `(*Options)(nil).Unmarshal`.
  No `UnmarshalOptions`. `NewDecoder(r, opt *Options)` follows API.md's
  `New(required, opt)`. Methods read `*o` during the call and do not
  retain it; `NewDecoder` copies it. (Revision 3 briefly had `opt
  *Options` as a last argument on every function; dropped.)
- **`DisallowUnknownFields` and `UseNumber` are option fields**, not
  methods as on `json.Decoder`, per API.md's one-options-struct rule
  (`encoding/cbor.DecOptions.DisallowUnknownFields` is the precedent).
  Both exist only on `json.Decoder`, so when either is set Unmarshal (and
  the Decoder, per value) runs `json.NewDecoder(bytes.NewReader(std))`
  with those calls instead of `json.Unmarshal`. Our scanner has already
  checked there is exactly one value, so json.Decoder's trailing-data
  leniency does not matter.
- **`Strict` plus `DisallowTrailingCommas`** rather than two `Allow…`
  flags: the zero value must be the JSONC people mean (VS Code settings and
  tsconfig accept trailing commas), and each flag's zero is documented.
  `Strict` exists so the same scanner is the RFC 8259 validator the
  conformance suite exercises.
- **`AllowEmpty`** (Q4, accepted, default off): VS Code treats an empty
  settings file as `{}`. With it, Unmarshal leaves `v` unchanged and
  Standardize returns blanks (not valid JSON; documented). The Decoder
  ignores it: an empty stream is `io.EOF` anyway.
- **Duplicate keys rejected by default** (kept after review). RFC 8259
  leaves it open; encoding/json silently keeps the last value, which in a
  settings file hides a mistake. This default **refuses files that VS Code
  and tsc load** (they keep the last value and at most warn); the godoc of
  `AllowDuplicateKeys` and the package doc say so. The error is a
  `*SyntaxError` at the second key, `Err` = `ErrDuplicateKey`, and the
  message names the key and the first occurrence:
  `jsonc: line 4, column 3: duplicate key "a" (first at line 2, column 3)`.
  **Keys compare after unescaping exactly as encoding/json unescapes
  them** (`unquote` in decode.go): escapes resolved, valid surrogate pairs
  combined, and every lone or mismatched surrogate escape replaced by
  U+FFFD. So `{"\ud800":1,"\udc00":2,"�":3}` (or a raw U+FFFD for
  the third key) is three equal keys and rejected at the second; Go 1.24's
  encoding/json decodes it to `map[U+FFFD:3]`, confirming they collide.
  Raw invalid UTF-8 cannot reach the comparison (rejected earlier).
  **Case-folding gap** (Q6: document, do not reject): `{"k":1,"K":2}` has
  no duplicate here, but decoding into a struct with field `K` stores both
  into it (encoding/json matches field names case-insensitively) and the
  last wins.
- **Decoder buffers one value.** The scanner finds where a top-level value
  ends; the Decoder reads until then (bounded by `MaxSize` per value,
  comments before it included, so an endless comment cannot grow the
  buffer without limit), standardizes the slice and decodes it. Positions
  are counted from the start of the stream.
- **`More` never hides an error.** It reports whether the next `Decode`
  would return something other than `io.EOF`: it skips whitespace and
  complete comments and returns false only at the end of input after
  them. `{"n":1} /* unterminated` or a trailing lone `/` makes it return
  true, and the next Decode reports `io.ErrUnexpectedEOF`; invalid bytes
  give a `*SyntaxError`; a read error or an earlier sticky error also
  return true. Bytes read ahead by More count against `MaxSize` for the
  next value. A zero Decoder's More returns true and Decode returns its
  error.

### 4.1 Convention shared with encoding/jsonpatch

Agreed after the jsonpatch review (both sketches approved), so both JSON
packages give their options and errors the same meaning; nothing here
depends on jsonpatch. The **meaning** is shared; the **argument
order** need not match: jsonc uses two-argument package functions plus
`*Options` methods (section 4, O3), jsonpatch uses a trailing `opt
*Options`.

- Options are a pointer, and a nil `*Options`, a zero field and a
  negative limit all mean the default.
- `MaxSize int64` is bytes per input (32 MiB here). `DefaultMaxDepth =
  1000` levels (as encoding/yaml and encoding/toml; below encoding/json's
  own 10000, so our error fires first).
- Limits are reported as `*LimitError{Limit string, Max int64}`, where
  `Limit` is the Options field name and `Max` the value that applied; it
  wraps the sentinel `ErrTooLarge`. Units are documented per limit
  ("MaxSize": bytes; "MaxDepth": levels). Message form, shared with
  jsonpatch: `jsonc: too large: over <Limit> (<Max> <unit>)`, e.g.
  `jsonc: too large: over MaxDepth (1000 levels)`. Revision 2's `ErrTooDeep` is
  gone (no alias: the package is unreleased).
- Text errors are `*SyntaxError{Offset int64, Line, Column int, Msg
  string, Err error}`; `Err` may be `ErrDuplicateKey` or a `*LimitError`.
- **One duplicate-member sentinel across packages:** once jsonscan
  exists, jsonc, jsonpointer and jsonpatch declare `var ErrDuplicateKey =
  jsonscan.ErrDuplicateName` (same value, so `errors.Is` matches across
  them). Its message is exactly `json: duplicate object member`: a
  **deliberate exception to API.md's package-prefix rule**, since one
  value cannot carry three package names. The sketch's `errors.New` uses
  that message already and is a placeholder for the shared value.
- Duplicate names are compared after unescaping as encoding/json does
  (`"a"` equals `"\u0061"`; lone surrogates become U+FFFD), through
  `jsonscan.Unquote` (section 7.1).
- Phase-2 edit paths take `jsonpointer.Pointer`.

## 5. Error model

- **`*SyntaxError{Offset, Line, Column, Msg, Err}`** is every error found
  by our scanner: grammar violations, invalid UTF-8, unterminated comment
  or string, a comment or trailing comma the options forbid, trailing
  data, an empty document without `AllowEmpty`, and the limits. `Err` is
  - `*LimitError{Limit: "MaxSize"}` (matches `ErrTooLarge`): input (or,
    for the Decoder, one value with its leading whitespace and comments)
    longer than `MaxSize`. `Offset` is the first byte over the limit
    (`MaxSize` for `[]byte` input, which is checked before scanning;
    Line/Column are counted over the first `MaxSize` bytes; for the
    Decoder, stream-absolute). Message: `input longer than MaxSize
    (33554432 bytes)`; the `*LimitError` itself reads `jsonc: too large:
    over MaxSize (33554432 bytes)`.
  - `*LimitError{Limit: "MaxDepth"}` (matches `ErrTooLarge`): positioned
    at the `[` or `{` that crossed `MaxDepth`. Message: `nesting deeper
    than MaxDepth (1000 levels)`.
  - `ErrDuplicateKey`: positioned at the second key (message above).
  - nil otherwise.

  Message form `jsonc: line 3, column 7: invalid character 'x' in number`.
  Line is 1-based (LF, CR and CRLF each end a line, as node-jsonc-parser
  counts); Column is 1-based in bytes (as `encoding/toml.ParseError`; Q8:
  byte columns now, a UTF-16 helper for LSP can be added later).
- **`*DecodeError{Offset, Line, Column, Err}`**: encoding/json failed
  after validation. `Offset` is the **start of the offending value** in
  the original input (stream-absolute for the Decoder). If `Err` is a
  `*json.UnmarshalTypeError`, it is a **copy with `Offset` rewritten to
  the same value**, so the outer and inner offsets agree (the per-value
  offset json reported is not exposed; the original error value is not
  mutated). encoding/json gives no position for unknown fields or
  Unmarshaler errors: `Offset` is -1 and Line 0 then (Q7: locating them
  is deferred to phase 2, where the tree has key offsets).
- `*json.InvalidUnmarshalError` (nil or non-pointer `v`) is returned as
  is: it is a programmer error with no position.
- Decoder: `io.EOF` at a clean end; `io.ErrUnexpectedEOF` inside a value,
  an unterminated comment or after a lone `/`; reader errors unwrapped
  (as `json.Decoder`). `*SyntaxError` (including both limits),
  `io.ErrUnexpectedEOF` and read errors are **sticky**:
  every later Decode returns the same error and More returns true.
  `*DecodeError` is not sticky: the value was well-formed, the Decoder is
  positioned after it.

No input panics. `NewDecoder(nil, …)` panics (documented programmer error).

### 5.1 Mapping UnmarshalTypeError.Offset to the value start

`UnmarshalTypeError.Offset` is the number of bytes encoding/json had read,
not the value start. Observed with Go 1.24 (all into the noted target):

| Input | Target | json Offset | Points just after | Value start |
|---|---|---|---|---|
| `{"A": "x"}` | struct{A int} | 9 | the string `"x"` | 6 |
| `{"B": 5}` | struct{B string} | 7 | the number `5` | 6 |
| `[true]` | []int | 5 | `true` | 1 |
| `{"A": {"z":1}}` | struct{A int} | 7 | the `{` | 6 |
| `{"A": [1,2]}` | struct{A int} | 7 | the `[` | 6 |
| `{"A": 1e400}` | map[string]float64 | 11 | the number | 6 |
| `{"a": 1e400\n\n   \n}` | any | 12 | the LF after the number (line 2) | 6 (line 1) |
| `[1, 1e400 , 2]` | any | 10 | the space after the number | 4 |
| `[1e400]` | any | 7 | the `]` after the number | 1 |
| `["a", 1e400]` | any | 12 | the `]` | 6 |
| `1e400` | any | 6 (input is 5 bytes) | past the end | 0 |
| `[[1e400]]` | any | 8 | the first `]` | 2 |

Mapping, on the standardized buffer `b` of the value (comments are spaces
there, so "whitespace" includes them) with `k` = json Offset:

1. Clamp `k` to `len(b)` (a top-level scalar reports one byte past the
   end: `1e400` gives 6 for 5 bytes). `i = k-1`. If `b[i]` is `{` or
   `[`, the value starts at `i`.
2. Otherwise skip whitespace backwards; if `b[i]` is one of `,` `]` `}`,
   step over that one byte and skip whitespace backwards again. `i` is
   now the last byte of a scalar token.
3. The value start is the start of the scalar token ending at `i+1`,
   found by re-scanning `b` forward from its start (error path only, so
   linear and simple; scanning a string backwards is ambiguous with
   escapes).
4. If no scalar token ends there (encoding/json changed its counting),
   the runtime falls back to the clamped `k` (O2, decided: never fail a
   decode over a position). `TestTypeErrorOffset` asserts the exact
   start for every row and fails hard, so a Go release that changes the
   counting is caught in CI.

The table above becomes `TestTypeErrorOffset`, run for `Unmarshal`, for
the Decoder at a non-zero stream offset (behind a comment and an earlier
value) and with comments inserted between the value and the delimiter,
so a Go release that changes the counting is caught.

## 6. Limits and zero values

| Limit | Default | Field | Notes |
|---|---|---|---|
| Input size | 32 MiB | `MaxSize` | whole document; per value (with leading comments and More's look-ahead) for Decoder |
| Nesting depth | 1000 levels | `MaxDepth` | arrays + objects; capped at encoding/json's 10000 so our error fires first |

- Zero or negative means the default; there is no "unlimited" value
  (fail closed). `math.MaxInt64` is the way to say "very large". Q9: the
  defaults are kept.
- `Valid` returns false for input over `MaxSize`.
- Memory is linear in input: the scanner keeps a depth stack and, per open
  object, a set of decoded keys (Go maps are randomly seeded, so no hash
  flooding). Total work is linear; no backtracking.
- Zero `Options` = JSONC, unique keys, valid UTF-8, non-empty, default
  limits.
- Zero `Decoder` = Decode returns an error, More returns true (so a loop
  reaches that error), nothing is read, nothing panics.
- Number range is encoding/json's business (`UnmarshalTypeError` for
  overflow into an int or float64; `UseNumber` keeps the text).

## 7. JSON5: later, as `encoding/json5` (Q1, decided)

JSON5 is **not** an option of this package. It becomes a separate
`encoding/json5` later, sharing a scanner with this package through
**`encoding/internal/jsonscan`**, built with dialect flags from the start
(comments, trailing commas, and later the JSON5 extensions). Reasons:

1. JSON5 cannot be standardized with offsets preserved: single-quoted
   strings need re-escaping, `0x1F`, `.5` and `+1` must be rewritten,
   line continuations in strings removed, unquoted keys quoted (longer).
2. `Infinity`, `-Infinity` and `NaN` have no JSON spelling, so
   "Standardize then encoding/json" cannot carry them; JSON5 needs its own
   decoder into Go values.
3. It is a different spec (json5.org 1.0.0, ECMAScript 5.1 IdentifierName
   keys needing ID_Start/ID_Continue tables) with its own suite
   (json5/json5-tests) and error semantics.
4. JSONC callers would never want JSON5 accepted by accident; a separate
   import makes the dialect explicit.

json5-tests (MIT) is that package's conformance suite: `.json` and `.json5`
must parse, `.js` and `.txt` must fail.

### 7.1 `encoding/internal/jsonscan` (owned by this branch)

The scanner lives in `encoding/internal/jsonscan` from phase 1 (O1
resolved by the coordinator: this branch owns it). Being internal, it is
importable only under `encoding/` and is not public API, so it can change
freely; no stub is committed in the sketch, the shape is:

```go
package jsonscan

type Dialect uint16 // bit set
const (
    Comments       Dialect = 1 << iota // // and /* */
    TrailingCommas                      // one per array/object
    BOM                                 // leading U+FEFF ignored
    // later, for encoding/json5: IdentKeys, SingleQuotes, HexNumbers,
    // NonFinite, LooseDecimals, LineContinuations, UnicodeSpace
)

type Config struct {
    Dialect             Dialect
    MaxSize             int64 // already defaulted by the caller
    MaxDepth            int
    AllowDuplicateNames bool
    AllowEmpty          bool
}

type Kind uint8 // ObjectStart, ObjectEnd, ArrayStart, ArrayEnd, Name,
                 // String, Number, True, False, Null, Comment, TrailingComma, BOM

type Token struct {
    Kind       Kind
    Start, End int64 // byte range in src
}

// Scan validates one document and calls visit for every token in order
// (visit may be nil). Errors are *Error; callers convert them to their own
// SyntaxError with LineCol.
func Scan(src []byte, cfg *Config, visit func(Token)) error

// Next finds the end of the first value in buf for streaming decoders:
// n is the byte count through the value, needMore reports that buf ends
// before the value (or a comment) does.
func Next(buf []byte, cfg *Config, atEOF bool) (n int, needMore bool, err error)

var ErrDuplicateName = errors.New("json: duplicate object member")

// LimitError is the scanner's limit report; callers convert it to their
// own *LimitError (same Limit and Max).
type LimitError struct { Limit string; Max int64 }

type Error struct {
    Offset int64
    Msg    string
    Err    error // *LimitError (the limit is stored once, here),
                 // ErrDuplicateName, or nil
}

func LineCol(src []byte, off int64) (line, col int) // 1-based, byte columns
func Unquote(raw []byte) (string, bool)              // encoding/json-identical unescape
```

- jsonc uses `Scan` with `visit` blanking Comment, TrailingComma and BOM
  tokens for Standardize, `Next` in the Decoder, `LineCol` for errors,
  and the scalar token spans to map `UnmarshalTypeError` offsets
  (section 5.1).
- `encoding/json5` (later) adds dialect bits and its own value decoder
  over the tokens.
- `encoding/jsonpatch` may use `Scan` with `Dialect(0)` for its
  depth/size/duplicate checks on raw JSON instead of its own pass (its
  decision; no dependency is required).
- `Unquote` is tested against encoding/json directly: for every string
  token in the JSONTestSuite files and the fuzz corpus, it equals what
  `json.Unmarshal` into a `string` gives.
- Its tests and fuzzers are the ones in sections 11 and 12, run through
  jsonc; `Scan` gets its own `FuzzScan` checking that tokens tile the
  input (no gaps except whitespace, no overlaps, nesting balanced).

## 8. Phase 2: syntax tree and format-preserving edits (later)

Reference idea: node-jsonc-parser's `parseTree`, `findNodeAtLocation`,
`modify` + `applyEdits`, and `format`. Large enough (insertion
formatting, comma and comment handling on removal, indentation
detection) to be its own review. Paths use **`jsonpointer.Pointer`** from
`encoding/jsonpointer` (sibling sketch on `sketch/jsonpatch`: an immutable
struct whose zero value is the root). Proposed shape, add-only on top of
phase 1; all offsets are `int64` like `SyntaxError.Offset`:

```go
type Kind uint8 // Null, Bool, Number, String, Array, Object

type Node struct {
    Kind      Kind
    Offset    int64   // byte offset of the value
    Len       int64   // byte length of the value
    Key       string  // decoded key, for object members
    KeyOffset int64   // byte offset of the key's opening quote, -1 if none
    Children  []*Node // array elements or object member values, in order
}

func Parse(src []byte) (*Node, error)
func (o *Options) Parse(src []byte) (*Node, error) // nil o: defaults
func (n *Node) Find(p jsonpointer.Pointer) (*Node, error) // error names the missing token

type Edit struct {
    Offset, Len int64 // byte range of src to replace
    Text        string
}

type EditOptions struct {
    Options                                 // reading options; zero = defaults
    Indent      string                 // zero: detected from the document, else a tab
    EOL         string                 // zero: detected, else "\n"
    InsertIndex func(keys []string) int // nil: append; for object inserts
}

// Defaults, and the same as methods with a nil-means-defaults receiver.
func Set(src []byte, p jsonpointer.Pointer, value any) ([]Edit, error)
func Remove(src []byte, p jsonpointer.Pointer) ([]Edit, error)
func (o *EditOptions) Set(src []byte, p jsonpointer.Pointer, value any) ([]Edit, error)
func (o *EditOptions) Remove(src []byte, p jsonpointer.Pointer) ([]Edit, error)
func ApplyEdits(src []byte, edits []Edit) ([]byte, error)
```

- `Set` marshals `value` with encoding/json, indents it to the
  surrounding level and replaces an existing value in place (comments
  around it kept), or inserts a new member/element with the right comma.
- **Differences from RFC 6902 semantics** (documented on `Set`): a final
  `-` token appends to an array, and **missing intermediate objects are
  created** (as node-jsonc-parser's `modify` does; RFC 6902 `add`
  requires the parent to exist). A missing array index other than `-` is
  an error.
- `Remove` deletes the member and its comma, keeping comments on other
  lines (node-jsonc-parser's rules, checked against its `edit.test.ts`).
- Edits are minimal and non-overlapping, sorted by offset; `ApplyEdits`
  rejects overlaps. The result always re-validates (fuzzed).
- Unknown-field positions (Q7) come from the tree: `DecodeError` can then
  look up the key offset.
- Later still: a format-preserving
  `(*EditOptions).ApplyPatch(src []byte, p jsonpatch.Patch) ([]byte, error)`
  that applies an RFC 6902 patch (from `encoding/jsonpatch`) by turning
  each operation into Set/Remove edits, with RFC 6902's own semantics
  (no auto-created parents).

## 9. Differences from node-jsonc-parser (deliberate)

| Input | node-jsonc-parser | jsonc |
|---|---|---|
| Empty / comment-only document | option `allowEmptyContent` | option `AllowEmpty`, off by default |
| Trailing comma | off by default, VS Code turns it on | on by default |
| Duplicate keys | accepted (VS Code warns) | rejected by default |
| Invalid UTF-8 | works on JS strings (UTF-16) | rejected |
| Error recovery, multiple errors | yes, error list | first error only |
| Error columns | UTF-16 code units | bytes |

## 10. Concurrency

Package functions and `Options` methods are stateless and safe for
concurrent use; an `Options` value is never written. A `Decoder` is used
from one goroutine. No package-level mutable state, no goroutines.

## 11. Conformance plan

All suites are vendored into `testdata/` as `.tar.gz` (like
`encoding/toml/testdata/toml-test.tar.gz`) with a `testdata/README.md`
naming the upstream commit, the fetch command and the licence; licence
texts go in `encoding/jsonc/NOTICE`. `go test` stays hermetic.

1. **JSONTestSuite** (github.com/nst/JSONTestSuite, `test_parsing/`,
   MIT, Copyright (c) 2016 Nicolas Seriot; checked 2026-12-09).
   - Strict mode, run with `Options{Strict: true, AllowDuplicateKeys:
     true}`: every `y_` accepted, every `n_` rejected. For each `y_`,
     `Unmarshal` into `any` equals `json.Unmarshal` into `any`.
   - Strict mode with default duplicate handling (`Options{Strict:
     true}`): the same, except `y_object_duplicated_key.json` and
     `y_object_duplicated_key_and_value.json` are **expected
     rejections** with `ErrDuplicateKey` (listed in the test).
   - Default (JSONC) mode: every `y_` accepted except the two duplicate-key
     files above (expected `ErrDuplicateKey`); every `n_` rejected except
     **exactly** this allow-list, kept in `testdata/jsonc_accepts.txt` with
     the reason per line:

     | File | Reason |
     |---|---|
     | `n_array_extra_comma` | trailing comma |
     | `n_array_number_and_comma` | trailing comma |
     | `n_object_trailing_comma` | trailing comma |
     | `n_object_trailing_comment` | comment |
     | `n_object_trailing_comment_slash_open` | `//` comment at end of input |
     | `n_structure_object_with_comment` | comment |

     The list is checked both ways: a listed file must be accepted, an
     unlisted `n_` must be rejected. With `DisallowTrailingCommas` the
     first three move back to rejected.
   - `i_` files: our decision per file in a table in the test (BOM
     cases: accepted in JSONC, rejected in Strict; lone surrogates
     accepted; invalid UTF-8 rejected; huge exponents per encoding/json;
     deep nesting per `MaxDepth`, reported as `*LimitError`).
2. **node-jsonc-parser** (github.com/microsoft/node-jsonc-parser, MIT,
   Copyright (c) Microsoft; checked 2026-12-09). Cases from
   `src/test/parser.test.ts` (and the comment and trailing-comma parts of
   `json.test.ts`) are extracted by `testdata/gen_jsonc_cases.mjs` (run
   with Node, recorded but not needed for `go test`) into
   `testdata/jsonc-parser-cases.json`: input, `disallowComments`,
   `allowTrailingComma`, `allowEmptyContent`, valid or not, and the parsed
   value for valid cases. We must agree on validity and value except for
   the rows of section 9, each marked in the file with the reason. For
   phase 2, `edit.test.ts` cases (input, path, value, expected text)
   become `testdata/jsonc-edit-cases.json`.
3. **Hand corpus and unit tables**: real-world files under permissive
   licences (tsconfig/bases, a devcontainer.json), each standardized and
   compared with `json.Compact` of a hand-stripped copy; tables for every
   comment position (before/after values, between key and colon, inside
   empty containers, end of file without newline, `//` ending at CR,
   `/*/` not closed, `/**/` adjacent to numbers); and:
   - `TestTypeErrorOffset`: the section 5.1 table, including the
     top-level `1e400` (clamped offset) and `[[1e400]]` rows; fails hard
     on any mismatch.
   - `TestDuplicateKeys`: `{"a":1,"a":2}`;
     `{"\ud800":1,"\udc00":2,"�":3}` and the same with a raw U+FFFD
     (rejected at the second key, message names the first);
     `{"😀":1,"😀":2}` (pair equals the raw character);
     `{"k":1,"K":2}` accepted (case-folding gap, documented);
     duplicates in nested objects are independent of the outer object.
   - `TestDecoderMore`: `{"n":1} /* unterminated` and `{"n":1} /`
     (More true, Decode `io.ErrUnexpectedEOF`), `{"n":1} \x00` (More
     true, Decode `*SyntaxError`), `{"n":1} // c` at EOF (More false),
     a failing reader (More true, Decode returns the read error), a long
     comment after the last value exceeding `MaxSize` (More true, Decode
     `*LimitError` "MaxSize"), sticky errors repeated.
   - `TestLimits`: `*LimitError{"MaxSize", n}` inside a `*SyntaxError`
     with `Offset == MaxSize`, matching `ErrTooLarge`, for `[]byte` input and stream-absolute for the Decoder;
     `Valid` false over `MaxSize`; depth `MaxDepth` accepted,
     `MaxDepth+1` rejected at the right bracket with
     `*LimitError{"MaxDepth", n}`; zero and negative limits behave as the
     defaults; `MaxDepth` 20000 is lowered to 10000.
4. **json5-tests** (github.com/json5/json5-tests, MIT) belongs to the
   later `encoding/json5`, not this package.

README Testing row once done: "`encoding/jsonc` | JSONTestSuite
test_parsing (strict: all y_ accepted, all n_ rejected; JSONC: six listed
exceptions), node-jsonc-parser parser cases; fuzzed against
encoding/json".

## 12. Fuzz plan

- `FuzzStandardize(src)`: on success, `len(out) == len(src)`;
  `json.Valid(out)` (unless empty under `AllowEmpty`); every changed byte
  is a space; every LF and CR is at the same offset; bytes outside
  comments, trailing commas and the BOM are identical;
  `Standardize(out) == out`; `(&Options{Strict: true}).Valid(out)` (after
  the BOM is gone); `StandardizeInPlace` on a copy gives the same bytes.
  On failure, the error is a `*SyntaxError` whose Line/Column agree with
  Offset, and `StandardizeInPlace` left its buffer unchanged.
All fuzzers run with `MaxDepth: 10000` (encoding/json's own bound), so
nesting between our default 1000 and 10000 does not count as a
disagreement; a separate seed checks the default 1000 boundary.

- `FuzzStrictVsJSON(src)`: when `utf8.Valid(src)`,
  `(&Options{Strict: true, AllowDuplicateKeys: true, MaxDepth:
  10000}).Valid(src) == json.Valid(src)` (encoding/json accepts invalid UTF-8, hence the
  guard), and on comment-free input default-mode acceptance equals strict
  acceptance unless a trailing comma or BOM is present.
- `FuzzUnmarshalVsJSON(src)`: when `utf8.Valid(src)` and json.Valid
  accepts it (comment-free), `(&Options{AllowDuplicateKeys: true,
  MaxDepth: 10000}).Unmarshal` into `any` and into a fixed struct gives
  the same value and the same error class as `json.Unmarshal`; for type errors, the mapped
  `DecodeError.Offset` is the start of a scalar or container in `src`.
- `FuzzCommentInjection(seed)`: take a valid JSON seed, insert random
  comments and trailing commas at token boundaries, Standardize, and
  compare `json.Compact` of the output with `json.Compact` of the seed.
- `FuzzDecoder(src)`: Decoder over `iotest.OneByteReader` and over a
  whole-buffer reader give the same values, offsets and errors; for a
  single value, the same result as `Unmarshal`; a `for d.More()` loop
  ends with More false only if the last Decode returned nil.
- Seeds: the JSONTestSuite files and the node-jsonc-parser cases.

## 13. Comparison with Go packages (ideas only, no code copied)

- **encoding/json**: the decoding engine we build on; we take its
  `Decoder` shape (`Decode`, `More`, `InputOffset`) and error types.
  Its `SyntaxError` has only an offset; ours adds line and column.
- **encoding/json/v2, jsontext** (experimental in Go 1.25, not usable
  under our Go 1.24 floor): no comments, but its fail-closed defaults
  (`AllowDuplicateNames`, `AllowInvalidUTF8` both false) match ours.
- **tailscale/hujson**: `Standardize` (in place, offset-preserving) and a
  full AST with `Patch` (RFC 6902) and `Format`. We take the name, the
  in-place form and the offset idea; we add limits, duplicate-key checks
  and line/column errors, and keep the AST for phase 2.
- **muhammadmuzzammil1998/jsonc, komkom/jsonc**: strip comments by
  removing bytes (`ToJSON`), which loses offsets, and validate little.
- **microsoft/node-jsonc-parser** (TypeScript): the behavioural
  reference and the source of the edit API idea (section 8).
- **titanous/json5, yosuke-furukawa/json5**: JSON5 decoders forked from
  encoding/json; evidence that JSON5 needs its own decoder (section 7).

## 14. Decisions from review (revision 2)

- Q1 JSON5: later `encoding/json5`; shared scanner in
  `encoding/internal/jsonscan` with dialect flags.
- Q2 Phase-2 paths: `jsonpointer.Pointer`; `-` append and auto-created
  intermediates documented as differences from RFC 6902; later
  format-preserving `ApplyPatch(src, jsonpatch.Patch)`.
- Q3 dropped (node-jsonc-parser's whitespace equals ours).
- Q4 `AllowEmpty` added, default off.
- Q5 `StandardizeInPlace` added.
- Q6 case-only duplicate keys documented, not rejected.
- Q7 unknown-field positions deferred to phase 2.
- Q8 byte columns now.
- Q9 32 MiB kept; depth changed to 1000 by the shared convention (4.1).

Revision 3 (shared convention, section 4.1): `opt *Options` on every
function, `DefaultMaxDepth = 1000`, `*LimitError` replaces `ErrTooDeep`,
`encoding/internal/jsonscan` owned here (O1 resolved), phase-2 functions
take `EditOptions` embedding `Options`.

Revision 4 (re-review, approved with changes): O3 decided (two-argument
package functions plus nil-safe `*Options` methods, section 4); O2
decided (5.1 step 4); offset clamp and two new 5.1 rows; fuzzers at
`MaxDepth` 10000; one
duplicate-name sentinel via `jsonscan.ErrDuplicateName`, limit stored
once in `jsonscan.Error`; Decoder docs point at `Options.Unmarshal`
again; DecodeError documents position-less errors (unknown fields,
Unmarshaler errors, malformed `,string` values); long lines wrapped.

Revision 4a (after the jsonpatch re-review, doc only): `ErrDuplicateKey`
message is `json: duplicate object member` (shared value, exception to
the prefix rule); `LimitError` message names the unit; "being aligned"
dropped, the shared shape is settled.

## 15. Open questions

None outstanding from review. O1, O2 and O3 are decided (sections 7.1,
5.1 and 4).

## Status

Sketch approved by review; waiting for Library Manager approval.
