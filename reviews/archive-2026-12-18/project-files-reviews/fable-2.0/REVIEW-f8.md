# Review: radlib-go fix/f8-encoding (e721548) against origin/v2 (7e8dc556), fixes #440-#451

- **Status:** Done.
- **Role and task:** engineer-reviewer, Opus 5.5 (claude-opus-5-5). The author was also Opus 5.5, so this reviewer is the same model, not a stronger one. Task: review the 12 pass-8 encoding fixes (yaml, toml, cbor, plist).
- **Verdict: Approve with nits.** The branch has no blocker. Every fix holds, and for valid input the decoded values and encoded bytes match base, apart from the documented changes listed below. I found one new medium that this branch did not introduce: a missed sibling of #440/#441 in encoding/toml. The 2.0 bar says no open high or medium, so it needs an issue and a fix before the tag (see F-1).
- **Evidence:** I made fresh detached worktrees of the head and the base from /root/work/radlib-go and removed both afterwards. Nothing was stashed or pushed. I read the full diff (30 files, +1247/-90). All runs were real linux/amd64, plus GOARCH=386 test binaries on the same machine. Windows and macOS were not run, but the diff has no platform-specific code.

## Findings

### F-1 Should fix (new medium; not from this branch, missed sibling of #440/#441): encoding/toml typed decode copies the key path at every node
`encoding/toml/decode.go:346-348` (`extend`), called per element at :355 and :365 and per key at :385-410. This is the same pattern #440 removed from yaml: each decoded node copies its whole `[]string` path, so typed decoding costs depth x nodes. TOML has no aliases, but arrays may nest to maxDepth 1000.
Trigger: `x = ` + 990×`[` + 80,000×`[],` + `[]` + 990×`]`, decoded into `struct{ X R }` with `type R []R`.
Measured at head: **241,987 bytes take 0.68 s and allocate 1,902 MiB**. 61,987 bytes take 0.21 s and allocate 484 MiB. The same input into `any` takes 18 ms. Cost grows linearly at about depth × 16 B per node, so 1 MB is about 8 GiB of allocation and about 3 s. That is the same class and size as P8ENC-2 (#441, medium).
Fix: the #440 change: a parent-linked `pathNode` that builds the text only in `decodeErr`. `wrap` at :335-338 keeps `&path`, so the stored path type changes there too. Please file this as a new issue.

### Should fix: release notes and DECISIONS miss three behaviour changes
- **#450 (plist):** this one changes encoded bytes for valid input. Two embedded fields with the same name at the same depth, neither tagged, are now dropped. Before, the last one was written and Unmarshal set both. An outer field now hides an embedded one. This follows the encoding/json rule the report asked for, but there is no DECISIONS line and no release-notes line.
- **#447 (plist):** Unmarshal now refuses an `<integer>` that float32 or float64 cannot hold exactly, and a real that rounds to +Inf in a float32. Before, both were stored silently. DECISIONS has this; the release notes do not. #428, the yaml/toml equivalent, is also missing from the notes, so this follows precedent, but one line for both would be better.
- **#449 (toml):** `LocalDate`, `LocalTime` and `LocalDateTime.MarshalText` now return an error for an out-of-range value, and that includes the zero `LocalDate{}` and `LocalDateTime{}`. This reaches encoding/json and encoding/yaml users too: a struct with an unset `toml.LocalDate` field now fails json.Marshal. Before, it wrote "0000-00-00", which `UnmarshalText` refuses, so this does not break the "readable before" rule (checked at base: `toml: invalid local date "0000-00-00"`). It still surprises people, and it belongs in the release notes.

### Nit: `yaml.DecodeError.Key` doc (encoding/yaml/decode.go:23-28) does not say the key can be shortened
After #440, a path longer than about 1 KB keeps its last steps behind "...". This is only in DECISIONS.

### Nit: the plist repro TestP8DupFieldRoundTrip still fails, by design
The repro expects `{Name:outer, Emb{Name:inner}}` to round-trip unchanged. The report's own suggested fix ("like encoding/json, shallowest wins") hides the inner Name, so no correct fix can pass it. TestIssue450EmbeddedNameConflict tests the right thing. Retire the repro, or change it to check that the outer value is kept.

### Not from this branch (known, still open): yaml scanner flow depth × tokens
Plain `[`×990 plus 50,000 `1,` (102 KB) takes 1.06 s at head. Base took 1.33 s and 1,211 MiB; head allocates 28 MiB. The profile shows `scanner.staleSimpleKeys` at 37% (encoding/yaml scanner `fetchMore`). P7FMT already reported this as a suspected item ("13 s per MB"), and it is not filed in existing-radlib-go.txt. #440 fixed the memory but not this CPU cost. The lead should decide whether it gets an issue under the same bar.

## Per fix

| Issue | Repro at head | Checked | Result |
|---|---|---|---|
| #440 yaml path | pass. 26 KB alias bomb: 0.85 s, 212 MiB (base 17.6 s, 24,781 MiB); it now stops at the alias budget. 133 KB with long keys: 13 MiB (base 449 MiB) | Error text compared base against head: 497 crafted error cases (key length 1-1100, depth 1-300, maps and sequences, recursive types, error inside an alias) gave 464 identical and 33 differing. All 33 differ only by truncation: the head key is "..." plus a suffix of the base key, and the longest line is 1,125 bytes (base 100,286). The yaml-test-suite (1,887 files) and 12,000 mutated documents decoded into 3 targets gave identical errors | ok |
| #441 plist path | pass. 515 KB: 42 ms, 16 MiB (base 7 GiB) | Path text format unchanged ("/k[0]/k"); mutated-input errors identical | ok |
| #442 yaml null into interface holding pointer | pass | Aliases are resolved before the loop. `**T`, Unmarshaler pointers and non-null input still decode through the pointer. A non-empty interface is unchanged (mismatch, as before) | ok |
| #443 cbor embedded unexported ptr | pass | `CanSet` guard plus a json-style error in structMap and structArray. A non-nil embedded pointer still decodes through it. Encoding is unchanged | ok |
| #444 cbor bignum key | pass. 4 MiB key: 10 ms (base 7.7 s) | `Not(v).Bytes()` for tag 3 is right (content n means -1-n). Leading zeros are stripped, so equal integers give equal keys. The new key encodes back to the bignum. **Documented in DECISIONS (line for #444) and release/v2.0.0-notes.md (cbor #444 line): acceptable** | ok |
| #445 cbor typed nil in iface | pass (now an UnmarshalTypeError) | read | ok |
| #446 invalid UTF-8 in Marshal | pass (cbor, yaml, toml) | cbor: Unmarshal always refuses invalid UTF-8 (`wellFormed`, decode.go:174/184; DecOptions has no opt-out). `ByteString` is matched before `reflect.String`, so binary keys still encode. yaml: one check on the whole output, and `document` is the only emit path. One case is refused that old Unmarshal could read: yaml strings in double-quoted style were written with U+FFFD and read back changed. This is the same lossy rewrite as toml, refused by the #446 lead decision | ok |
| #447 float32 edges | pass (yaml, toml, plist) | The differential's only decode changes: MaxFloat32 text now accepted (yaml 291 + 309, toml 258 + 126 cases, all previously "overflows"), plus 2 plist mutations now refused (1e39-class real into float32). The int64-to-float guard for 2^63 short-circuits before the conversion, which is safe on 386 | ok |
| #448 yaml Marshal refusals | pass | Duplicate key text: 4 of 4,000 clean values were newly refused. In base, all 4 failed to read back into `any` and into `map[string]any`. One read back into the struct only because the bad mapping sat under an unknown key that the decoder skipped. I count that as not readable. Year check runs after the UTC conversion | ok |
| #449 toml local types | pass | The round-trip check by parsing equals what Unmarshal reads. Out-of-range values were unreadable at base (shown above). Base panicked in 535 generated values (Nanosecond 1e9); head returns an error | ok (see notes) |
| #450 plist conflicts | TestIssue450 passes; the P8 repro fails by design (nit above) | Same DFS order. Without conflicts, plist XML and binary bytes are identical to base | ok (see notes) |
| #451 time instant | pass; cbor TestP8TimeRoundTrip float precision still fails, which is the documented lead decision | Only zones with seconds in the offset change output (UTC). Whole-minute zones give identical bytes | ok |

## Differential base against head
Harness: /root/work/rv8/hsrc/main.go (local disk), built twice with `replace` pointing at each worktree. Per codec (cbor, yaml, toml, plist XML, plist binary), 4,000 generated values (a 20-field struct with time, float32, pointers, maps, map[any]any, LocalDate/LocalTime, embedded struct, and random `map[string]any` trees), then Marshal, decode into `any`, the struct and `map[string]any`, plus 3 mutations each. Also yaml-test-suite (1,887 files), toml-test (1,055) and cbor appendix_a (82 plus re-encode).
- **Clean mode** (valid values only): 99,029 comparisons. Every difference is one listed above: MaxFloat32 accepted, 2 plist refusals, 4 yaml duplicate-key refusals. All Marshal bytes for cbor, toml, plist and the other yaml values are identical. 10 toml struct-decode errors differ between two base runs as well (map-order nondeterminism at base, so not a change).
- **Hostile mode** (invalid UTF-8, offsets with seconds, years outside 0-9999, out-of-range local types, a name conflict): every new Marshal error is one of #446/#448/#449; base panicked 1,178 times and head 0 times.

## Gates (head; yaml, toml, cbor, plist)
- `gofmt -l`: clean. `go vet` on amd64 and GOARCH=386: clean.
- `go test -count=1 -short`: 4 ok. `GOARCH=386 go test -short`: 4 ok. `go test -short -race`: 4 ok.
- The new issue tests fail at base (toml 446/447/449, cbor 443, plist 441/447/450; the yaml tests do not build at base because they use `pathNode`).
- `go run ./internal/apicompat -old 7e8dc556 -new e721548`: 0 failing, 0 allowed, 0 compatible, so no exported API change. There are 3 allowlist warnings from before this branch.
- No cgo and no new dependency (new imports: math, slices, strconv, unicode/utf8).

## Not done or not verified
- No fuzzing. Windows and macOS not run.
- Package READMEs (gomarkdoc) not regenerated, same as earlier passes.

## Next
- engineer-senior: add the #450, #447 (plist) and #449 lines to the release notes, a DECISIONS line for #450, and the DecodeError.Key doc sentence. Then the lead can merge.
- engineer-lead: file F-1 (toml path copy, medium) and fix it like #440. Decide whether the yaml staleSimpleKeys CPU cost gets an issue. Retire or adjust the plist P8 repro.
