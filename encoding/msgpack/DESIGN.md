# encoding/msgpack design (API sketch, revision 1, 2026-12-09)

Status: sketch. `doc.go`, `msgpack.go`, `encode.go`, `decode.go`,
`reader.go` and `writer.go` hold the documented API; bodies return an
"unimplemented" error or a zero value. `example_test.go` compiles and
shows intended use (no `// Output:` yet).

## 1. Purpose

MessagePack is the binary JSON-alike used by Neovim's RPC, Redis/Lua,
Fluentd, Salt, Pinterest/Discord-style RPC, MessagePack-RPC and many game
and IoT protocols. radlib-go has CBOR (`encoding/cbor`) but no
MessagePack. Callers want their usual struct tags and `Marshal`/`Unmarshal`,
a streaming `Encoder`/`Decoder`, and, for hot paths (RPC loops, log
shippers), a reflection-free reader and writer that does not allocate.

The package is a **sibling of `encoding/cbor`**: same function names, same
`EncOptions`/`DecOptions` value-receiver style, same error types, same tag
syntax, same interface{} mapping where the formats allow. Section 9 lists
every deliberate difference.

## 2. Scope and non-goals

In scope:

- Every format of the current spec: nil, bool, positive/negative fixint,
  uint/int 8-64, float 32/64, fixstr/str 8/16/32, bin 8/16/32,
  fixarray/array 16/32, fixmap/map 16/32, fixext 1/2/4/8/16, ext 8/16/32.
- The timestamp extension (type -1) in all three layouts (32, 64, 96-bit).
- Reflection `Marshal`/`Unmarshal` with `msgpack` struct tags, `json` tag
  fallback, `omitempty`, `omitzero`, `keyasint`, `toarray`.
- `Encoder`/`Decoder` streams of back-to-back items.
- Low-level `Reader` (typed reads and `Token`s), `Writer`, and
  `Append*` functions, zero allocations in steady state.
- `RawMessage`, `Ext`, `Marshaler`/`Unmarshaler`,
  `ExtMarshaler`/`ExtUnmarshaler`, per-call ext registration.
- Old-spec (pre-2013 "raw") interop on both sides.
- Limits for untrusted input (section 6).

Non-goals:

- Code generation (tinylib/msgp style). The low-level API covers the
  same need by hand; a generator could later target it.
- MessagePack-RPC framing (a separate `net/msgpackrpc` if wanted).
- Integers beyond 64 bits (the format has none). `big.Int` is accepted
  when it fits in 64 bits, as a convenience mirroring cbor.
- A diagnostic/text notation (cbor has `Diagnose` because RFC 8949
  section 8 defines one; MessagePack has none). Callers can use
  `Unmarshal` into `any` plus `fmt`, or the Reader's tokens.
- Floats encoded as integers ("integral floats shrink to ints"), since it
  changes the decoded Go type; `CompactFloats` only narrows to float 32.
- Preserving map order when decoding into `map[any]any` (Go maps have
  none). An ordered view is the Reader.

## 3. Standard followed

MessagePack specification, github.com/msgpack/msgpack `spec.md` (the
2017 revision with the timestamp extension; the format has not changed
since). References by section heading:

- "Type system" and "Limitation": lengths up to 2^32-1; str is UTF-8
  (we enforce it on decode; section 9 D7).
- "Formats" overview table: 0xc1 "never used" is a syntax error.
- "Serialization: type to format conversion": serializers SHOULD use the
  smallest format; we always do for integers, lengths and ext sizes.
- "Extension types": types 0..127 application, -128..-1 reserved;
  `ExtMarshaler` may only use 0..127, `Ext` may carry any type so unknown
  extensions survive a round trip.
- "Timestamp extension type": the three layouts; nanoseconds must be
  below 10^9 (we reject otherwise); 32-bit when nsec == 0 and seconds fit
  uint32, 64-bit when seconds fit 34 bits, else 96-bit (the spec's own
  pseudocode).
- "Serialization: format to type conversion" / "Deserialization": a
  deserializer may reject data it cannot represent; we document each case.
- Old spec (msgpack/msgpack `spec-old.md`): raw = fixraw 0xa0-0xbf,
  raw 16 0xda, raw 32 0xdb (the same bytes as fixstr/str 16/str 32); no
  str 8, bin or ext.

## 4. API

```go
const (
    DefaultMaxDepth         = 512
    DefaultMaxArrayElements = 1 << 20
    DefaultMaxMapPairs      = 1 << 20
    DefaultMaxAlloc         = 256 << 20 // bytes
    DefaultMaxItemSize      = 64 << 20  // bytes
)
const TimestampType int8 = -1

type Type uint8 // TypeInvalid, TypeNil, TypeBool, TypeInt, TypeUint,
                // TypeFloat32, TypeFloat64, TypeStr, TypeBin, TypeArray,
                // TypeMap, TypeExt; String()

type RawMessage []byte           // MarshalMsgpack, UnmarshalMsgpack
type Ext struct { Type int8; Data []byte }
type ByteString string           // bin map keys in map[any]any

type Marshaler      interface { MarshalMsgpack() ([]byte, error) }
type Unmarshaler    interface { UnmarshalMsgpack([]byte) error }
type ExtMarshaler   interface { MarshalMsgpackExt() (typ int8, data []byte, err error) }
type ExtUnmarshaler interface { UnmarshalMsgpackExt(typ int8, data []byte) error }

var ErrUnexpectedEnd, ErrTooLarge, ErrTooDeep /* wraps ErrTooLarge */, ErrDuplicateKey error
type SyntaxError          struct { Offset int; Msg string; Err error }
type UnmarshalTypeError   struct { MsgpackType, GoType, Field string; Offset int }
type UnsupportedTypeError struct { Type reflect.Type }

type EncOptions struct {
    UnsortedMaps, SortStructFields, NilContainersEmpty, CompactFloats, OldSpec bool
}
func Marshal(v any) ([]byte, error)
func (o EncOptions) Marshal(v any) ([]byte, error)
func (o EncOptions) Append(b []byte, v any) ([]byte, error)

type DecOptions struct {
    MaxDepth, MaxArrayElements, MaxMapPairs int
    MaxAlloc                                int64
    AllowDuplicateKeys, DisallowUnknownFields, MatchCase, StringMaps, OldSpec bool
    ExtTypes map[int8]reflect.Type
}
func Unmarshal(data []byte, v any) error
func (o DecOptions) Unmarshal(data []byte, v any) error
func (o DecOptions) UnmarshalFirst(data []byte, v any) (rest []byte, err error)
func Valid(data []byte) bool

type Encoder struct{ ... }
func NewEncoder(w io.Writer) *Encoder
func (*Encoder) SetOptions(EncOptions); func (*Encoder) Encode(v any) error

type Decoder struct{ MaxItemSize int; ... }
func NewDecoder(r io.Reader) *Decoder
func (*Decoder) SetOptions(DecOptions); func (*Decoder) Decode(v any) error
func (*Decoder) Buffered() io.Reader

type Token struct { Type Type; Format byte; Bool bool; Int int64; Uint uint64
                    Float float64; Len int; ExtType int8; Bytes []byte }
type Reader struct{ MaxItemSize int; ... }
func NewReader(r io.Reader) *Reader
// SetOptions, Reset, ResetBytes, InputOffset, PeekType, Next, Skip,
// ReadNil, IsNil, ReadBool, ReadInt, ReadUint, ReadFloat64, ReadFloat32,
// ReadString, ReadStringBytes, ReadBytes, ReadArrayHeader, ReadMapHeader,
// ReadExtHeader, ReadExtData, ReadTime, ReadRaw

type Writer struct{ ... }
func NewWriter(w io.Writer) *Writer
// SetOptions, Reset, Flush, Buffered, WriteNil, WriteBool, WriteInt,
// WriteUint, WriteFloat32, WriteFloat64, WriteString, WriteStringBytes,
// WriteBytes, WriteArrayHeader, WriteMapHeader, WriteStringHeader,
// WriteBinHeader, WriteExtHeader, WriteExt, WriteTime, WriteRaw

// AppendNil, AppendBool, AppendInt, AppendUint, AppendFloat32,
// AppendFloat64, AppendString, AppendStringBytes, AppendBytes,
// AppendArrayHeader, AppendMapHeader, AppendStringHeader,
// AppendBinHeader, AppendExtHeader, AppendExt, AppendTime
```

### Rationale for the main choices

**Options style.** `EncOptions`/`DecOptions` values with methods, and
package-level `Marshal`/`Unmarshal` that use the zero value, exactly as
cbor. API.md prefers `New(..., opt *Options)` for constructors; cbor's
`NewEncoder(w)` + `SetOptions` predates that and we mirror cbor so the two
read alike (open question Q1).

**Struct tags.** Tag name `msgpack`, syntax `msgpack:"name,opt,opt"`, `-`
to skip, embedded structs flattened with encoding/json's conflict rules.
**Falls back to `json` tags** when a field has no `msgpack` tag, as cbor
falls back from `cbor`: most structs sent as MessagePack are also sent as
JSON, and vmihailenco/msgpack users commonly enable the same fallback.
Unknown options (json's `string`) are ignored. Options: `omitempty`
(encoding/json's emptiness), `omitzero` (Go 1.24 json: zero value or
`IsZero()`), `keyasint` (integer map key, for compact protocols that key
by small integers, like cbor's COSE use), `toarray` on a blank `_` field
(struct as array, the msgpack-python namedtuple / vmihailenco
`as_array` idiom).

**Integers.** Always the smallest format; non-negative signed values use
the unsigned formats (spec's "smallest number of bytes", and what
msgpack-python and msgpack-c do). Decoding into `any` gives `uint64` for
non-negative values and `int64` for negative ones, by value, not by
format (cbor's rule). Decoding into a Go integer checks range; floats
never decode into integers; integers decode into floats only when exact.

**Floats.** float32 Go values encode as float 32 and float64 as float 64
by default (lossless, what msgpack-python does with Python floats).
`CompactFloats` narrows a float64 to float 32 when exact; this is the
setting that reproduces msgpack-test-suite's first (canonical) encodings.
Decoding into `any` gives `float64` (cbor's rule).

**nil vs empty.** nil slice/map/pointer/interface encode as nil; empty
ones as empty containers (`NilContainersEmpty` mirrors cbor). Decoding nil
sets nil-able targets to nil and leaves others unchanged (encoding/json);
an empty array gives an empty non-nil slice.

**str vs bin.** `string` is str, `[]byte` is bin (current spec). str
decodes into `[]byte` (lossless); bin does **not** decode into `string`
by default, since it may not be UTF-8 (fail closed; `OldSpec` allows it).
`OldSpec` on encode writes both as old raw (and refuses ext with
`errors.ErrUnsupported`); on decode it skips the UTF-8 check and gives
`[]byte` for str in `any` targets, matching msgpack-python's `raw=True`.

**Map key order.** Sorted by encoded key bytes by default (bytewise
lexicographic, which for strings means shorter first, like RFC 8949's
core deterministic order), so Marshal output is reproducible.
`UnsortedMaps` skips the sort for speed. Struct fields go in declaration
order (already deterministic); `SortStructFields` sorts them.

**Extensions and registration.** A type encodes as an ext by implementing
`ExtMarshaler`; a typed target decodes by implementing `ExtUnmarshaler`.
Only `interface{}` targets need to know which Go type an ext number means,
and that is a per-call `DecOptions.ExtTypes` map, **not a global
registry** (API.md: "no global registries that callers must set up";
vmihailenco's `RegisterExt` is global). Unregistered extensions decode as
`Ext` and re-encode unchanged. `time.Time` is built in as type -1 and
decodes as UTC.

**Marshaler/Unmarshaler.** Same contract as cbor: Marshaler output is
checked to be one well-formed item and copied; Unmarshaler receives one
well-formed item valid only during the call. `encoding.TextMarshaler` /
`TextUnmarshaler` are used for map keys only (cbor's rule).
`encoding.BinaryMarshaler` is not used (it would silently change the
wire form of stdlib types such as `time.Time` and `url.URL`).

**Low-level API.** `Writer` (buffered, sticky errors like `bufio.Writer`)
and `Append*` (like `strconv.Append*`) for writing; `Reader` with typed
reads and a `Token` returned by value whose `Bytes` aliases the Reader's
buffer, and `ResetBytes` for zero-copy reading of an in-memory message.
They check limits but not structure, so they cost nothing per element.
`Reader.Skip` is iterative (a pending-item counter, no recursion) yet
still enforces `MaxDepth` so it agrees with `Unmarshal`.

## 5. Error model

- `ErrUnexpectedEnd`: truncated input, including a header that declares
  more elements or bytes than remain (in `[]byte` input this is known
  before allocation). Decoder and Reader on a stream report
  `io.ErrUnexpectedEOF` for a stream ending inside an item and `io.EOF`
  at a clean boundary.
- `*SyntaxError{Offset, Msg, Err}`: 0xc1, invalid UTF-8 in str, bad
  timestamp (length not 4/8/12, nsec >= 10^9), extra data after the item,
  and duplicate keys (`Err: ErrDuplicateKey`). cbor's SyntaxError has no
  `Err` field; we add one so `errors.Is(err, ErrDuplicateKey)` works
  (section 9 D9).
- `ErrTooLarge` (and `ErrTooDeep`, which wraps it): every limit, wrapped
  with the limit's name and value, e.g. `msgpack: array of 4294967295
  elements exceeds MaxArrayElements (1048576): msgpack: data exceeds a
  limit`.
- `*UnmarshalTypeError{MsgpackType, GoType, Field, Offset}`: wrong type,
  overflow, inexact float, bin into string.
- `*UnsupportedTypeError{Type}` from Marshal; other Marshal failures
  (invalid UTF-8, duplicate encoded keys, cycles, bad ExtMarshaler type,
  invalid Marshaler output) are plain `msgpack:`-prefixed errors, some
  wrapping `errors.ErrUnsupported` (OldSpec + ext).
- Errors from user Marshaler/Unmarshaler methods are returned wrapped
  with `%w` and the field path.

Nothing panics on bad input. Programmer errors (non-pointer target) are
errors, as in cbor, not panics.

## 6. Limits for untrusted input

All zero values mean the default; none means unlimited (fail closed).

| Limit | Where | Default | Notes |
|---|---|---|---|
| `MaxDepth` | DecOptions | 512 | arrays and maps; Reader.Skip too |
| `MaxArrayElements` | DecOptions | 2^20 | per array header, checked when read |
| `MaxMapPairs` | DecOptions | 2^20 | per map header |
| `MaxAlloc` | DecOptions | 256 MiB | estimated Go bytes per Unmarshal/Decode |
| `MaxItemSize` | Decoder, Reader | 64 MiB | bytes buffered for one item (Decoder) or one payload (Reader) |
| encode depth | Marshal | 1000 | cycle guard, as cbor |

How a declared 4-billion-element array is handled:

1. `Unmarshal` first runs a well-formedness pass (as cbor's `wellFormed`)
   with an explicit stack bounded by `MaxDepth`. Every element needs at
   least one byte, so a count larger than the remaining input fails with
   `ErrUnexpectedEnd` immediately, and counts above `MaxArrayElements` /
   `MaxMapPairs` fail with `ErrTooLarge`. Payload lengths are checked
   against the remaining input the same way.
2. Allocation happens in the decode pass. Before each `make`, the
   estimated size (count x element size, map count x per-entry estimate,
   string length) is charged against `MaxAlloc`; capacity is at most the
   declared count, which step 1 already bounded by the input size.
3. The `Decoder` buffers at most `MaxItemSize` bytes, scanning
   incrementally (it keeps the scanner state between reads instead of
   rescanning from the start; see Q7 about cbor).
4. The `Reader` never preallocates for a header: the caller decides; it
   rejects headers above the limits and payloads above `MaxItemSize`,
   and grows its buffer only as payload bytes actually arrive.

Duplicate-key detection is hash-based (linear), so a large map of
colliding-looking keys is not quadratic. Struct field lookup is a map.

## 7. Concurrency

Package functions and `EncOptions`/`DecOptions` methods are stateless and
safe for concurrent use; `DecOptions.ExtTypes` is read, not copied, and
must not change while in use. Struct metadata is cached in an internal
`sync.Map` keyed by type (as cbor). `Encoder`, `Decoder`, `Reader`,
`Writer` are single-goroutine. No goroutines are started.

## 8. Conformance plan

**msgpack-test-suite** (github.com/kawanet/msgpack-test-suite, MIT,
Copyright 2017-2018 Yusuke Kawasaki). Vendor `dist/msgpack-test-suite.json`
(12 KB, 85 cases in 15 groups: nil, bool, binary, positive, negative,
float, bignum, ascii/utf8/emoji strings, array, map, nested, timestamp,
ext) as `testdata/msgpack-test-suite.json`, with its LICENSE as
`testdata/msgpack-test-suite.LICENSE` and the pinned commit and fetch
command in `testdata/README`. Each case gives one value and a list of
encodings, first the smallest. Tests:

- every listed encoding decodes (into `any` and into the matching Go
  type) to the value; the suite's "number" is value-based, so `0` also
  appears as float 32/64 and `4294967296` as int 64 and float: compare
  numerically, and decode into `int64`/`float64` targets where exact;
- `Marshal` of the value gives one of the listed encodings, and with
  `CompactFloats` exactly the first; bignum cases above 2^63 use `uint64`;
- timestamps decode to the listed `[sec, nsec]` and re-encode to the
  listed (only) encoding; ext cases round-trip through `Ext`;
- `Valid` accepts all; `Reader.Next` token sequences and `Skip` agree.

**Reference implementation: msgpack-python** (github.com/msgpack/msgpack-python,
Apache-2.0; we vendor only generated data, no code), following the
`encoding/toml/testdata/tomllib` pattern:

- `testdata/msgpackref/gen.py` (run as `python3 -I gen.py OUT SEED
  COUNT`, recorded with the msgpack version) generates (a) random value
  trees (ints at every format boundary, floats incl. NaN/Inf/-0, str/bin
  of boundary lengths 31/32/255/256/65535/65536, nested arrays and maps
  with str/int/bin keys, timestamps across all three layouts and
  negative seconds, ext of every fixext/ext size) packed with
  `packb(use_bin_type=True, datetime=True)` after sorting map keys into
  our order, and (b) mutations of the suite and of (a). It records for
  each input `unpackb(raw=False, strict_map_key=False, timestamp=3)`'s
  accept/reject and a JSON rendering of the value. The output ships as
  `testdata/msgpackref.tar.gz`.
- `diff_test.go` checks the same accept/reject and values, and for (a)
  byte-exact equality of our `Marshal` with Python's `packb`. Known,
  listed differences: duplicate map keys (Python keeps the last; we
  reject unless `AllowDuplicateKeys`), Python's default container limits,
  and float 32 decoding to float64 vs Python float (equal values).
- An interop test gated by `MSGPACK_PYTHON=1` pipes fresh random values
  both ways through `testdata/msgpackref/ref.py`. Default `go test` stays
  hermetic.
- msgpack-c is the fallback reference if msgpack-python's pure and C
  extension paths disagree (open question Q6).

Other tests: limit tests (the 0xdd ffffffff header in 5 bytes must fail
with `ErrUnexpectedEnd` and allocate under 1 KiB, measured with
`testing.AllocsPerRun` and `runtime.MemStats`; deep nesting at
`MaxDepth`+1; `MaxAlloc` with `[]any` of 2^20 nils), zero-allocation
tests for Reader and Writer (`testing.AllocsPerRun == 0`), OldSpec
round trips, struct tag and `json` fallback tests mirroring cbor's
`TestStructs`.

## 9. Deliberate differences from encoding/cbor

| # | cbor | msgpack | Why |
|---|---|---|---|
| D1 | `Tag`, `RawTag` | one `Ext{Type, Data}` | ext payloads are always opaque bytes |
| D2 | `Simple`, `Undefined`, `Diagnose` | none | MessagePack has no such values or notation |
| D3 | struct fields sorted by key; `KeepStructOrder` | declaration order; `SortStructFields` | RFC 8949 4.2.1 requires sorting; MessagePack has no canonical form, and declaration order is deterministic, cheaper and what other msgpack libraries produce |
| D4 | maps always sorted | sorted by default; `UnsortedMaps` | speed escape hatch for hot paths |
| D5 | only `MaxDepth` (unexported default) | `MaxDepth`, `MaxArrayElements`, `MaxMapPairs`, `MaxAlloc`, exported `DefaultMax*` | API.md limits rules; cbor could gain the same add-only (Q7) |
| D6 | `TimeRFC3339`, `TimeUntagged` | none | one timestamp extension; no alternative forms |
| D7 | text strings must be UTF-8 | same, plus `OldSpec` escape | old-spec raw data is common in the wild |
| D8 | `omitzero` = `omitempty` | `omitzero` follows Go 1.24 json (`IsZero`) | correctness; Q4 asks whether to fix cbor too |
| D9 | `SyntaxError{Offset, Msg}`; duplicates are plain SyntaxErrors | adds `Err`; `ErrDuplicateKey`, `ErrTooLarge`, `ErrTooDeep` sentinels | API.md: sentinels for conditions callers branch on |
| D10 | no ext registration (tags decode generically) | `ExtMarshaler`/`ExtUnmarshaler`, `DecOptions.ExtTypes` | ext types are application-defined; per-call, no global registry |
| D11 | no low-level API | `Reader`, `Writer`, `Token`, `Append*` | zero-allocation requirement |
| D12 | Marshal does not check UTF-8 | Marshal rejects invalid UTF-8 strings | do not write what our own decoder rejects (Q5) |
| D13 | — | `MatchCase` | lets strict callers opt out of the case-insensitive fallback both share |
| D14 | `UnmarshalTypeError.CBORType` | `MsgpackType`, plus `Offset` | name follows the format |
| D15 | `Decoder` has no `Buffered` | `Buffered() io.Reader` | as encoding/json |

Same as cbor: `Marshal`/`Unmarshal`/`UnmarshalFirst`/`Valid`, option
value types, `NewEncoder`/`NewDecoder` + `SetOptions`,
`Decoder.MaxItemSize`, `RawMessage`, `Marshaler`/`Unmarshaler` contract,
`ByteString`, `StringMaps`, `AllowDuplicateKeys`,
`DisallowUnknownFields`, `NilContainersEmpty`, `keyasint`, `toarray`,
`json` tag fallback, `ErrUnexpectedEnd`, `UnmarshalTypeError`, the
interface{} mapping (uint64/int64/float64/map[any]any), `big.Int`
within 64 bits, and the 1000-deep encode cycle guard.

## 10. Fuzz plan

Seeds: every suite encoding, the msgpackref corpus, and hand-made
hostile headers. Targets (in `fuzz_test.go`, corpus in `testdata/fuzz`):

- `FuzzUnmarshalAny`: never panics; `Valid(b)` agrees with
  `Unmarshal(b, &any)` succeeding (modulo duplicate keys); on success,
  `x2 := decode(encode(x))` equals `x` (NaN-aware), and
  `encode(x2) == encode(x)` byte-exact (decode-encode-decode stability).
- `FuzzUnmarshalStruct`: into a struct exercising every kind, pointers,
  embedded fields, `omitempty`, `keyasint`, a `toarray` sub-struct,
  `time.Time`, `RawMessage`, an `ExtUnmarshaler` field and
  `map[string]any`; on success re-marshal and decode again to an equal
  struct.
- `FuzzReader`: `Next`/`Skip` over the input agree with `Valid` and with
  `UnmarshalFirst`'s consumed length; `ReadRaw` returns exactly the
  item's bytes.
- `FuzzDecoderStream`: the input fed through a reader returning 1..7
  bytes per call decodes to the same items as repeated `UnmarshalFirst`.
- `FuzzLimits`: with small limits (depth 8, 64 elements, 4 KiB alloc)
  every input either succeeds within them or fails with `ErrTooLarge`;
  peak `MemStats.TotalAlloc` per call stays under a fixed bound.

## 11. Comparison with existing Go packages (API ideas only; no code copied)

- **vmihailenco/msgpack v5**: the most used. `Encoder.SetSortMapKeys`,
  `UseCompactInts/Floats`, `SetCustomStructTag("json")`, `as_array`,
  `RegisterExt` (global registry), `msgpack.RawMessage`. We take the
  options as struct fields, keep compact ints always on, and make ext
  registration per call.
- **tinylib/msgp**: code generator plus `AppendX`/`ReadXBytes` zero-alloc
  primitives and `msgp.Raw`. Our `Append*` and `Reader.ResetBytes` give
  the same primitives without generation.
- **ugorji/go/codec** (and hashicorp/go-msgpack): one `Handle` for many
  formats, `RawToString`, `WriteExt` for old-spec compat, extension
  functions. We take the old-spec switch (`OldSpec`) and leave the
  multi-format handle.
- **shamaton/msgpack**: struct-as-array mode and `ext` decoders; small
  API, global ext registration.

None bounds total allocation by default; most preallocate from the
declared length, which is the hostile-header problem section 6 solves.

## 12. Open questions for the reviewer / Library Manager

- **Q1** Constructors: mirror cbor's `NewEncoder(w)`+`SetOptions` (as
  sketched) or follow API.md's `NewEncoder(w, opt *EncOptions)`? Same for
  `NewReader`/`NewWriter`.
- **Q2** `json` tag fallback: keep (sibling with cbor, sketched) or
  require `msgpack` tags only? vmihailenco makes it opt-in.
- **Q3** Default struct field order: declaration (sketched, D3) or sorted
  like cbor for total siblinghood?
- **Q4** Should cbor's `omitzero` be fixed to follow Go 1.24 (D8)? It is
  a behaviour change in cbor; note in PLAN if yes.
- **Q5** Marshal rejecting invalid UTF-8 strings (D12) vs writing them
  as is (cbor's current behaviour) vs writing them as bin.
- **Q6** Reference: msgpack-python only, or also msgpack-c via a small
  C harness run once and recorded? (No cgo either way; the C tool only
  generates data.)
- **Q7** cbor follow-ups found while reading it: `Decoder.next` rescans
  the whole buffer after every 4 KiB read (quadratic for large items, up
  to 64 MiB), and cbor has only `MaxDepth`. Add-only fixes: incremental
  scan, plus `MaxArrayElements`/`MaxMapPairs`/`MaxAlloc` and exported
  defaults, matching this package.
- **Q8** Default limit values: 2^20 elements/pairs and 256 MiB budget.
  Too generous for RPC servers, too tight for bulk numeric arrays?
- **Q9** Decode float 32 into `any` as `float64` (cbor's rule, sketched)
  or `float32` (vmihailenco) for byte-stable re-encoding?
- **Q10** Should `Ext` map keys be supported in `map[any]any` (they are
  refused now since `Ext` holds a slice), e.g. via an `ExtKey{Type int8;
  Data string}`?

## Pick-up notes (paused 2026-12-09 5:30 AM CST)

Josh paused large feature work, sketch/* toolkit packages included (Library Manager, 2026-12-09). Stage: API sketch only; nothing implemented. Not yet sent to the Library Manager for approval.

**Done.** First sketch written by the builder (stubs, DESIGN.md, examples), modelled on encoding/cbor. The builder was cut off by a usage limit while finishing the examples' expected output; committed as is. Builds and vets. Not yet reviewed.

**Next.** Finish Example expected output (documentation gate), check the gate items, then an independent review, then the Library Manager.

**Open questions.** See DESIGN.md (tag naming and json-tag fallback, old-spec raw compatibility, ext registration shape vs cbor tags).
