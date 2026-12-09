# encoding/jsonc design (API sketch, revision 1, 2026-12-09)

Status: sketch. `doc.go`, `jsonc.go` and `decoder.go` hold the documented
API; every body returns a "not implemented" error. `example_test.go`
compiles and shows intended use (no `// Output:` yet).

## 1. Purpose

Read the JSON-with-comments files that tools write and people edit: VS Code
`settings.json`, `keybindings.json`, `launch.json`, `tsconfig.json`,
`jsconfig.json`, `devcontainer.json`, `.eslintrc.json`, Deno and Biome
config. Callers want their usual `encoding/json` structs and tags, plus
error messages that name a line and column of the file the user edited.

## 2. Scope and non-goals

In scope (phase 1, this sketch):

- `Standardize`: JSONC to plain JSON, **same length, same line breaks, same
  byte offsets** (comments, trailing commas and a BOM become spaces).
- Full validation before `encoding/json` sees anything (RFC 8259 grammar,
  UTF-8, unique keys, depth and size limits).
- `Unmarshal`, `Valid` and a streaming `Decoder` on top of `encoding/json`.
- `Strict` mode that accepts exactly RFC 8259 JSON (for the JSONTestSuite
  conformance run and for callers that want one entry point for both).
- Errors with byte offset, line and column.

Phase 2 (designed below, not stubbed): a syntax tree with offsets and a
format-preserving edit API (section 8).

Non-goals:

- Encoding. Writing JSONC is `json.MarshalIndent`; comments come only from
  the edit API.
- A token-level streaming API (`json.Decoder.Token`). The Decoder buffers
  one top-level value at a time.
- JSON5 (section 7: a separate package later).
- Whitespace beyond RFC 8259's space, tab, LF and CR. node-jsonc-parser
  also accepts VT, FF, NBSP and the Unicode space separators; we reject
  them (fail closed; open question Q3).
- Empty documents (node-jsonc-parser's `allowEmptyContent`). An empty or
  comment-only input is a `*SyntaxError` (open question Q4).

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
  it: `//` comments end at LF or CR; `/* */` do not nest; an unterminated
  block comment is an error; one trailing comma per array or object.
  Deliberate differences from it are listed in section 9.

## 4. API

```go
const DefaultMaxSize = 32 << 20 // bytes
const DefaultMaxDepth = 512

var ErrTooLarge, ErrTooDeep /* wraps ErrTooLarge */, ErrDuplicateKey error

type Options struct {
    Strict                 bool  // RFC 8259 only: no comments, trailing commas, BOM
    DisallowTrailingCommas bool  // comments yes, trailing commas no
    AllowDuplicateKeys     bool  // zero: reject
    DisallowUnknownFields  bool  // as json.Decoder
    UseNumber              bool  // as json.Decoder
    MaxSize                int64 // zero/negative: DefaultMaxSize
    MaxDepth               int   // zero/negative: DefaultMaxDepth
}

func Standardize(src []byte) ([]byte, error)
func Valid(src []byte) bool
func Unmarshal(data []byte, v any) error
func (o Options) Standardize(src []byte) ([]byte, error)
func (o Options) Valid(src []byte) bool
func (o Options) Unmarshal(data []byte, v any) error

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
- **Offset preservation.** The one property that makes "Standardize, then
  encoding/json" honest: `UnmarshalTypeError.Offset` is an offset into the
  original file, and so is every position a caller computes over a
  `json.RawMessage`. LF and CR inside block comments are kept so line
  numbers computed on the output also match. Multi-byte characters inside
  comments become one space per byte. The output is a new slice; `src` is
  not modified (an in-place variant is Q5).
- **Value-receiver methods on `Options` plus package functions** follow
  `encoding/cbor` (`DecOptions{}.Unmarshal`): the common call has the
  standard `Unmarshal(data, v)` shape, and the configured call needs no
  constructor. `NewDecoder(r, opt *Options)` follows API.md's
  `New(required, opt)` with nil meaning defaults, and copies the options.
- **`DisallowUnknownFields` and `UseNumber` are option fields**, not
  methods as on `json.Decoder`, per API.md's one-options-struct rule
  (`encoding/cbor.DecOptions.DisallowUnknownFields` is the precedent).
- **`Strict` plus `DisallowTrailingCommas`** rather than two `Allow…`
  flags: the zero value must be the JSONC people mean (VS Code settings and
  tsconfig accept trailing commas), and each flag's zero is documented.
  `Strict` exists so the same scanner is the RFC 8259 validator the
  conformance suite exercises.
- **Duplicate keys rejected by default.** RFC 8259 leaves it open;
  encoding/json silently keeps the last value, which in a settings file
  hides a mistake. Fails closed; `AllowDuplicateKeys` (the
  `encoding/cbor` name) opts out. Keys compare after unescaping
  (`"a"` equals `"a"`). Note encoding/json also matches struct
  fields case-insensitively, so `"Name"` and `"name"` both land in one
  field; that is outside this check (Q6).
- **Decoder buffers one value.** The scanner finds where a top-level value
  ends; the Decoder reads until then (bounded by `MaxSize` per value,
  comments before it included, so an endless comment cannot grow the
  buffer without limit), standardizes the slice and calls
  `json.Unmarshal` on it. Positions are counted from the start of the
  stream.

## 5. Error model

- `*SyntaxError{Offset, Line, Column, Msg, Err}`: any grammar violation,
  invalid UTF-8, unterminated comment or string, a comment or trailing
  comma where the options forbid it, trailing data. `Err` is
  `ErrTooDeep` (depth over `MaxDepth`, positioned at the opening bracket
  that crossed it) or `ErrDuplicateKey` (positioned at the second key), or
  nil. Message: `jsonc: line 3, column 7: invalid character 'x' in
  number`. Line is 1-based (LF, CR and CRLF each end a line, as
  node-jsonc-parser counts), Column is 1-based in bytes (as
  `encoding/toml.ParseError`).
- `ErrTooLarge`, wrapped: input longer than `MaxSize`. Checked before
  scanning for `[]byte` inputs; the Decoder stops reading at `MaxSize+1`.
- `*DecodeError{Offset, Line, Column, Err}`: encoding/json failed after
  validation. `Err` is the encoding/json error, so `errors.As` finds
  `*json.UnmarshalTypeError`. Its `Offset` maps to Line/Column directly
  thanks to offset preservation. encoding/json gives no position for
  unknown fields or Unmarshaler errors: Line is 0 and Offset -1 then
  (Q7 proposes locating unknown fields ourselves).
- `*json.InvalidUnmarshalError` (nil or non-pointer `v`) is returned as
  is: it is a programmer error with no position.
- Decoder: `io.EOF` at a clean end, `io.ErrUnexpectedEOF` inside a value or
  comment, reader errors unwrapped (as `json.Decoder`). After a syntax or
  read error the Decoder is sticky.

No input panics. `NewDecoder(nil, …)` panics (documented programmer error).

## 6. Limits and zero values

| Limit | Default | Field | Notes |
|---|---|---|---|
| Input size | 32 MiB | `MaxSize` | whole document; per value for Decoder |
| Nesting depth | 512 | `MaxDepth` | arrays + objects; capped at encoding/json's 10000 so our error fires first |

- Zero or negative means the default; there is no "unlimited" value
  (fail closed). `math.MaxInt64` is the way to say "very large".
- Memory is linear in input: the scanner keeps a depth stack and, per open
  object, a set of decoded keys (Go maps are randomly seeded, so no hash
  flooding). Total work is linear; no backtracking.
- Zero `Options` = JSONC, unique keys, valid UTF-8, default limits.
- Zero `Decoder` = every method fails (`Decode` returns an error, `More`
  false), never reads, never panics.
- Number range is encoding/json's business (`UnmarshalTypeError` for
  overflow into an int; `UseNumber` keeps the text).

## 7. JSON5: a later separate package, not an option here

Proposal: **`encoding/json5` later**, sharing the scanner through an
internal package (`encoding/internal/jsonscan`, Q1), not a `JSON5` flag
on `jsonc.Options`. Reasons:

1. JSON5 cannot be standardized with offsets preserved: single-quoted
   strings need re-escaping, `0x1F` and `.5` and `+1` must be rewritten,
   line continuations in strings removed, unquoted keys quoted (longer).
2. `Infinity`, `-Infinity` and `NaN` have no JSON spelling at all, so
   "Standardize then encoding/json" cannot carry them; JSON5 needs its own
   decoder into Go values (or a float hook encoding/json lacks).
3. It is a different spec (json5.org 1.0.0, based on ECMAScript 5.1
   IdentifierName, which needs Unicode ID_Start/ID_Continue tables) with
   its own suite (json5/json5-tests) and its own error semantics.
4. JSONC callers (VS Code formats) would never want JSON5 accepted by
   accident; a separate import makes the dialect explicit.

What JSON5 would reuse: the comment and trailing-comma handling, UTF-8
and depth checks, line/column computation, and the error types' shape.
Designing the internal scanner with dialect flags from the start keeps
that cheap. json5-tests (MIT) is then the conformance suite there:
`.json` and `.json5` must parse, `.js` and `.txt` must fail.

## 8. Phase 2: syntax tree and format-preserving edits (later)

Reference idea: node-jsonc-parser's `parseTree`, `findNodeAtLocation`,
`modify` + `applyEdits`, and `format`. Large enough (insertion
formatting, comma and comment handling on removal, indentation
detection) to be its own review. Proposed shape, add-only on top of
phase 1:

```go
type Kind uint8 // Null, Bool, Number, String, Array, Object

type Node struct {
    Kind     Kind
    Offset   int     // byte offset of the value
    Len      int     // byte length of the value
    Key      string  // decoded key, for object members
    KeyOffset int    // byte offset of the key's opening quote, -1 if none
    Children []*Node // array elements or object member values, in order
}

func (o Options) Parse(src []byte) (*Node, error)
func (n *Node) Find(ptr string) *Node     // RFC 6901 JSON Pointer

type Edit struct {
    Offset, Len int // byte range of src to replace
    Text        string
}

type EditOptions struct {
    Indent string // zero: detected from the document, else a tab
    EOL    string // zero: detected, else "\n"
    InsertIndex func(keys []string) int // nil: append; for object inserts
}

func (o Options) Set(src []byte, ptr string, value any, eo *EditOptions) ([]Edit, error)
func (o Options) Remove(src []byte, ptr string, eo *EditOptions) ([]Edit, error)
func ApplyEdits(src []byte, edits []Edit) ([]byte, error)
```

- `Set` marshals `value` with encoding/json, indents it to the
  surrounding level and replaces an existing value in place (comments
  around it kept), or inserts a new member/element with the right comma.
  Missing intermediate objects are created; a missing array index other
  than `-` (append) is an error.
- `Remove` deletes the member and its comma, keeping comments on other
  lines (node-jsonc-parser's rules, checked against its `edit.test.ts`).
- Edits are minimal and non-overlapping, sorted by offset; `ApplyEdits`
  rejects overlaps. The result always re-validates (fuzzed).
- Path type: JSON Pointer strings to match the RFC 6902/6901 work in the
  `jsonpatch` sketch (Q2), rather than node-jsonc-parser's
  `(string|number)[]`.

## 9. Differences from node-jsonc-parser (deliberate)

| Input | node-jsonc-parser | jsonc |
|---|---|---|
| VT, FF, NBSP, U+2000-U+200B, U+3000, etc. as whitespace | accepted | rejected (Q3) |
| Empty / comment-only document | option `allowEmptyContent` | rejected (Q4) |
| Trailing comma | off by default, VS Code turns it on | on by default |
| Duplicate keys | accepted (VS Code warns) | rejected by default |
| Invalid UTF-8 | works on JS strings (UTF-16) | rejected |
| Error recovery, multiple errors | yes, error list | first error only |
| Error columns | UTF-16 code units | bytes (Q8) |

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
   - Strict mode: every `y_` file accepted, every `n_` file rejected.
     For each `y_`, `Options{Strict: true}.Unmarshal` into `any` equals
     `json.Unmarshal` into `any` (with `AllowDuplicateKeys`, since
     `y_object_duplicated_key*` are valid JSON).
   - Default (JSONC) mode: every `y_` accepted; every `n_` rejected except
     an explicit allow-list kept in `testdata/jsonc_accepts.txt`, one
     file per line with the reason (e.g. `n_array_extra_comma` and
     `n_object_trailing_comma`: trailing comma;
     `n_structure_object_with_comment`, `n_object_trailing_comment`:
     comment). The list is checked both ways: a listed file must be
     accepted, an unlisted `n_` must be rejected.
   - `i_` files: our decision per file in a table in the test (BOM
     cases, lone surrogates accepted, invalid UTF-8 rejected, huge
     exponents per encoding/json, deep nesting per `MaxDepth`).
2. **node-jsonc-parser** (github.com/microsoft/node-jsonc-parser, MIT,
   Copyright (c) Microsoft; checked 2026-12-09). Cases from
   `src/test/parser.test.ts` (and the comment and trailing-comma parts of
   `json.test.ts`) are extracted by `testdata/gen_jsonc_cases.mjs` (run
   with Node, recorded but not needed for `go test`) into
   `testdata/jsonc-parser-cases.json`: input, `disallowComments`,
   `allowTrailingComma`, valid or not, and the parsed value for valid
   cases. We must agree on validity and value except for the rows of
   section 9, each marked in the file with the reason. For phase 2,
   `edit.test.ts` cases (input, path, value, expected text) become
   `testdata/jsonc-edit-cases.json`.
3. **Hand corpus**: real-world files under permissive licences (VS Code
   default `settings.json` sample, tsconfig/bases, a devcontainer.json),
   each standardized and compared against `json.Compact` of a
   hand-stripped copy; plus unit tables for every comment position
   (before/after values, between key and colon, inside empty containers,
   at end of file without newline, `//` ending at CR, `/*/` not closed,
   `/**/` adjacent to numbers).
4. **json5-tests** (github.com/json5/json5-tests, MIT) only when the
   JSON5 package (section 7) is built; not part of this package.

README Testing row once done: "`encoding/jsonc` | JSONTestSuite
test_parsing (strict: all y_ accepted, all n_ rejected; JSONC: listed
exceptions), node-jsonc-parser parser cases; fuzzed against
encoding/json".

## 12. Fuzz plan

- `FuzzStandardize(src)`: on success, `len(out) == len(src)`;
  `json.Valid(out)`; every changed byte is a space; every LF and CR is at
  the same offset; bytes outside comments, trailing commas and the BOM
  are identical; `Standardize(out) == out`; `Options{Strict: true}.Valid(out)`
  (after the BOM is gone). On failure, the error is a `*SyntaxError` (or
  `ErrTooLarge`) whose Line/Column agree with Offset.
- `FuzzStrictVsJSON(src)`: when `utf8.Valid(src)` and depth < 10000,
  `Options{Strict: true, AllowDuplicateKeys: true}.Valid(src) ==
  json.Valid(src)` (encoding/json accepts invalid UTF-8, hence the
  guard), and on comment-free input default-mode acceptance equals strict
  acceptance unless a trailing comma or BOM is present.
- `FuzzUnmarshalVsJSON(src)`: for input json.Valid accepts (comment-free),
  `Unmarshal` into `any` and into a fixed struct gives the same value and
  the same error class as `json.Unmarshal` (modulo duplicate keys).
- `FuzzCommentInjection(seed)`: take a valid JSON seed, insert random
  comments and trailing commas at token boundaries, Standardize, and
  compare `json.Compact` of the output with `json.Compact` of the seed.
- `FuzzDecoder(src)`: Decoder over `iotest.OneByteReader` and over a
  whole-buffer reader give the same values, offsets and errors; for a
  single value, the same result as `Unmarshal`.
- Seeds: the JSONTestSuite files and the node-jsonc-parser cases.

## 13. Comparison with Go packages (ideas only, no code copied)

- **encoding/json**: the decoding engine we build on; we take its
  `Decoder` shape (`Decode`, `More`, `InputOffset`) and error types.
  Its `SyntaxError` has only an offset; ours adds line and column.
- **encoding/json/v2, jsontext** (experimental in Go 1.25, not usable
  under our Go 1.24 floor): no comments, but its fail-closed defaults
  (`AllowDuplicateNames`, `AllowInvalidUTF8` both false) match ours.
  When v2 is stable, an `UnmarshalV2`-style addition is possible.
- **tailscale/hujson**: `Standardize` (in place, offset-preserving) and a
  full AST with `Patch` (RFC 6902) and `Format`. We take the name and the
  offset idea; we add limits, duplicate-key checks and line/column errors,
  and keep the AST for phase 2.
- **muhammadmuzzammil1998/jsonc, komkom/jsonc**: strip comments by
  removing bytes (`ToJSON`), which loses offsets, and validate little.
  We do neither.
- **microsoft/node-jsonc-parser** (TypeScript): the behavioural
  reference and the source of the edit API idea (section 8).
- **titanous/json5, yosuke-furukawa/json5**: JSON5 decoders forked from
  encoding/json; evidence that JSON5 needs its own decoder (section 7).

## 14. Open questions for the reviewer / Library Manager

- Q1. JSON5: agree it is a later `encoding/json5` sharing an internal
  scanner? Where should that live (`encoding/internal/jsonscan`)?
- Q2. Phase 2 paths: RFC 6901 JSON Pointer strings (shared with the
  `jsonpatch` sketch) or `[]any` of string/int like node-jsonc-parser?
- Q3. Accept node-jsonc-parser's extra whitespace (VT, FF, NBSP, Unicode
  spaces) behind an `AllowUnicodeSpace` flag? Standardize could keep
  offsets by turning each such character into spaces.
- Q4. Empty documents: VS Code treats an empty settings file as `{}`.
  Add `AllowEmpty` (Unmarshal leaves `v` unchanged), or leave to callers?
- Q5. Add `StandardizeInPlace(b []byte) error` for zero-allocation
  callers (hujson's default)? Cheap given offset preservation.
- Q6. Should duplicate detection also flag keys that differ only in case
  when decoding into a struct (encoding/json's case-insensitive match)?
  Probably not; document instead.
- Q7. Locate unknown fields ourselves (a second scan for the key's
  offset) so `DecodeError` always has a line and column?
- Q8. Columns in bytes (consistent with `encoding/toml`) or also expose a
  UTF-16 column for LSP/VS Code diagnostics (a helper
  `Position(src, offset) (line, col16 int)`)?
- Q9. Defaults: 32 MiB and depth 512 (encoding/cbor uses 512,
  encoding/toml 1000). Fine for config files?
