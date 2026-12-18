# REPORT-3-FMT: final pre-2.0 bug hunt, area FMT

- **Status:** Done
- **Role and task:** reviewer and security auditor (model Fable 5.2, `claude-fable-5-2`); bug hunt in radlib-go v2 @ 7d956050 for `encoding/ doc/ image/ font/ media/ video/ compress/ archive/ cad/`.
- **Verdict:** Changes required. Overall risk: **High** (two silent wrong-output bugs in decoders).
- **Result:** 7 confirmed bugs, each with a failing repro test: 2 high (FMT-3, FMT-4), 2 medium (FMT-5, FMT-7), 3 low (FMT-1, FMT-2, FMT-6). No crash, hang, race or unbounded allocation found on untrusted input. The earlier fixes re-checked in this area hold (sqlite F-5/F-6, sixel #332, ics #331).
- **Platform:** linux/amd64 container, go1.26.12. Not run: 386, Windows, macOS, `-race`.
- **Method:** differential tests against reference implementations (dav1d, libaom, SVT-AV1, rav1e, ffmpeg/ffprobe 6.1, libwebp and libavif through PIL, xz, py7zr, pyzipper, brotli, zstandard, lz4, cramjam, inflate64, pyppmd, cbor2, ruamel.yaml, plistlib, fontTools, HarfBuzz, ezdxf, LibreOffice, pdftotext), truncation and bit-flip mutation, the existing fuzz targets, and close reading of the parts listed below.
- **Next:** engineer-lead assigns fixes (FMT-3 and FMT-4 are one-line changes and should land before 2.0); the reviewer re-checks each fix with the repro tests.

Repro tests: `repro-tests/radlib-go/<pkg>/zz_fable3_fmt_test.go` for `compress/deflate64`, `video/av1`, `media/mp4`, `archive/sevenzip`, `archive/zipx`, `font/shape`. All fail on 7d956050; `gofmt` and `go vet` clean. Run with:

```
GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run Fable3 ./compress/deflate64 ./video/av1 ./media/mp4 ./archive/sevenzip ./archive/zipx ./font/shape
```

Harness sources (Go tests and Python generators, need the reference tools) are in `harness3-fmt/`.

## Confirmed findings

### FMT-1 (low) font/shape: Tamil vowel constraint is missing (U+0B85 + U+0BC2 gets no dotted circle), generator drops single-`if` scripts

- **Repo:** radlib-go
- **Severity:** low
- **Labels:** bug
- **Where:** `font/shape/syllabic_tables.go:1904` (`"Taml": {}`), generator `font/shape/genmachines.go` (vowel constraint parser, about :315-350)
- **What is wrong:** HarfBuzz `hb-ot-shaper-vowel-constraints.cc` has one rule for Tamil: U+0B85 followed by U+0BC2 gets a dotted circle between them. The generated table for `Taml` is empty, because the generator only understands the `switch` form of the upstream source and Tamil uses a single `if`.
- **Trigger:** Shape the text U+0B85 U+0BC2 with script `Taml` and a font that supports Tamil.
- **Impact:** Output differs from HarfBuzz (2 glyphs instead of 3). The package promises HarfBuzz-identical output. Rare sequence (it is the confusable spelling of U+0B86), so low.
- **Suggested fix:** Add `0x0B85: {second: []rune{0x0BC2}}` to the Tamil entry and teach `genmachines.go` the single-`if` form so the next regeneration keeps it.
- **Note:** Only the first two tests in the file belong to this finding. The Oriya control case inside the first test passes.
- **Evidence:** `repro-tests/radlib-go/font/shape/zz_fable3_fmt_test.go`

```
$ go test -count=1 -run Fable3 ./font/shape
--- FAIL: TestFable3TamilVowelConstraint (0.00s)
    zz_fable3_fmt_test.go:37: Taml U+0B85 U+0BC2: got [U+0B85 U+0BC2], want a dotted circle (U+25CC) between them
--- FAIL: TestFable3TamilVowelConstraintFreeSans (0.00s)
    zz_fable3_fmt_test.go:54: 2 glyphs, HarfBuzz gives 3 (letter, dotted circle, vowel sign)
--- FAIL: TestFable3BitmapFontVerticalOrigin (0.01s)
    zz_fable3_fmt_test.go:80: U+1F600: y offset -1200, HarfBuzz gives -1895
    zz_fable3_fmt_test.go:80: U+0041: y offset -1200, HarfBuzz gives -1900
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/font/shape	0.011s
FAIL
```

### FMT-2 (low) font/shape: vertical origin is wrong for fonts without glyf outlines (CBDT/sbix colour fonts) in vertical text

- **Repo:** radlib-go
- **Severity:** low
- **Labels:** bug
- **Where:** `font/shape/font.go:314-317` (vertical origin fallback) and `extents()` at `font/shape/font.go:326` onward
- **What is wrong:** `extents()` reports success with an all-zero box for fonts that have no `glyf` data (bitmap colour fonts). The vertical origin fallback then computes `(ascender-descender)/2` from that zero box instead of taking the bitmap extents (HarfBuzz reads CBDT/sbix extents) or falling back to the ascender.
- **Trigger:** Shape any text top-to-bottom with NotoColorEmoji (CBDT, no vmtx/VORG).
- **Impact:** Every glyph is placed about 700 units off (y offset -1200; HarfBuzz gives -1895 for U+1F600 and -1900 for "A"). Emoji in vertical text sit at the wrong height.
- **Suggested fix:** Return `false` from `extents()` when no outline source has the glyph, and read CBDT/sbix glyph metrics for the extents as HarfBuzz does.
- **Note:** Test `TestFable3BitmapFontVerticalOrigin`; it skips when the system has no NotoColorEmoji.
- **Evidence:** `repro-tests/radlib-go/font/shape/zz_fable3_fmt_test.go`

```
$ go test -count=1 -run Fable3 ./font/shape
--- FAIL: TestFable3TamilVowelConstraint (0.00s)
    zz_fable3_fmt_test.go:37: Taml U+0B85 U+0BC2: got [U+0B85 U+0BC2], want a dotted circle (U+25CC) between them
--- FAIL: TestFable3TamilVowelConstraintFreeSans (0.00s)
    zz_fable3_fmt_test.go:54: 2 glyphs, HarfBuzz gives 3 (letter, dotted circle, vowel sign)
--- FAIL: TestFable3BitmapFontVerticalOrigin (0.01s)
    zz_fable3_fmt_test.go:80: U+1F600: y offset -1200, HarfBuzz gives -1895
    zz_fable3_fmt_test.go:80: U+0041: y offset -1200, HarfBuzz gives -1900
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/font/shape	0.011s
FAIL
```

### FMT-3 (high) compress/deflate64: Reader silently drops a pending long match when it refills (data loss, nil error)

- **Repo:** radlib-go
- **Severity:** high
- **Labels:** bug
- **Where:** `compress/deflate64/inflate.go:896` (`Reader.fill`)
- **What is wrong:** `huffman()` can return with a match half done (`f.pendLen > 0`) when the output window has no room for all of it. `Reader.fill` then loops on `for f.outPos == z.readPos && len(f.out)-f.outPos >= maxMatch*2 { f.step() ... }` and calls `step()` again without finishing the pending match, so the rest of the match is never written. `Decode` (one shot) is not affected.
- **Trigger:** Any Deflate64 stream with long matches when (a) the source returns data in small pieces (network, pipe, `iotest.OneByteReader`), or (b) a long match straddles the 64 KiB input buffer edge while the output buffer is more than two thirds full. Both happen with ordinary files.
- **Impact:** Decoded output is shorter than the real data and `Read` returns `io.EOF` with no error. Used by `archive/zipx` (method 9; the ZIP CRC catches it there, so the user gets a checksum error on a good archive) and by `archive/sevenzip` (`reader.go:569`; caught only if the archive stores a CRC).
- **Suggested fix:** Add `f.pendLen == 0 &&` to the loop condition at :896 (or finish the pending match at the top of the loop). Verified locally: package tests pass and all 3 read modes of my Deflate64 corpus match the reference decoder.
- **Evidence:** `repro-tests/radlib-go/compress/deflate64/zz_fable3_fmt_test.go`

```
$ go test -count=1 -run Fable3 ./compress/deflate64
--- FAIL: TestFable3LongMatchLostWhenInputTrickles (0.00s)
    zz_fable3_fmt_test.go:57: Reader over a trickling source gave 131077 bytes, Decode gave 262153
--- FAIL: TestFable3LongMatchLostAtInputBufferEdge (0.00s)
    zz_fable3_fmt_test.go:91: Reader gave 189324 bytes, Decode gave 254862
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/compress/deflate64	0.008s
FAIL
```

### FMT-4 (high) video/av1: frame id length is one bit too long, every stream with frame_id_numbers_present_flag fails or decodes wrong

- **Repo:** radlib-go
- **Severity:** high
- **Labels:** bug
- **Where:** `video/av1/header.go:399` (fields set at `header.go:157-158`)
- **What is wrong:** The sequence header parser already stores `delta_frame_id_length_minus_2 + 2` and `additional_frame_id_length_minus_1 + 1`. The frame header then computes `idLen = s.additionalFrameIDLen + s.deltaFrameIDLen + 1`. The spec says `idLen = additional_frame_id_length_minus_1 + delta_frame_id_length_minus_2 + 3`, which is the plain sum of the two stored values. The extra bit shifts every later field of the frame header.
- **Trigger:** Any AV1 stream with `frame_id_numbers_present_flag = 1`, for example libaom with `error-resilient=1` (common for WebRTC and low-latency streaming).
- **Impact:** Decode fails ("tile group out of order", "truncated data") or returns wrong pixels with no error. The repro stream decodes to the same picture in dav1d and libaom and to a different one here.
- **Suggested fix:** Drop the `+ 1` at `header.go:399`. Verified locally: bit-exact with dav1d on all error-resilient clips, no change on about 420 other clips.
- **Evidence:** `repro-tests/radlib-go/video/av1/zz_fable3_fmt_test.go`

```
$ go test -count=1 -run Fable3 ./video/av1
--- FAIL: TestFable3FrameIDNumbers (0.00s)
    zz_fable3_fmt_test.go:26: 2 frames, 768 bytes: output differs from dav1d and libaom
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/video/av1	0.003s
FAIL
```

### FMT-5 (medium) media/mp4: second and later track fragments use the wrong data base when tfhd has no base-data-offset and no default-base-is-moof

- **Repo:** radlib-go
- **Severity:** medium
- **Labels:** bug
- **Where:** `media/mp4/reader.go:785` (`parseMoof`)
- **What is wrong:** `parseMoof` sets `base := moofStart` for every `traf`. ISO 14496-12 8.8.7 says: when `tfhd` has neither base-data-offset (flag 0x1) nor default-base-is-moof (0x20000), the first `traf` is relative to the `moof` start and every later `traf` starts where the data of the previous one ended.
- **Trigger:** Fragmented files written with ffmpeg `-movflags frag_keyframe+omit_tfhd_offset` (and old ISML/Smooth Streaming writers) with two or more tracks.
- **Impact:** Packets of the second and later tracks contain bytes of the `moof` box instead of the samples (wrong data, no error). In streaming mode those packets are dropped silently.
- **Suggested fix:** Keep the end offset of the previous `traf` data (`prevEnd`) and use it as the base when `fl&0x20001 == 0` and this is not the first `traf`. Verified locally: mp4 tests pass and the corpus mismatches are gone.
- **Evidence:** `repro-tests/radlib-go/media/mp4/zz_fable3_fmt_test.go`

```
$ go test -count=1 -run Fable3 ./media/mp4
--- FAIL: TestFable3SecondTrafBase (0.00s)
    zz_fable3_fmt_test.go:76: stream=false track 2: 160 bytes with CRC 37e0b759, want 1e5535cc
    zz_fable3_fmt_test.go:80: stream=true: 1 packets, want 2
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/media/mp4	0.002s
FAIL
```

### FMT-6 (low) archive/sevenzip: PPMd coder with more than 5 property bytes is rejected (all py7zr PPMd archives fail to open)

- **Repo:** radlib-go
- **Severity:** low
- **Labels:** bug
- **Where:** `archive/sevenzip/reader.go:613` and `compress/ppmd/decode.go:230`
- **What is wrong:** Both places require exactly 5 property bytes. 7-Zip accepts 5 or more (`PpmdDecoder.cpp`: `if (size < 5) return E_INVALIDARG`) and py7zr writes 7 bytes (order, memory size, two zero bytes).
- **Trigger:** Open any 7z archive that py7zr wrote with PPMd.
- **Impact:** `sevenzip: not a valid 7z archive` for a valid archive that 7-Zip opens.
- **Suggested fix:** Check `len(c.props) < 5` and pass `c.props[:5]` on. Verified locally.
- **Evidence:** `repro-tests/radlib-go/archive/sevenzip/zz_fable3_fmt_test.go`

```
$ go test -count=1 -run Fable3 ./archive/sevenzip
--- FAIL: TestFable3PPMdSevenByteProps (0.00s)
    zz_fable3_fmt_test.go:27: Open: sevenzip: not a valid 7z archive
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/archive/sevenzip	0.002s
FAIL
```

### FMT-7 (medium) archive/zipx: CreateEncrypted loses the UTF-8 name flag and the modification time

- **Repo:** radlib-go
- **Severity:** medium
- **Labels:** bug
- **Where:** `archive/zipx/crypto.go:315` (`w.CreateRaw(fh)`)
- **What is wrong:** `CreateEncrypted` writes the header with `zip.Writer.CreateRaw`. Unlike `CreateHeader`, `CreateRaw` does not set general purpose bit 11 for non-ASCII names and does not turn `FileHeader.Modified` into the DOS date/time fields and the extended timestamp extra field.
- **Trigger:** Create an encrypted entry with a non-ASCII name, or with `Modified` set.
- **Impact:** Other tools (and Go itself: `NonUTF8` is true) read the name as CP437, for example `secret-é.txt` becomes `secret-├⌐.txt`. The modification time reads back as 1979-11-30. Plain `Create`/`CreateHeader` entries in the same archive are fine, so one archive ends up with mixed encodings.
- **Suggested fix:** Before `CreateRaw`: when the name or comment is not ASCII and is valid UTF-8 set `fh.Flags |= 0x800`; fill `ModifiedDate`/`ModifiedTime` from `Modified` and append the 0x5455 extended timestamp extra field, as `archive/zip` does in `CreateHeader`.
- **Evidence:** `repro-tests/radlib-go/archive/zipx/zz_fable3_fmt_test.go`

```
$ go test -count=1 -run Fable3 ./archive/zipx
--- FAIL: TestFable3EncryptedNameUTF8Flag (0.00s)
    zz_fable3_fmt_test.go:39: "secret-é.txt": flags 0x9, NonUTF8 true: the UTF-8 name flag is not set
--- FAIL: TestFable3EncryptedModTime (0.00s)
    zz_fable3_fmt_test.go:62: Modified read back as 1979-11-30 00:00:00 +0000 UTC, want 2026-12-17 10:30:00 +0000 UTC
FAIL
FAIL	git.radon.win/radon/radlib-go/v2/archive/zipx	0.005s
FAIL
```

## Suspected, not confirmed (not in the JSON)

1. **media/mp4 `Track.Duration` for half-fragmented files** (`media/mp4/reader.go:411`): for files written by ffmpeg with `-frag_duration` and without `empty_moov`, the duration comes from `mdhd` only (covers the samples in `moov`), so a 1.0 s track reports 0.107 s. No repro test written. Settle by adding the fragment durations (or `mehd`) when `mvex` is present.
2. **cad/dxf writer does not escape `^` and `%%` in TEXT values**: `^I` written by radlib is read back as a TAB by ezdxf (caret notation), `%%d` and similar become special characters in AutoCAD. Round trip through radlib itself is fine. Settle by checking against AutoCAD or ODA behaviour.
3. **image/avif, odd width with 4:2:0 or 4:2:2**: the last column differs from libavif by up to 17/255 (chroma upsampling at the right edge). Not normative; all other columns are within 4/255 for 8, 10 and 12 bit, limited and full range, identity matrix included.
4. **image/webp animation**: blended frames differ from libwebp by at most 1/255 (rounding in alpha blend). Not normative.

## Checks that found nothing

- Compression decoders against reference encoders: 1,860 files (brotli, zstd, lz4 frame and block, snappy, xz, lzma, bzip2, deflate64, ppmd7/8, bcj filters) in 3 read modes (one shot, 1 byte reads, random sizes). Clean apart from FMT-3. Encoders against reference decoders: 900 cases, 0 bad. Truncation and bit flips: errors or checksum failures, no panic, no hang. xz CLI: 50 files (all filter chains, checks, multi-stream, padding) pass.
- AV1: about 420 clips from libaom, SVT-AV1 and rav1e (8/10/12 bit, 4:2:0/4:2:2/4:4:4/mono, tiles, film grain, reference scaling, superres, intra block copy, lossless, quantiser matrices, error resilient) are bit-exact with dav1d once FMT-4 is fixed locally.
- Images: WebP still 290 files bit-exact; AVIF 60 extra files at 8/10/12 bit; APNG 62 files equal to a spec compositor; GIF 78 files; QR 400 symbols decode in a reference reader.
- Containers: 113 ffmpeg-written MP4/MOV/fragmented MP4/Matroska/WebM/Ogg files read in seekable and streaming mode and compared with ffprobe (packet count, sizes, timestamps, CRC of data): only FMT-5. Remux through the mp4 and matroska writers verified with ffprobe.
- Archives: 217 archives from py7zr, zipfile and pyzipper read correctly apart from FMT-6; archives written by radlib read by py7zr and pyzipper apart from FMT-7. Not verifiable with the reference tools: 7z IA64/Delta with non-LZMA coders, PPMd+BCJ, ARM64/RISCV filters; ZIP methods Zstd/XZ/PPMd.
- Fonts: WOFF and WOFF2 both ways against fontTools, 140 files. Shaping against HarfBuzz: FMT-1 and FMT-2.
- Parsers: CBOR 1,160 documents, plist XML and binary about 2,370, YAML 2,389: no radlib bug (differences were emitter quirks of the reference libraries).
- Documents: 12 HTML sources to DOCX/ODT/RTF/PDF opened in LibreOffice and pdftotext, text complete; 6 CSV sources to XLSX/ODS, cells equal after LibreOffice export.
- DXF: 80 files written by radlib pass the ezdxf audit with equal geometry; 60 ezdxf files read correctly (old-style POLYLINE is documented as not read).
- Fuzzing, existing targets: all 151 fuzz targets in the area were run one at a time (45 s each for font/shape, font/woff, media, video, encoding, compress, archive, cad; 30 s each for doc, font/color, font/internal/varstore, font/outlinetext, font/sfnt, image). All pass, no crasher, no timeout.

## Coverage: every package in the area

Depth words: **read** = source read closely; **skimmed** = entry points and bounds checks read; **diff** = differential tested against a reference; **fuzzed** = existing fuzz targets run; **tests only** = only the package's own tests were run or nothing beyond the fuzz sweep.

| Package | Depth |
|---|---|
| archive/extract | read fully (previous run), fuzzed |
| archive/sevenzip | reader.go Open/outStream/newCoder read, diff (py7zr), fuzzed |
| archive/squashfs | tests only (no fuzz target, no reference tool in the box) |
| archive/zipx | read fully, diff (pyzipper, zipfile), fuzzed |
| cad/cleanup | fuzzed |
| cad/drawing | fuzzed |
| cad/dwg | fuzzed (no reference reader) |
| cad/dxf | skimmed, diff (ezdxf), fuzzed |
| cad/internal | tests only |
| compress/bcj | diff (bcj, xz, py7zr) |
| compress/brotli | diff both ways, fuzzed |
| compress/bsdiff | fuzzed |
| compress/bzip2 | diff both ways, fuzzed |
| compress/deflate64 | inflate.go read fully, diff, fuzzed |
| compress/internal | tests only |
| compress/lz4 | diff both ways, fuzzed |
| compress/lzma | diff both ways, fuzzed |
| compress/ppmd | decode.go props read, diff (pyppmd, py7zr), fuzzed |
| compress/snappy | diff both ways, fuzzed |
| compress/xz | diff both ways (python lzma, xz CLI), fuzzed |
| compress/zstd | diff both ways, fuzzed |
| doc/docx | diff (LibreOffice), fuzzed |
| doc/epub | fuzzed |
| doc/internal (opc and others) | fuzzed (opc), rest tests only |
| doc/markdown | fuzzed |
| doc/odf | diff (LibreOffice), fuzzed |
| doc/pdf | diff (pdftotext, LibreOffice), fuzzed |
| doc/rtf | diff (LibreOffice), fuzzed |
| doc/xlsx | diff (LibreOffice), fuzzed |
| encoding/cbor | diff (cbor2), fuzzed |
| encoding/desktopentry | fuzzed |
| encoding/ics | decode and time code read (previous run), fix #331 re-checked, fuzzed |
| encoding/ini | fuzzed |
| encoding/plist | diff (plistlib), fuzzed |
| encoding/sqlite | fixes F-5/F-6 re-checked, fuzzed |
| encoding/terminfo | fuzzed |
| encoding/toml | fuzzed |
| encoding/urilist | fuzzed |
| encoding/vcard | fuzzed |
| encoding/yaml | diff (ruamel.yaml), fuzzed |
| font/color | fuzzed |
| font/internal (varstore) | fuzzed |
| font/outlinetext | fuzzed |
| font/sfnt | fuzzed |
| font/shape | vowel.go and font.go extents read, diff (HarfBuzz), fuzzed |
| font/sysfont | tests only |
| font/woff | diff (fontTools), fuzzed |
| image/anim, image/gifanim | diff (Go image/gif, spec compositor), fuzzed |
| image/apng | diff (spec compositor), fuzzed |
| image/avif | diff (libavif via PIL, ffmpeg), fuzzed |
| image/webp | diff (libwebp via PIL), fuzzed |
| image/qr | diff (reference reader), fuzzed |
| image/sixel | fix #332 re-checked, fuzzed |
| image/colorspace, docscan, exif, gfx, icc, iptc, jpegmeta, meta, svg, vectorize, xcursor, xmp | fuzzed; source not read |
| media (root), media/internal | tests only |
| media/matroska | skimmed, diff (ffprobe, remux), fuzzed |
| media/mp4 | reader.go NewReaderOptions/parseMoov/parseMoof/readStream read, diff (ffprobe, remux), fuzzed |
| media/ogg | theora header, page timing, writer granule read; diff (ffprobe); fuzzed |
| video/av1 | header.go (sequence header, first half of frame header), decoder.go OBU and tile group code read; diff (dav1d, libaom); fuzzed |

## Not done or not verified

- No 386 run and no `-race` run in this pass; no Windows or macOS.
- Most of `doc/`, `image/` (other than the codecs above), `font/sfnt`, `font/color`, `font/outlinetext`, `font/sysfont`, `cad/dwg`, `cad/cleanup`, `archive/squashfs` and the parser sources in `encoding/` were not read line by line; they were covered by fuzzing and, where a reference exists, by differential tests.
- Git history secrets scan, dependency and license listing: not part of this bug hunt brief; not done here.

## Risks and open questions

- FMT-3 also affects every ZIP with method 9 entries: users see a CRC error on good archives when the source is a pipe or network stream.
- The generator for `font/shape/syllabic_tables.go` must be fixed together with the table (FMT-1), or the rule is lost at the next regeneration.
