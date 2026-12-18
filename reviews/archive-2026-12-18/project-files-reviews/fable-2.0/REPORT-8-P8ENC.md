# Pass 8, area P8ENC: typed decode and encoders of encoding/ (radlib-go v2 7e8dc556)

- **Verdict:** Changes required. 12 confirmed findings: 1 high, 4 medium, 7 low. The bar (no confirmed high or medium) is not met in this area.
- **Reviewer:** Opus 5.5 (claude-opus-5-5), medium effort, read-only detached worktree (removed). Env per BRIEF.md, linux/amd64; GOARCH=386 run of the existing cbor, toml, plist, ini tests (pass). Each finding has a failing test under `repro-tests/radlib-go/encoding/<pkg>/zz_p8_p8enc_test.go`.
- **Earlier fixes spot-checked:** `go test -run 'Issue|Regress|F3'` on cbor, yaml, toml, plist, ini: all pass (#418 cbor skipMismatch and #419 yaml merge cache hold).

| ID | Sev | Title |
|---|---|---|
| P8ENC-1 | high | encoding/yaml: decoding copies the whole key path at every node, and aliases multiply it (26 KB of YAML = 18-24 s and 24 GiB allocated) |
| P8ENC-2 | medium | encoding/plist: Unmarshal into a typed value builds a path string per element, so a long key times many elements allocates gigabytes (515 KB = 7 GiB, 3 s) |
| P8ENC-3 | medium | encoding/yaml: null (an empty value) into an interface{} that holds a non-nil pointer panics (SetZero using unaddressable value) |
| P8ENC-4 | medium | encoding/cbor: Unmarshal panics when the struct embeds a pointer to an unexported struct type (reflect Set on unexported field) |
| P8ENC-5 | medium | encoding/cbor: a bignum map key is converted to decimal text, which is superlinear (4 MiB key = 7.7-8.6 s) |
| P8ENC-6 | low | encoding/cbor: a non-empty interface field holding a typed nil pointer panics on decode |
| P8ENC-7 | low | encoding/cbor, yaml, toml: Marshal of a string with invalid UTF-8 writes a document its own Unmarshal refuses (cbor, yaml) or silently rewrites it to U+FFFD, merging distinct keys (toml) |
| P8ENC-8 | low | encoding/yaml, toml, plist: float32 decoding is wrong at the edges: Marshal's own output for MaxFloat32 is refused (yaml, toml); plist stores +Inf for 1e300 and inexact integers with no error |
| P8ENC-9 | low | encoding/yaml: Marshal writes documents Unmarshal refuses: map[any]any{1, "1"}, an inline map key equal to a field name, a time outside years 0-9999 |
| P8ENC-10 | low | encoding/toml: LocalTime.String (and Marshal) panics when Nanosecond is a non-zero multiple of 1e9; out-of-range LocalDate is written as invalid TOML |
| P8ENC-11 | low | encoding/plist: an embedded struct field with the same name as an outer field overwrites it on Marshal and Unmarshal |
| P8ENC-12 | low | encoding/cbor, toml, yaml: time.Time round trip changes the instant: cbor's default float epoch loses sub-microsecond digits; RFC 3339 output drops sub-minute zone offsets |

## Findings

### P8ENC-1 (high; bug, security) encoding/yaml: decoding copies the whole key path at every node, and aliases multiply it (26 KB of YAML = 18-24 s and 24 GiB allocated)

**Where:** encoding/yaml/decode.go:210 (extend), called per element at :564, :574, per key at :690-695 (keyPath) and per struct field

**What is wrong:** `extend` copies the path slice for every node decoded, so each node costs O(depth). With nesting up to maxDepth (1000) that is depth x nodes; through aliases every expanded node pays it again, and the alias budget (1.7M-5M visits) counts nodes, not path copies. The error message also carries the full path (2,000+ chars).

**Trigger:** `a: &a [[[...990 levels...[1,1,...200]]]]` then `b: [*a, *a, ... 8001 times]` (26,392 bytes), Unmarshal into any. Plain nesting without aliases: 100 KB = 1.7 s, 1.2 GiB.

**Impact:** CPU and memory DoS on any service reading YAML from outside; same class as P6PARSE-2 (high).

**Suggested fix:** Pass the path as a parent-linked list (`type path struct{parent *path; key string}`) and build the []string only in errf; cap the path text in errors.

**Repro:** `repro-tests/radlib-go/encoding/yaml/zz_p8_p8enc_test.go` (TestP8DeepPathCost), run at 7e8dc556:

```
GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP8 -v ./encoding/yaml
```

```
zz_p8_p8enc_test.go:41: 26392 bytes of YAML allocated 24756 MiB (18.196390705s)
```

### P8ENC-2 (medium; bug, security) encoding/plist: Unmarshal into a typed value builds a path string per element, so a long key times many elements allocates gigabytes (515 KB = 7 GiB, 3 s)

**Where:** encoding/plist/plist.go:412 (fmt.Sprintf("%s[%d]", path, i)), :427 (path+"/"+k), :450

**What is wrong:** assign builds the error path eagerly for every element, copying the whole parent path each time. A dictionary key of 64 KB holding an array of 50,000 `<string/>` costs 50,000 x 64 KB. Into `any` it is cheap (14 MiB), so only typed targets (map[string][]string, structs with slices) are hit.

**Trigger:** XML plist `<dict><key>` + 64 KiB of `k` + `</key><array>` + 50,000 x `<string/>` + `</array></dict>` into map[string][]string. Cost grows as (size/6)^2.

**Impact:** Memory/CPU DoS on untrusted plists decoded into typed values; binary plists are bounded by the object budget but have the same per-object cost.

**Suggested fix:** Build the path only when an error is returned (pass parent and key, or wrap the error on the way up).

**Repro:** `repro-tests/radlib-go/encoding/plist/zz_p8_p8enc_test.go` (TestP8PathCost), run at 7e8dc556:

```
GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP8 -v ./encoding/plist
```

```
zz_p8_p8enc_test.go:26: 515642 bytes of plist allocated 7048 MiB decoding into map[string][]string
```

### P8ENC-3 (medium; bug) encoding/yaml: null (an empty value) into an interface{} that holds a non-nil pointer panics (SetZero using unaddressable value)

**Where:** encoding/yaml/decode.go:280-291

**What is wrong:** The pointer loop steps from a settable interface into its pointer element (`rv = e`, :284), which is not settable; a null scalar then hits `rv.SetZero()` (:290) and reflect panics. encoding/json special-cases null here (indirect, decodingNull).

**Trigger:** `var v struct{ Data any }; v.Data = &Cfg{}; yaml.Unmarshal([]byte("data:\n"), &v)` (also `data: ~`, `data: null`).

**Impact:** Process crash (unless recovered) on a one-line document for a common pre-filled-defaults pattern.

**Suggested fix:** Only follow the interface's pointer when the node is not null; for null set the interface itself to zero.

**Repro:** `repro-tests/radlib-go/encoding/yaml/zz_p8_p8enc_test.go` (TestP8NullIntoAnyHoldingPointer), run at 7e8dc556:

```
GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP8 -v ./encoding/yaml
```

```
zz_p8_p8enc_test.go:17: Unmarshal panicked: reflect: reflect.Value.SetZero using unaddressable value
```

### P8ENC-4 (medium; bug) encoding/cbor: Unmarshal panics when the struct embeds a pointer to an unexported struct type (reflect Set on unexported field)

**Where:** encoding/cbor/fields.go:207-220 (fieldByIndex, v.Set at :215); fields promoted at :91-98

**What is wrong:** buildStructInfo walks embedded *unexported structs and exposes their exported fields; fieldByIndex(alloc=true) then calls v.Set(reflect.New(...)) on the nil unexported embedded pointer. yaml and toml check CanSet and return an error; encoding/json returns an error.

**Trigger:** `type inner struct{X int}; type Outer struct{ *inner; Y int }`; Unmarshal(a1 61 58 01 = {"X":1}, &Outer{}).

**Impact:** Any input naming a promoted field crashes the decoder for such types.

**Suggested fix:** In fieldByIndex return ok=false/an error when !v.CanSet(); structMap turns it into an error (as yaml/toml do).

**Repro:** `repro-tests/radlib-go/encoding/cbor/zz_p8_p8enc_test.go` (TestP8EmbeddedUnexportedPtr), run at 7e8dc556:

```
GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP8 -v ./encoding/cbor
```

```
zz_p8_p8enc_test.go:20: Unmarshal panicked: reflect: reflect.Value.Set using value obtained using unexported field
```

### P8ENC-5 (medium; bug, security) encoding/cbor: a bignum map key is converted to decimal text, which is superlinear (4 MiB key = 7.7-8.6 s)

**Where:** encoding/cbor/decode.go:1052-1056 (hashKey: v.String())

**What is wrong:** Decoding a map into any (or map[any]any) turns a tag 2/3 bignum key into its decimal string. big.Int.String is about n^1.5: 1 MiB = 1 s, 4 MiB = 8 s; Decoder allows 64 MiB items by default (~10 min). Unmarshal of a []byte has no size limit.

**Trigger:** `a1 c2 5a 00400000 <4 MiB of ff> 00` = {2(h'ff...'): 0} into any.

**Impact:** CPU DoS from one message on any service decoding CBOR into generic values.

**Suggested fix:** Key the bignum on its bytes (e.g. Tag{2, ByteString(b.Bytes())}) or hex (Text(16) is linear), or cap bignum key length.

**Repro:** `repro-tests/radlib-go/encoding/cbor/zz_p8_p8enc_test.go` (TestP8BignumKeyCost), run at 7e8dc556:

```
GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP8 -v ./encoding/cbor
```

```
zz_p8_p8enc_test.go:84: 4194312 bytes of CBOR took 7.734008332s to decode into any
```

### P8ENC-6 (low; bug) encoding/cbor: a non-empty interface field holding a typed nil pointer panics on decode

**Where:** encoding/cbor/decode.go:321-323 then :303-305

**What is wrong:** For a non-empty interface whose Elem is a pointer, value() recurses into v.Elem() (not settable); if that pointer is nil it calls v.Set and panics. encoding/json only follows a non-nil pointer.

**Trigger:** `var v struct{ F fmt.Stringer }; v.F = (*T)(nil)`; Unmarshal({"F": {}}).

**Impact:** Panic for programs that pre-fill interfaces with typed nils.

**Suggested fix:** Follow the pointer only when !v.Elem().IsNil(); otherwise skipMismatch.

**Repro:** `repro-tests/radlib-go/encoding/cbor/zz_p8_p8enc_test.go` (TestP8TypedNilInIface), run at 7e8dc556:

```
GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP8 -v ./encoding/cbor
```

```
zz_p8_p8enc_test.go:36: Unmarshal panicked: reflect: reflect.Value.Set using unaddressable value
```

### P8ENC-7 (low; bug) encoding/cbor, yaml, toml: Marshal of a string with invalid UTF-8 writes a document its own Unmarshal refuses (cbor, yaml) or silently rewrites it to U+FFFD, merging distinct keys (toml)

**Where:** encoding/cbor/encode.go:222-225; encoding/yaml/encode.go:146 (scalar) and the emitter; encoding/toml/encode.go:476-481 (quoteString)

**What is wrong:** No UTF-8 check on encode. cbor/yaml output is rejected as a whole on read (data loss of the whole document); toml substitutes U+FFFD, so map keys \xff and \xfe both become "\uFFFD" and the file is unreadable (duplicate key). plist and ini already refuse with an error (#311, #253 precedent).

**Trigger:** `cbor.Marshal(map[string]string{"k":"a\xffb"})`; `yaml.Marshal` same; `toml.Marshal(map[string]int{"\xff":1,"\xfe":2})`.

**Impact:** A record containing one bad byte from user input is written fine and can never be read back.

**Suggested fix:** Return an error from Marshal for invalid UTF-8 in text strings and keys (as plist and ini do).

**Repro:** `repro-tests/radlib-go/encoding/cbor/zz_p8_p8enc_test.go` (TestP8InvalidUTF8RoundTrip), run at 7e8dc556:

```
GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP8 -v ./encoding/cbor
```

```
cbor: Marshal wrote a1616b6361ff62, which Unmarshal refuses: cbor: invalid UTF-8 in text string at offset 4; yaml: Marshal wrote "k: a\xffb\n" ... invalid UTF-8; toml: Marshal wrote "\"\uFFFD\" = 2\n\"\uFFFD\" = 1\n" ... key defined more than once
```

### P8ENC-8 (low; bug) encoding/yaml, toml, plist: float32 decoding is wrong at the edges: Marshal's own output for MaxFloat32 is refused (yaml, toml); plist stores +Inf for 1e300 and inexact integers with no error

**Where:** encoding/yaml/decode.go:533; encoding/toml/decode.go:299; encoding/plist/plist.go:388-396

**What is wrong:** yaml and toml check OverflowFloat on the float64 before rounding to float32: "3.4028235e+38" (the shortest text for MaxFloat32, which Marshal writes) is above MaxFloat32 as float64 but rounds to it. plist SetFloat has no overflow or exactness check, unlike its integer cases and the yaml/toml docs.

**Trigger:** `yaml.Marshal(float32(math.MaxFloat32))` then Unmarshal into float32; same for toml in a struct; plist `<real>1e300</real>` into float32.

**Impact:** Round-trip failure for valid values; silent +Inf / rounding in plist.

**Suggested fix:** Round with float32(x) and fail only if the result is Inf while x is finite; in plist add the same check and the int-to-float exactness check.

**Repro:** `repro-tests/radlib-go/encoding/yaml/zz_p8_p8enc_test.go` (TestP8Float32Max), run at 7e8dc556:

```
GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP8 -v ./encoding/yaml
```

```
yaml: float32 3.4028235e+38: wrote "3.4028235e+38\n", read 0, err ... overflows float32; toml: same; plist: 1e300 into float32 stored +Inf, 9007199254740993 into float64 stored 9007199254740992, no error
```

### P8ENC-9 (low; bug) encoding/yaml: Marshal writes documents Unmarshal refuses: map[any]any{1, "1"}, an inline map key equal to a field name, a time outside years 0-9999

**Where:** encoding/yaml/decode.go:666-673 (duplicate check by k.Value only); encoding/yaml/encode.go:196-199 (inline map spread without conflict check); encode.go:132 (timestamp)

**What is wrong:** pairs() treats `1` and `'1'` as the same key, so valid YAML with an int and a string key is refused; Marshal spreads an inline map without checking struct field names (yaml.v3 errors); times are formatted for any year but parseTimestamp needs 4 digits.

**Trigger:** see test: three values, each Marshal succeeds and Unmarshal fails.

**Impact:** Valid data (and valid YAML input) cannot be read back; with an inline extras map a user-supplied key makes the whole file unreadable.

**Suggested fix:** Compare keys by resolved tag and value; refuse inline keys that clash with fields in Marshal; refuse out-of-range years in Marshal (as toml does).

**Repro:** `repro-tests/radlib-go/encoding/yaml/zz_p8_p8enc_test.go` (TestP8RoundTrips), run at 7e8dc556:

```
GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP8 -v ./encoding/yaml
```

```
0: Marshal wrote "1: a\n'1': b\n" ... mapping key "1" is defined more than once; 1: Marshal wrote "name: a\nname: x\n" ...; 2: Marshal wrote "tm: 10000-01-01T00:00:00Z\n" ... cannot decode str
```

### P8ENC-10 (low; bug) encoding/toml: LocalTime.String (and Marshal) panics when Nanosecond is a non-zero multiple of 1e9; out-of-range LocalDate is written as invalid TOML

**Where:** encoding/toml/types.go:38-44 (String), encode.go:371-373

**What is wrong:** `strconv.Itoa(1e9+ns)[1:]` is all zeros for ns = 1e9, 2e9, ..., the trim loop empties it and indexes f[-1]; -1e9 gives "". Marshal writes LocalDate/LocalTime/LocalDateTime text unvalidated, against "The output is valid TOML".

**Trigger:** `toml.Marshal(map[string]any{"t": toml.LocalTime{Nanosecond: 1e9}})`; `LocalDate{Year: 12345, Month: 13, Day: 1}` writes `d = 12345-13-01`.

**Impact:** Panic in Marshal and in fmt printing of a value; invalid output.

**Suggested fix:** Validate ranges in Marshal (error) and make String robust (guard the empty case).

**Repro:** `repro-tests/radlib-go/encoding/toml/zz_p8_p8enc_test.go` (TestP8LocalTimeMarshal), run at 7e8dc556:

```
GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP8 -v ./encoding/toml
```

```
Marshal(LocalTime{Nanosecond: 1e9}) panicked: runtime error: index out of range [-1]; Marshal wrote "d = 12345-13-01\n" (no error); Unmarshal: unexpected '-' after value
```

### P8ENC-11 (low; bug) encoding/plist: an embedded struct field with the same name as an outer field overwrites it on Marshal and Unmarshal

**Where:** encoding/plist/plist.go:237-260 (fieldsOf), :271-281 (toValue struct), :444-453 (assign)

**What is wrong:** fieldsOf lists both fields under one name; Marshal writes out[name] twice (last, the embedded one, wins) and Unmarshal writes the value into both. encoding/json and the other packages here use "shallowest wins".

**Trigger:** `type T struct{ Name string; Emb }` with `Emb{Name string}`; Marshal then Unmarshal.

**Impact:** Outer field value silently replaced by the embedded one.

**Suggested fix:** Resolve name conflicts like encoding/json (shallowest, then tagged, else drop).

**Repro:** `repro-tests/radlib-go/encoding/plist/zz_p8_p8enc_test.go` (TestP8DupFieldRoundTrip), run at 7e8dc556:

```
GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP8 -v ./encoding/plist
```

```
xml: {Name:outer P8Emb:{Name:inner}} -> {Name:inner P8Emb:{Name:inner}} (binary the same)
```

### P8ENC-12 (low; bug) encoding/cbor, toml, yaml: time.Time round trip changes the instant: cbor's default float epoch loses sub-microsecond digits; RFC 3339 output drops sub-minute zone offsets

**Where:** encoding/cbor/encode.go:290-294; encoding/toml/encode.go:364-368; encoding/yaml/encode.go:132

**What is wrong:** cbor writes seconds+ns/1e9 as float64 (123456789 ns comes back 123456716). time.Format(RFC3339Nano) writes an offset of 9m21s (LMT zones from tzdata for old dates) as +00:09, so the decoded instant moves by 21 s. Neither is documented.

**Trigger:** cbor.Marshal(time.Date(2026,12,17,10,0,0,123456789,UTC)); toml/yaml with time.FixedZone("LMT", 561).

**Impact:** Silent change of stored timestamps.

**Suggested fix:** cbor: when Nanosecond is not exact in float64, use tag 1 with a decimal fraction (tag 4) or document the loss; toml/yaml: convert to UTC when the offset has seconds, or refuse. May be a documented-choice call (needs_josh).

**Repro:** `repro-tests/radlib-go/encoding/cbor/zz_p8_p8enc_test.go` (TestP8TimeRoundTrip), run at 7e8dc556:

```
GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP8 -v ./encoding/cbor
```

```
time round trip: 2026-12-17 10:00:00.123456789 +0000 UTC -> 2026-12-17 10:00:00.123456716 +0000 UTC; toml: 1900-01-01 00:00:00 +0009 LMT -> ... +0009 (offset 9m written as +00:09)
```

## Suspected / not filed

- encoding/yaml: struct keys `Name` and `name` both map to one field; the last silently wins (no duplicate error). Low; same in toml by fold lookup.
- encoding/plist: XML dates hold whole seconds and binary dates a float64, so sub-second time is lost on round trip. The format's limit; not documented in Marshal.
- encoding/cbor: decoding NaN float map keys into map[float64]T stores several NaN entries (duplicate check cannot see them).
- encoding/toml: mapKeyString refuses map[any]T even when every key is a string (Marshal error, not wrong output).

## Coverage

- encoding/cbor: decode.go typed path (value, array, mapInto, structMap, structArray, decodeTime, any, hashKey, Decoder.next), fields.go, encode.go, cbor.go: line by line. stream.go and diag.go not reread (pass 6).
- encoding/yaml: decode.go whole (value, scalar, sequence, mapping, pairs, inlineMap, fieldByIndex), encode.go builder and the first half of the emitter (to `value`); emitter scalar quoting probed with ~75 hostile strings as values, keys and sequence items (only invalid UTF-8 fails) and key shapes (2,000-char keys, multi-line keys, array and struct keys: all round-trip). fields.go, node.go, resolve.go skimmed only.
- encoding/toml: encode.go whole, types.go whole; decode.go scalar section reread (pass 7 read the rest). fields.go not read.
- encoding/plist: plist.go whole (Marshal, toValue, fieldsOf, assign). binary.go/xml.go encoders not read line by line; probed by round trip.
- encoding/ini: setValue, structFields, isSection reread; pass 7 read marshal.go whole. No new finding.
- encoding/ics, vcard (Unmarshal-like decode.go): not reread (pass 7 read them). desktopentry, terminfo, urilist, sqlite have no reflection Marshal/Unmarshal. No msgpack or bencode package exists.
- Not done: fuzzing; -race (no goroutines in these paths); 386 run of yaml; darwin/windows (no platform code here).
