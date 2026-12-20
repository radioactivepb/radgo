# Bug hunt findings: crypto/, auth/, encoding/ (worktree wt-4, main @ 25ea1cab)

Test code for CONFIRMED findings lives in `zz_bughunt_test.go` in each package dir of /root/work/wt-4.

### encoding/sqlite: shared cells and overflow chains give quadratic scan work from a small file
- Package/file:line: encoding/sqlite/btree.go:111-118 (cellOff, no uniqueness check), 160-186 (overflow chain followed per cell), 219-245 (walk)
- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: The package doc promises a hostile file cannot cause unbounded work ("a B-tree page may be visited once per scan"), but only B-tree pages are tracked. Every cell pointer on a leaf page may point at the same cell, and every cell may point at the same overflow chain; each one copies the whole chain again (payload up to PageCount*PageSize). Work is leaves x cells-per-leaf x file size: a 521 KB file makes Table.Scan (and Count, Rows) copy 4.47 GB in 28.6 s; growing the file grows it quadratically.
- Repro: `encoding/sqlite/zz_bughunt_test.go`, `TestBughuntSharedOverflowAmplification` (builder `bhSharedOverflowDB(leaves, ncell, m)`: interior root, `leaves` leaf pages whose 220 cell pointers all point at one cell, whose payload overflows into one shared chain of m pages).
  `go test -count=1 -run TestBughunt -v ./encoding/sqlite`
  With (10,220,200): `file 108544 bytes ... returned 223597000 bytes (2060x) in 1.07s`. With (40,220,1000): `file 533504 bytes ... returned 4470708000 bytes (8380x) in 28.6s`.
- Suggested fix: Track overflow pages in the walker's visited set (an overflow page used twice in one scan is corruption, as SQLite's integrity_check says), and reject duplicate or overlapping cell offsets on a page (or keep a per-scan budget of payload bytes copied relative to the file size).

### crypto/ocsp: expired responses (nextUpdate in the past) are accepted as Good
- Package/file:line: crypto/ocsp/ocsp.go:252-291 (ParseResponseForCert result), doc quick start lines 4-12
- Severity: medium
- Labels: security
- Status: CONFIRMED (test)
- What is wrong: ParseResponseForCert checks the signature and the responder certificate's validity period (with timeNow), but never compares the response's thisUpdate/nextUpdate with the current time (RFC 6960 3.2 items 4-5 require it). The package doc's quick start treats `resp.Status == ocsp.Good` as "the certificate is not revoked" with no freshness check, so a caller following it accepts a captured "good" response replayed years later, after the certificate was revoked (the classic stapling replay).
- Repro: `crypto/ocsp/zz_bughunt_test.go`, `TestBughuntStaleResponseAccepted`: testdata/good.ocsp (CA-signed, nextUpdate 2026-12-07) parsed with timeNow = 2036-01-01.
  `go test -count=1 -run TestBughunt -v ./crypto/ocsp` -> `expired response (nextUpdate 2026-12-07 06:55:18 +0000 UTC) accepted as Good at 2036-01-01 00:00:00 +0000 UTC`
- Suggested fix: Reject (or return a distinct ErrExpired/ErrNotYetValid for) responses with thisUpdate after now+skew or nextUpdate before now-skew, using timeNow; or at least make the doc's quick start check NextUpdate/ThisUpdate.

### encoding/cbor: DecOptions.StringMaps re-scans every nested map's subtree (depth x size CPU)
- Package/file:line: encoding/cbor/decode.go:855-858 (any, majorMap with StringMaps) and 948-959 (allTextKeys -> itemEnd -> wellFormed)
- Severity: low
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: With StringMaps set, decoding each map into `any` first calls allTextKeys, which walks every key and value of that map with itemEnd; itemEnd runs wellFormed over the whole value, re-validating the UTF-8 of every text string beneath it. For maps nested N deep, the innermost data is re-scanned N times, so work is depth x input size (up to 512x at the default MaxDepth, 10,000x with a negative MaxDepth) instead of linear. A 4 MiB input with 500 nested one-entry maps and a 4 MiB non-ASCII string takes 3.8 s instead of 63 ms; at the stream Decoder's default 64 MiB item size it is about a minute per item.
- Repro: `encoding/cbor/zz_bughunt_test.go`, `TestBughuntStringMapsRescan`.
  `go test -count=1 -run TestBughunt -v ./encoding/cbor` -> `input 4195809 bytes: plain 63.39476ms, StringMaps 3.848289406s (61x)` / `StringMaps decode is 54x slower than plain decode for 500 nesting levels`
- Suggested fix: Decide string-keyness without re-walking values: decode into map[any]any first and convert to map[string]any if every key turned out to be a string, or have allTextKeys skip values with a cheap skip that does not re-validate (the input was already checked once by wellFormed in Unmarshal).

### encoding/ini: Quotes + InlineComments parse a line of quote characters in quadratic time
- Package/file:line: encoding/ini/ini.go stripComment (the `(c == '"' || c == '\'') && p.afterDelimiter(line[:i])` test) and afterDelimiter (`strings.IndexAny(s, p.delims)`)
- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: With Options.Quotes and Options.InlineComments, stripComment calls afterDelimiter(line[:i]) for every quote character that does not open a quoted value. On a line with no delimiter, afterDelimiter's IndexAny scans the whole prefix each time, so a line of n quote characters costs O(n^2): 50 KB takes 1.2 s, 100 KB 4.1 s, so a 1 MB file would take several minutes.
- Repro: `encoding/ini/zz_bughunt_test.go`, `TestBughuntQuoteQuadratic` (input: `bytes.Repeat([]byte("'"), n)`, Options{Quotes: true, InlineComments: true}).
  `go test -count=1 -run TestBughunt -v ./encoding/ini` -> `50000 bytes: 1.19806758s`, `100000 bytes: 4.109027174s`
- Suggested fix: Find the line's first delimiter once before the loop and test "i > delimIdx and only blanks between delimIdx+1 and i" (track whether a non-blank was seen after the delimiter), making the scan linear.
- Note (nit, same file): the comment above `const maxKeys` (ini.go ~134) describes a `maxLine` that does not exist.

### encoding/ini: Marshal with Options.Quotes writes invalid UTF-8 that Parse then refuses
- Package/file:line: encoding/ini/marshal.go encodeValue (first `if`: `!utf8.ValidString(s) || strings.ContainsRune(s, 0) && !w.o.Quotes`)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: encodeValue rejects invalid UTF-8 only when Quotes is off; with Quotes on it falls through and writes the bytes as they are (plainOK is true for them), but Parse rejects any file that is not valid UTF-8. So Marshal succeeds and produces a file that Unmarshal with the same Options cannot read, contrary to the Marshal doc (values the dialect cannot represent are quoted, or an error). The quoted form has no escape for arbitrary bytes, so the value cannot be represented at all.
- Repro: `encoding/ini/zz_bughunt_test.go`, `TestBughuntMarshalInvalidUTF8`.
  `go test -count=1 -run TestBughuntMarshal -v ./encoding/ini` -> `Marshal output "A = x\xffy\n" does not parse: ini: line 1: invalid UTF-8`
- Suggested fix: Return the "cannot be written" error for invalid UTF-8 whatever Quotes says (keep the Quotes exception for NUL only, which has `\0`).

### encoding/toml: each key under a deep table header re-walks the whole header path (depth x keys CPU)
- Package/file:line: encoding/toml/parse.go keyValue (~lines 410-470: `abs := make(...)`/append of p.header, `p.flags.is(parent, ...)`, `p.nest(p.root, parent, true)`)
- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: For every `key = value` line, keyValue copies the current header path into a new slice, looks the parent up in the flags tree and walks p.root along the whole path again. With a header nested to the 1000-level limit (`[a.a.a....]`, 2 KB) followed by many short keys, each 6-byte line costs ~1000 map lookups plus a 16 KB allocation: an 890 KB document takes 5.3 s instead of 0.2 s for the same keys under a one-level header (25x). At Decoder's DefaultMaxBytes (32 MiB), which exists to bound hostile input, that is roughly three minutes of CPU.
- Repro: `encoding/toml/zz_bughunt_test.go`, `TestBughuntDeepHeaderKeys`.
  `go test -count=1 -run TestBughunt -v ./encoding/toml` -> `depth 1: 888894 bytes in 206.759321ms; depth 999: 890890 bytes in 5.265441418s (25x)`. Profile: 74% in (*parser).keyValue (map lookups in nest/flagNode.is).
- Suggested fix: Cache the resolved header table and its flags node when the header is parsed (p.header is fixed until the next header), and resolve only the key's own dotted part per line; build `abs` only on the error paths.

### encoding/yaml: Marshal writes a map key "<<" plain, so it reads back as a merge key (data silently changed)
- Package/file:line: encoding/yaml/encode.go (scalar style choice for mapping keys; nothing in encode.go handles "<<"); read side: decode.go pairs() treats a plain untagged "<<" key as a merge
- Severity: medium
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: The decoder treats a plain, untagged `<<` key as a merge key, but the encoder does not quote a string key "<<". Marshal(map{"<<": map{"a": "1"}, "b": "2"}) produces `<<:\n  a: '1'\nb: '2'\n`, which Unmarshal reads back as {"a": "1", "b": "2"}: the key is gone and its entries are merged into the parent, with no error. With a non-mapping value the output does not parse at all ("map merge requires a mapping"). Any program that round-trips user-supplied keys (config editors, map[string]any passthrough) is affected.
- Repro: `encoding/yaml/zz_bughunt_test.go`, `TestBughuntMergeKeyMarshal` (a randomized Marshal/Unmarshal round trip of short strings found it).
  `go test -count=1 -run TestBughunt -v ./encoding/yaml` -> `key "<<" lost in round trip: "<<:\n  a: '1'\nb: '2'\n" read back as map[string]interface {}{"a":"1", "b":"2"}`; earlier: `"<<": Marshal output "<<: <<\nl:\n  - <<\n" does not parse: yaml: line 1, column 5: map merge requires a mapping or a sequence of mappings`
- Suggested fix: In the encoder's plain-scalar check, never write the string `<<` plain (quote it as `'<<'`), at least in key position; the decoder already treats a quoted `<<` as an ordinary key.

### encoding/ini: Marshal silently drops blanks at the end of the first line of a multi-line value
- Package/file:line: encoding/ini/marshal.go plainOK (the per-line trailing-blank check is guarded by `i > 0`)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: plainOK rejects a trailing blank on the value's last character and on continuation lines, but not at the end of the first line of a multi-line value. Parse trims every line, so a value such as "a \nb" (or "x\t\ny") is written plain as `K = a \n  b` and reads back as "a\nb" with no error, with or without Options.Quotes; the Marshal doc promises such values are quoted (Quotes) or an error. Found by a randomized Marshal/Unmarshal round trip (8 of the first 10 failures were this case).
- Repro: `encoding/ini/zz_bughunt_test.go`, `TestBughuntMultilineTrailingBlank`.
  `go test -count=1 -run TestBughuntMultiline -v ./encoding/ini` -> `Quotes=false: "a \nb" written as "K = a \n  b\n" reads back as "a\nb"` and the same for `Quotes=true`.
- Suggested fix: Drop the `i > 0` condition from the trailing-blank check in plainOK (check every line), so these values go to the quoted path or the error.

## Coverage

Read closely:
- encoding/sqlite: btree.go, db.go, record.go, wal.go, schema.go, sqlparse.go (tokenizer, PRIMARY KEY handling)
- auth/jwt: jwt.go
- auth/jose: jws.go, sigalg.go, header.go (decode, crit), jwe.go (content algs, Decrypt, unwrapCEK, parse), jwk.go (keyFromMembers, ParseKeySet)
- auth/webauthn: authdata.go, webauthn.go (client data, assertion, registration, trust), attestation.go (formats other than TPM internals)
- auth/oidc: oidc.go (Verify, RemoteKeySet concurrency, HalfHash, UserInfo)
- auth/oauth2: loopback.go, metadata.go, Transport/ParseRedirect in oauth2.go
- crypto/cose, crypto/ocsp, crypto/minisign, crypto/pkcs12 (pkcs12.go), crypto/pkcs8, crypto/scrypt, crypto/blake2b, crypto/md4, crypto/chacha20poly1305 (also differential-tested 3000 random AEAD and Poly1305 vectors against Python `cryptography`: all matched)
- encoding/ini: ini.go, marshal.go writer (plus a randomized Marshal/Unmarshal round trip)
- encoding/desktopentry: desktopentry.go (plus a randomized Set/Bytes/Parse round trip: no failures)
- encoding/vcard: decode.go, encode.go
- encoding/cbor: decode.go (wellFormed, decodeState, any, array, StringMaps)
- encoding/toml: parse.go table/key handling, encode.go values (plus a randomized round trip of keys and strings: no failures)
- encoding/yaml: alias budget and merge handling in decode.go (plus a randomized Marshal/Unmarshal round trip of short strings, which found the "<<" bug)
- encoding/urilist: FilePath / filePath / uncHost

Skimmed:
- encoding/plist (binary.go decoder budgets, xml.go text handling), auth/oauth2 oauth2.go token/refresh paths and device.go, auth/webauthn TPM parsing, crypto/pkcs12 rc2.go, encoding/cbor encode.go/stream.go/diag.go, encoding/yaml scanner/parser (no close read), encoding/toml decode.go/metadata.go

Not reached:
- encoding/yaml scanner.go/parser.go/encode.go in detail, encoding/cbor fields.go, encoding/toml record.go/fields.go, encoding/vcard vcard.go, encoding/desktopentry entry.go, auth/jose keys.go, auth/oauth2 device.go in detail

Checked and dropped (not bugs): minisign's scrypt cost guard (logN <= 24) looked like it let a key file ask for 16 GiB, but crypto/scrypt itself refuses N > 2^21 at r = 8, so the documented 1 GiB cap holds. Preallocating the cbor array's slice from its count was not worse than appending, since the input was already validated as well-formed.
