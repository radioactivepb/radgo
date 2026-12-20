# Security pass: older parsers and network code (radlib-go)

Auditor: engineer-security-auditor (Rad Engineering Team, library project), Fable 5.2.
Date: 2026-12-09 (US Central). Task: TASKS.md row 5 / B6.

Audited: radlib-go `main` at d0fd91a. `origin/main` moved to f4c5f4d while I
worked; `git diff --stat d0fd91a origin/main -- . ':!*.md'` is empty, so
every line number below holds on f4c5f4d too.

This pass complements the other team's `sec/v050-audit` (read in full at
abe07e9). It covers code older than v0.4.0 that their release-range audit
did not open. Nothing on main, on their branches or on any tag was changed.

## Overall risk: High

Two small-file memory blowups reach the process's memory limit with default
options (F1, F2), and the HTML parser has two denial-of-service shapes (F3,
F4). Three of the four already have fixes on the other team's unmerged
branches; F1 has no fix anywhere. No memory-safety, authentication,
path-traversal or secret-handling problem was found in the packages read.

| # | Severity | Package | What | Fix exists? |
|---|---|---|---|---|
| F1 | High | archive/sevenzip (reached by archive/extract) | 2.5 KB .7z makes `NewReader` allocate 1.7 GiB; about 40 KB can ask for about 28 GiB | No |
| F2 | High | image/webp | 1.9 KB animation makes `DecodeAll` hold 3.2 GiB; grows 80 MiB per 47 bytes | Yes, other team: `au/image-webp-exif` a4215b5 (unmerged) |
| F3 | Medium (High for a browser) | web/html | Tokenizer is quadratic: 350 KB of comment text takes about 35 s, 1.3 MB of attributes about 24 s | Yes, other team: `au/web-html-css` beefde1, 4ab3db6 (unmerged) |
| F4 | Medium | web/html | No depth limit: 10 MB of `<div>` then `Render` ends in an unrecoverable stack overflow | Yes, other team: `au/web-html-css` 2a1f842 (unmerged) |
| F5 | Low | image/webp, image/apng, image/gifanim | Default `MaxPixels` of 2^28 lets a 60-byte image ask for 1 to 2 GiB | No (design default) |
| F6 | Low | auth/jwt | `Parser.Required` accepts a claim whose value is JSON `null` | No |

## Findings

### F1 (High): archive/sevenzip header counts multiply a small file into gigabytes

- Where: `archive/sevenzip/header.go:109-122` (`count`), `:521`
  (`files := make([]fileInfo, n)`), `:346` (`make([]folder, n)`), and the
  packed-header path in `archive/sevenzip/reader.go:167-174`.
- What happens: `count(1)` accepts any element count up to the bytes left
  in the header (and up to 2^28). A `fileInfo` is about 104 bytes, so the
  file table costs about 100 times the header bytes that declare it, and
  the header may be padding. The header may itself be LZMA-packed, with an
  unpacked size of up to 1 GiB accepted, and zeros pack at several
  thousand to one. Together a few kilobytes of archive ask for gigabytes
  before a single entry is read.
- Reach: `sevenzip.NewReader`, and so `archive/extract.File` with default
  options: `extract.Options.MaxFiles` and `MaxBytes` apply only after
  `NewReader` returns. The Go runtime cannot recover from running out of
  memory; the process is killed.
- Evidence (linux/amd64, this container, test below):
  - plain header: 4 MiB file, 428 MiB allocated, `NewReader` returns
    `ErrFormat` after allocating;
  - packed header: **2,521-byte file, 1,777 MiB allocated** (16 Mi declared
    files). The cost is linear in the declared count, so the 2^28 cap is
    about 28 GiB from a file of about 40 KB. I did not run that size here
    (15 GiB machine).
- Confidence: high (measured).
- Fix (needs an API decision, so no fix branch from me): give the reader a
  file-count limit that fails closed, in the house style: an options
  struct with `MaxFiles` (zero means an exported `DefaultMaxFiles`), and
  have `archive/extract` pass its own `MaxFiles` down; cap the unpacked
  header far below 1 GiB by default (64 MiB is generous: 7-Zip's own
  headers for a million files are tens of MiB); apply the same limit to
  the folder and pack-stream counts. Tightening `count(1)` alone only
  halves the ratio, because a real file entry may spend as little as two
  bytes.
- Repro (any package that imports the module):

```go
func num32(v uint32) []byte { return []byte{0xF0, byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)} }

func TestSevenZPacked(t *testing.T) {
	n := uint32(16 << 20)
	hdr := append([]byte{0x01, 0x05}, num32(n)...) // Header, FilesInfo, count
	hdr = append(hdr, make([]byte, int(n)+8)...)
	var packed bytes.Buffer
	w, _ := lzma.NewRawWriter(&packed, nil, true)
	w.Write(hdr)
	w.Close()
	p := w.Props()
	props := []byte{byte((p.PB*5+p.LP)*9 + p.LC), 0, 0, 0, 0}
	binary.LittleEndian.PutUint32(props[1:], p.DictSize)

	eh := []byte{0x17, 0x06, 0x00, 0x01, 0x09} // EncodedHeader, PackInfo
	eh = append(eh, num32(uint32(packed.Len()))...)
	eh = append(eh, 0x00)
	eh = append(eh, 0x07, 0x0B, 0x01, 0x00, 0x01, 0x23, 0x03, 0x01, 0x01, 0x05) // one LZMA folder
	eh = append(eh, props...)
	eh = append(eh, 0x0C)
	eh = append(eh, num32(uint32(len(hdr)))...)
	eh = append(eh, 0x0A, 0x01)
	eh = binary.LittleEndian.AppendUint32(eh, crc32.ChecksumIEEE(hdr))
	eh = append(eh, 0x00, 0x00)

	sh := make([]byte, 32)
	copy(sh, []byte{'7', 'z', 0xBC, 0xAF, 0x27, 0x1C, 0, 4})
	binary.LittleEndian.PutUint64(sh[12:], uint64(packed.Len()))
	binary.LittleEndian.PutUint64(sh[20:], uint64(len(eh)))
	binary.LittleEndian.PutUint32(sh[28:], crc32.ChecksumIEEE(eh))
	binary.LittleEndian.PutUint32(sh[8:], crc32.ChecksumIEEE(sh[12:32]))
	data := append(append(sh, packed.Bytes()...), eh...)

	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	_, err := sevenzip.NewReader(bytes.NewReader(data), int64(len(data)), "")
	runtime.ReadMemStats(&m1)
	t.Logf("file %d bytes, err=%v, allocated %d MiB", len(data), err, (m1.TotalAlloc-m0.TotalAlloc)>>20)
	// d0fd91a: file 2521 bytes, err=sevenzip: not a valid 7z archive, allocated 1777 MiB
}
```

### F2 (High): image/webp DecodeAll has no limit across frames

- Where: `image/webp/webp.go:404-420` (`DecodeAll`).
- What happens: `MaxPixels` is checked per frame only. A lossless frame of
  one colour is 47 bytes at any size, and `DecodeAll` keeps every decoded
  frame. apng, gifanim and avif all bound the total; webp does not.
- Evidence: a 1,884-byte file with 40 frames of 4096 x 4096 leaves 3,200
  MiB of heap in use after `(&webp.Decoder{}).DecodeAll` (9 s). Each
  further 47 bytes adds 80 MiB; at the default limit a frame may be
  16384 x 16384 (1 GiB).
- Reach: any caller of `DecodeAll` on untrusted data (an animated image
  view, a browser). `Decode` and `DecodeImage` decode one frame and are
  not affected.
- Confidence: high (measured).
- Status of a fix: the other team's `au/image-webp-exif` (a4215b5 "bound
  the total frame area DecodeAll holds", branch head b02f575, 7 commits
  not on main) makes my test file fail with `webp: image too large`. I
  ran it against that head in a detached worktree and did not touch the
  branch. Per the two-team rule I wrote no fix. This finding closes when
  that branch is reviewed and merged.
- Repro, in short: a RIFF/WEBP file with a `VP8X` chunk (animation flag,
  4096 x 4096 canvas), an `ANIM` chunk, and 40 `ANMF` chunks each holding
  the same `VP8L` chunk: signature 0x2f, 14-bit width-1 and height-1, then
  bits `0 0 0` (no transform, colour cache or meta codes) and five
  one-symbol prefix codes. The full generator is in the auditor's probe
  files (`webp_test.go`), available on request.

### F3 (Medium; High for a browser): web/html tokenizer is quadratic

- Where: `web/html/token.go:948-951` (the comment state copies the whole
  comment so far into a new builder each time it is re-entered) and the
  `z.cur.Data += ...` appends at `:944-1044`; DOCTYPE name and identifiers
  at `:1086-1173`; processing-instruction text; and the duplicate-attribute
  scan at `:313-315` (linear per attribute, so quadratic per tag).
- Evidence (`Parser.ParseString`, four fuzz workers running beside it, so
  halve the times for an idle machine; each row is four times the input
  of the one before):

| Input | Size | Time | Growth for 4x input |
|---|---|---|---|
| `<!--` then `<!-` repeated | 351 KB | 35.6 s | 18.6x |
| `<!--` then `- ` repeated | 234 KB | 15.3 s | 15.1x |
| `<?` then `a?` repeated | 234 KB | 16.4 s | 18.6x |
| `<!DOCTYPE ` then `a` repeated | 117 KB | 3.8 s | 14.0x |
| one tag with 120,000 distinct attributes | 1.3 MB | 24.1 s | 23.3x |
| `<a><div>` repeated | 640 KB | 1.2 s | 12.0x |

  A 1 MB page of comment text holds a core for minutes, and
  `ParseString` takes no context, so the caller cannot cancel it.
- Confidence: high (measured).
- Status of a fix: the other team's `au/web-html-css` (beefde1, 4ab3db6,
  2a1f842; head 9f3890c, 10 commits not on main). Against that head the
  comment, processing-instruction, DOCTYPE, attribute and `<a><div>` rows take 2 ms, 5 ms, 2 ms, 113 ms and 67 ms. No fix written by
  me. Closes when that branch merges.

### F4 (Medium): web/html has no nesting limit; walking a deep tree overflows the stack

- Where: the tree builder never limits the stack of open elements
  (`web/html/parse.go`); `renderNode`/`renderChildren`
  (`web/html/render.go:62-106`), `Node.Text`, `Node.Clone`,
  `Node.Descendants` (`web/html/node.go:173-225`) and
  `selector.List.query` (`web/css/selector/html.go:149-155`) recurse once
  per level.
- Evidence: `html.Render(io.Discard, p.ParseString(strings.Repeat("<div>",
  2_000_000)))` (10 MB) ends with `fatal error: stack overflow` (`goroutine
  stack exceeds 1000000000-byte limit`). `renderNode` uses about 536 bytes
  a level, so about 1.9 million levels are needed on 64-bit; the 32-bit
  stack limit is 250 MB, so about a quarter of that there. `recover`
  cannot catch it.
- Why Medium: it needs about 10 MB of input and a call that walks the
  tree. Browsers avoid the whole class by capping depth at 512.
- Confidence: high (measured for `Render`; the other walkers by reading).
- Status of a fix: `au/web-html-css` 2a1f842 adds `Parser.MaxDepth`
  (default 512). My test passes against that head in 0.5 s. A negative
  `MaxDepth` removes the limit and brings the crash back; its doc comment
  says so ("only for trusted input"). No fix written by me.

### F5 (Low): 2^28-pixel defaults

- Where: `image/webp/webp.go:23`, `image/apng/apng.go:38`,
  `image/gifanim/gifanim.go:43` (`DefaultMaxPixels = 1 << 28`).
- A 60-byte lossless WebP of 16384 x 16384 passes the default limit and
  costs 1 GiB for the ARGB buffer plus 1 GiB for the NRGBA image through
  plain `image.Decode`. The limit is documented and the standard
  library's decoders have none at all, so this is a hardening note:
  image/avif chose 2^25, and the same default here would cap a still at
  about 256 MiB. Changing a default is a behaviour change for the lead to
  decide.

### F6 (Low): auth/jwt Required accepts a null claim

- Where: `auth/jwt/jwt.go` `members` and `Parser.validate`: `Required`
  tests only that the member name is present.
- `{"exp": null}` counts as having `exp` for `Required: []string{"exp"}`
  while `Claims.ExpiresAt` stays nil, so no expiry is enforced.
  `RequireExpiry` and `MaxAge` test the decoded value and are not
  affected, and only a holder of the signing key can mint such a token,
  so the impact is a misleading option, not a bypass by an outsider.
- By reading, not by test. Fix: treat a `null` value as absent in
  `members`, or document `Required` as "present, any value".

## Read and found sound

Close-read in full (non-test code):

- `net/websocket`: frame length high bit, mask direction, control frame
  size and fragmentation, RSV bits, close codes and UTF-8 are all checked;
  `MaxMessageSize` (32 MiB default) counts inflated bytes, so a deflate
  bomb is cut off; the handshake checks the accept key, the chosen
  subprotocol and the extension parameters on both sides; `SameOrigin` is
  the default origin check; response headers given to `Upgrade` cannot
  inject CR or LF.
- `net/cookiejar`: public-suffix and domain-match rules, host-only
  cookies, `__Host-`/`__Secure-` prefixes (also for nameless cookies),
  Secure-cookie overwrite protection, SameSite=None requires Secure,
  HttpOnly is closed to the API context, control characters refused,
  name+value and attribute sizes bounded, per-site and total eviction.
- `net/doh`: https required unless `AllowHTTP`, response capped at 64 KiB,
  the answer must match the question name and type, cache bounded, alias
  and CNAME chains bounded.
- `auth/jwt`: algorithm allow-list is mandatory, compact form only,
  duplicate and case-variant claim names refused, encrypted-only tokens
  refused unless asked for. Only F6.
- `archive/zipx`: AES entries verify the password in constant time and
  the HMAC before reporting a clean EOF; output is cut at the declared
  size; the PPMd model is at most 256 MiB by format.
- `archive/squashfs` is a writer only: no untrusted input.

Checked by targeted reading and probes, not line by line:

- `compress/lzma`, `xz`, `ppmd`, `lz4`, `snappy`, `brotli`, `bzip2`,
  `deflate64`: dictionary and block buffers grow with real output or are
  capped by the format; PPMd refuses models over 1 GiB on 32-bit.
- `image/avif`, `apng`, `gifanim`, `icc`, `svg`, `xmp`: pixel, total-frame,
  node and nesting limits are present and computed in 64 bits.
- Deep nesting (2 million levels): `web/css` blocks, functions and
  selectors, `encoding/yaml` flow and block collections, `image/svg`,
  `image/xmp` all return an error or finish; only web/html fails (F4).
- Linear-time probes (4x input, 70 patterns): `web/css`, CSS selectors,
  `encoding/yaml`, `image/svg`, `image/xmp` showed no superlinear case.

Skipped because `sec/v050-audit` covers them: doc/pdf, cad/dxf,
net/http3, net/httpcache, web/origin, archive/extract (its own code),
auth/webauthn, compress/zstd, encoding/plist, app/build, crypto/pkcs12,
doc/markdown, media/matroska.

Relied on earlier close reads (review-state notes, through 875d260) and on
fuzzing only: auth/jose, font/sfnt, font/shape, font/woff, font/color,
doc/docx, doc/xlsx, image/exif, image/iptc, image/jpegmeta. These were not
read line by line in this pass and are not marked safe by it.

## Tool runs

All on linux/amd64 in a cloud container, Go 1.24.7, radlib-go d0fd91a.

- `go vet ./...`: exit 0, no output.
- `go test -count=1 -race` over net/http3, net/httpcache, net/cookiejar,
  net/doh, net/websocket, encoding/yaml, cad/dxf, font/..., image/...,
  doc/..., compress/zstd, archive/..., web/..., auth/...: 53 packages ok,
  2 failed, both timing budgets and not races:
  - `doc/markdown` `TestPathological` ("deeply nested lists: took 10.9 s");
    already TASKS.md B10.
  - `web/css` `TestLinearBlocks` (five inputs at 3.8 to 5.4 s against a 3 s
    budget). New; not in TASKS.md.
  Both pass without `-race` (4.9 s and 1.2 s) and both still fail under
  `-race` when run alone on an idle machine. No data race was reported
  anywhere.
- `govulncheck ./...`: not run to completion. The tool installed, but the
  sandbox refuses `vuln.go.dev` (HTTP 403 from the egress proxy), so the
  vulnerability database could not be fetched.
- Fuzz smoke: 55 targets, 30 s each, 4 workers, no failure: websocket 1,
  cookiejar 1, dnsmsg 1, yaml 1, html 1, css 2 (top package only),
  sri 1, jose 3, webp 1, avif 1, exif 2, jpegmeta 2, icc 1, xmp 1, iptc 1,
  apng 1, gifanim 1, svg 2, sfnt 15, woff 2, font/color 1, shape 8,
  docx 2, xlsx 2, sevenzip 1. Thirty seconds is a smoke run, not
  coverage, and fuzzing does not see F1 to F4: none of them panics
  within a fuzz worker's limits.
- Probes for F1 to F4 and for the "found sound" depth and timing claims
  ran from a scratch module outside the repository with a `replace`
  directive; nothing was written into the clone.

## Records

- Dependencies: `go.mod` requires nothing and there is no `go.sum`; the
  module depends on the Go standard library only. Nothing to list for
  licences beyond Go's own BSD licence.
- Secrets: every added line of every commit on every remote branch (935
  commits, `git log --all -p`) was searched for private-key headers, AWS,
  GitHub, GitLab and Slack key shapes, JWTs, URLs carrying a password,
  quoted `token|secret|password|api key` assignments, and the live
  `RADON_GIT_TOKEN` value. The live token does not appear. Hits are test
  fixtures only: key files under `net/ssh/testdata/` and
  `crypto/pkcs8/example_test.go`, the RFC 7519 sample token in auth tests,
  and `user:pass@example` URLs in URL-parser test data. The SSH test keys
  must never be used outside tests.
- Provenance and licensing of older code were not re-audited in this pass.

## Not done or not verified

- Not read line by line: the packages listed under "relied on earlier
  close reads and on fuzzing only", and `web/css` beyond probes.
- radui-go was not in this brief and was not opened.
- 386, arm64 and darwin builds were not run by me in this pass.
- F1 at its 2^28 cap and F4's walkers other than `Render` are by
  arithmetic and reading, as marked.
- F6 is by reading.
- `govulncheck` (see above).

## Next

- Lead: assign F1 (archive/sevenzip limits; needs an options API sketch
  first). No other branch touches `archive/sevenzip` (checked with
  `git diff --name-only origin/main...<branch>` over every remote branch).
- Lead: F2, F3 and F4 are fixed on the other team's `au/image-webp-exif`
  and `au/web-html-css`. They close when those branches merge; ask the
  other team, or note the dependency in TASKS.md. I re-check each on main
  once merged.
- Lead: decide F5 (defaults) and F6 (doc or one-line fix).
- QA: `web/css` `TestLinearBlocks` fails the `-race` merge gate on main,
  as `doc/markdown` `TestPathological` (B10) does.
