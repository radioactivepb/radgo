# 2.0 confirming hunt, pass 7: area P7FMT (radlib-go v2 d1eb9e4f)

- **Status:** Done.
- **Role and task:** engineer-reviewer and engineer-security-auditor, Fable 5.2: read line by line what passes 3 to 6 only probed in the format area (text encodings, compress decoders' inner loops, doc and image writers).
- **Verdict:** Changes required. **Overall risk: Medium.** 10 confirmed findings: 0 high, 5 medium, 5 low. The 2.0 bar (no confirmed high or medium) is not met in this area.
- **Evidence:** worktree of d1eb9e4f (removed after the run); every finding has a test under `repro-tests/radlib-go/<pkg>/zz_p7_p7fmt_test.go` that fails now; commands and output are below. linux/amd64 real runs; GOARCH=386 runs for P7FMT-6 and P7FMT-10 (the box executes 386 binaries). Nothing was pushed and no issue was filed.

| ID | Severity | Labels | Title |
|---|---|---|---|
| P7FMT-1 | medium | bug, security | encoding/yaml: a line of tabs after an indented plain scalar is scanned in quadratic time |
| P7FMT-2 | medium | bug, security | encoding/ini: Unmarshal into a map takes quadratic time in the number of keys of a section |
| P7FMT-3 | low | bug | encoding/toml: an integer decodes into float32 inexactly with no error, against the doc |
| P7FMT-4 | low | bug, security | encoding/vcard: a 4.0 parameter value is written with a bare CR in it |
| P7FMT-5 | low | bug, security | encoding/desktopentry: keys, locales, group names and action IDs are written unchecked, so a line break adds lines or groups |
| P7FMT-6 | medium | bug, security | compress/lzma: on 32-bit platforms a match distance of 2^31 or more passes the window check and panics (lzma, xz, 7z readers) |
| P7FMT-7 | medium | bug, security (needs Josh) | compress/lzma, compress/xz: the reader keeps a window as large as the header says (up to 2 GiB), with no limit option |
| P7FMT-8 | medium | bug, security | compress/brotli: 2^28 commands that produce no output run the block count out and the decoder goroutine panics (process exit) |
| P7FMT-9 | low | bug | compress/xz: Reader.Read with an empty buffer never returns |
| P7FMT-10 | low | bug | doc/pdf: Writer.Image panics on a large image because width*height*3 overflows |

## Findings

### P7FMT-1 (medium; bug, security) encoding/yaml: a line of tabs after an indented plain scalar is scanned in quadratic time

- **Repo:** radlib-go
- **Where:** `encoding/yaml/scanner.go:1296-1306 (scanPlainScalar)`
- **What is wrong:** While a plain scalar continues over a line break, every tab found left of the scalar's indentation starts a lookahead over all the blanks that follow it (`for isBlank(s.at(i)) { i++ }`), to see whether the line has content. A line of N tabs is therefore scanned N times.
- **Trigger:** N spaces, `a: b`, a line break, N tabs, a line break (any block scalar indented by N columns works). No option is needed; `Unmarshal` and `Decoder` both reach it.
- **Impact:** CPU on untrusted input: 40 KB takes 0.4 s and 80 KB 1.4 s here (3.4x for 2x); about 35 s at 400 KB and minutes at 1 MB by the same growth (not run).
- **Evidence:** `encoding/yaml/zz_p7_p7fmt_test.go`; `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP7PlainScalarTabsQuadratic ./encoding/yaml`

```
--- FAIL: TestP7PlainScalarTabsQuadratic (1.84s)
    zz_p7_p7fmt_test.go:22: 40 KB: 423.280298ms, 80 KB: 1.420408137s
    zz_p7_p7fmt_test.go:24: doubling the input took 3.4x as long (1.420408137s for 80 KB)
```

- **Suggested fix:** Do the lookahead once per run of blanks: remember the index the last lookahead reached (or its verdict) and skip the check for tabs inside that run.

### P7FMT-2 (medium; bug, security) encoding/ini: Unmarshal into a map takes quadratic time in the number of keys of a section

- **Repo:** radlib-go
- **Where:** `encoding/ini/marshal.go:242-282 (decodeSection), :284-290 (setKey); the same loop at :148 for global keys of a struct`
- **What is wrong:** `decodeSection` calls `setKey` once per distinct key, and `setKey` walks every key of the section to collect the values of that name. A section of N distinct keys costs N*N string compares. Parse itself is linear.
- **Trigger:** `[s]` followed by many distinct `kN=` lines, decoded into `map[string]map[string]string` (or any map of maps or map of structs with a map section).
- **Impact:** CPU on untrusted input: 149 KB takes 1.1 s, 309 KB 5.1 s (512x its Parse), 629 KB 25.7 s. A struct target is not affected the same way (only keys that match a field are set).
- **Evidence:** `encoding/ini/zz_p7_p7fmt_test.go`; `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP7UnmarshalMapQuadratic ./encoding/ini`

```
--- FAIL: TestP7UnmarshalMapQuadratic (6.24s)
    zz_p7_p7fmt_test.go:33: 20000 keys (149 KB): parse 4.572666ms unmarshal 1.094324147s; 40000 keys (309 KB): parse 10.018913ms unmarshal 5.128042838s
    zz_p7_p7fmt_test.go:35: Unmarshal of 309 KB took 5.128042838s, 512x its Parse; 2x the keys took 4.7x as long
```

- **Suggested fix:** Group the section's keys by name once (map[string][]*Key in file order) and hand setKey the group.

### P7FMT-3 (low; bug) encoding/toml: an integer decodes into float32 inexactly with no error, against the doc

- **Repo:** radlib-go
- **Where:** `encoding/toml/decode.go:283-288`
- **What is wrong:** The Unmarshal doc says "Integers decode into any integer or float type that holds them exactly". The check converts to float64 and tests only `rv.OverflowFloat(f)` for the target, so an integer that float64 holds but float32 does not is rounded silently.
- **Trigger:** `F = 16777217` decoded into a `float32` field.
- **Impact:** Silently changed value (16777216); the float64 path does return "is not exact".
- **Evidence:** `encoding/toml/zz_p7_p7fmt_test.go`; `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP7IntToFloat32NotExact ./encoding/toml`

```
--- FAIL: TestP7IntToFloat32NotExact (0.00s)
    zz_p7_p7fmt_test.go:11: 16777217 decoded into float32 as 16777216 with no error
```

- **Suggested fix:** For a float32 target also require `float64(float32(f)) == f`.

### P7FMT-4 (low; bug, security) encoding/vcard: a 4.0 parameter value is written with a bare CR in it

- **Repo:** radlib-go
- **Where:** `encoding/vcard/encode.go:124-133 (paramValue)`
- **What is wrong:** For version 4.0 the replacer turns CRLF and LF into `^n` but leaves a lone CR. Other versions refuse CR and LF, property values turn a lone CR into `\n`, and encoding/ics escapes it (`"\r", "^n"`). The doc of WriteTo promises that line breaks in parameter values are escaped or refused.
- **Trigger:** A 4.0 card with a parameter value such as `"x\rEND:VCARD\rBEGIN:VCARD\rFN:evil"` taken from user input (a label).
- **Impact:** Readers that end lines at a bare CR see injected content lines or a second card. This package's own reader splits at LF only, so it does not.
- **Evidence:** `encoding/vcard/zz_p7_p7fmt_test.go`; `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP7ParamBareCR ./encoding/vcard`

```
--- FAIL: TestP7ParamBareCR (0.00s)
    zz_p7_p7fmt_test.go:15: bare CR written inside a 4.0 parameter value: "BEGIN:VCARD\r\nVERSION:4.0\r\nTEL;LABEL=\"x\rEND:VCARD\rBEGIN:VCARD\rFN:evil\":1\r\nEND:VCARD\r\n"
```

- **Suggested fix:** Add `"\r", "^n"` to the 4.0 replacer after the CRLF pair, as ics does.

### P7FMT-5 (low; bug, security) encoding/desktopentry: keys, locales, group names and action IDs are written unchecked, so a line break adds lines or groups

- **Repo:** radlib-go
- **Where:** `encoding/desktopentry/desktopentry.go:150-160 (WriteTo); entry.go:96 (Extra keys), :102 (Action.ID)`
- **What is wrong:** WriteTo escapes values but writes `g.Name`, `l.key` and `l.locale` as they are. `Entry.File` passes `Extra` map keys and `Action.ID` straight into them. A key or ID holding a line break, `=` or `]` produces further lines.
- **Trigger:** `Entry{Extra: {"X-A\nTryExec": "evil"}}`, or `Actions: []Action{{ID: "a]\nExec=evil2\n[Desktop Action b"}}`; also `Group.Set`, `SetLocale` and `AddGroup` with such names.
- **Impact:** A program that builds a launcher from partly untrusted names (an action ID or an X- key taken from a file or a user) writes a file with injected keys such as Exec or whole groups. Values are safe.
- **Evidence:** `encoding/desktopentry/zz_p7_p7fmt_test.go`; `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP7KeyLineBreak ./encoding/desktopentry`

```
--- FAIL: TestP7KeyLineBreak (0.00s)
    zz_p7_p7fmt_test.go:20: Extra key with a line break added TryExec="evil"
    zz_p7_p7fmt_test.go:24: Action ID with a line break added group "Desktop Action a" with Exec="evil2"
```

- **Suggested fix:** Have WriteTo (or Set/AddGroup) refuse or skip a group name with a line break or `[`/`]`, and a key or locale that is not made of the characters the spec allows (A-Za-z0-9-, locale without `]` or line breaks). File.Bytes has no error result, so skipping such lines, as xmp.Marshal does for bad names, keeps the API.

### P7FMT-6 (medium; bug, security) compress/lzma: on 32-bit platforms a match distance of 2^31 or more passes the window check and panics (lzma, xz, 7z readers)

- **Repo:** radlib-go
- **Where:** `compress/lzma/decoder.go:135-137 (window.valid), :119-125 (getByte), :139-147 (copyMatch)`
- **What is wrong:** `valid` tests `int(dist) < w.size`. On 386 and arm `int(dist)` is negative for dist >= 2^31, so the test holds for any dictionary; the other half, `int64(dist) < w.total`, holds once more than 2 GiB were written since the last dictionary reset. `getByte` and `copyMatch` then compute `w.pos - int(dist) - 1`, which wraps, and index outside the buffer.
- **Trigger:** A stream that produces over 2 GiB (about 300 KB of input for zeros) and then codes a match or short rep with distance >= 2^31. The output is streamed, so the reader needs no large memory to get there (the dictionary can be 4 KiB).
- **Impact:** Panic (index out of range) in Read on linux/386, linux/arm, windows/386 for untrusted .lzma, .xz and 7z LZMA streams. 64-bit platforms are not affected.
- **Evidence:** `compress/lzma/zz_p7_p7fmt_test.go`; `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 GOARCH=386 go test -count=1 -run TestP7WindowValid32 ./compress/lzma`

```
--- FAIL: TestP7WindowValid32 (0.00s)
    zz_p7_p7fmt_test.go:20: valid(0x80000000) is true with a 4096-byte dictionary; getByte: runtime error: index out of range [-2147479543]
```

- **Suggested fix:** Compare without narrowing: `int64(dist) < w.total && int64(dist) < int64(w.size)`.

### P7FMT-7 (medium; bug, security; needs_josh) compress/lzma, compress/xz: the reader keeps a window as large as the header says (up to 2 GiB), with no limit option

- **Repo:** radlib-go
- **Where:** `compress/lzma/decoder.go:95-117 (window.space), reader.go:69 and :85 (dictionary size clamped only to 2^31-1); compress/xz/xz.go blockHeader (passes the LZMA2 dictionary byte through)`
- **What is wrong:** The window grows by doubling up to the dictionary size the stream declares, however fast the caller reads, and nothing caps that size. compress/zstd has ReaderOptions.MaxWindow (128 MiB by default); lzma and xz have no equivalent and their docs do not mention the memory.
- **Trigger:** A .lzma header with dictionary size 0xFFFFFFFF (or an xz block with dictionary byte 40) in front of highly compressible data. The caller streams the output (io.Copy to a file or to a hash).
- **Impact:** Memory on untrusted input: 14 KB of input made the reader hold a 128 MiB buffer after 96 MiB of output; about 300 KB gives 2 GiB (3 GiB while the buffer is copied to grow). On 32-bit platforms the growth to 1 or 2 GiB ends in an out-of-memory crash. A caller that stops reading early bounds it; one that streams a large download does not.
- **Evidence:** `compress/lzma/zz_p7_p7fmt_test.go`; `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP7DictGrowsWithOutput ./compress/lzma`

```
--- FAIL: TestP7DictGrowsWithOutput (1.30s)
    zz_p7_p7fmt_test.go:47: input 14288 bytes, output 100663296, err <nil>, window buffer 128 MiB
    zz_p7_p7fmt_test.go:49: a 14288-byte stream made the reader hold a 128 MiB window
```

- **Suggested fix:** Needs a decision: add a dictionary limit (for example `ReaderOptions{MaxDictSize}` on lzma and xz, additive) and choose a default below 2 GiB (xz -9 uses 64 MiB; 7-Zip ultra up to 1.5 GiB), returning an error for a larger declared dictionary.

### P7FMT-8 (medium; bug, security) compress/brotli: 2^28 commands that produce no output run the block count out and the decoder goroutine panics (process exit)

- **Repo:** radlib-go
- **Where:** `compress/brotli/brotli.go:532 (remaining = 1<<28 for one block type), :797-800 (metaBlock), :547 (switchBlock), :312 (bitReader.decode), :895 (transformWord may return an empty word)`
- **What is wrong:** With one block type per category the block count is set to 1<<28 and no type or count code is read, on the assumption that a meta-block (at most 2^24 bytes) cannot hold that many commands. A command with insert length 0 whose copy is a dictionary word cut to nothing (a 4-byte word with transform 34, "omit first 4") produces no output and does not advance the position, so a meta-block can hold any number of them. After 2^28 the count is zero, `switchBlock` decodes with the empty type code, and `h.table[...]` panics. The panic is in the goroutine NewReader starts, which has no recover, so the process ends; the caller cannot catch it.
- **Trigger:** A stream of about 470 MB (each such command costs 14 bits) with one meta-block; the test synthesizes it. Reached through NewReader and Decode; 25 s here.
- **Impact:** Process crash on untrusted input wherever a large Brotli stream is accepted (for example an HTTP body with Content-Encoding: br).
- **Evidence:** `compress/brotli/zz_p7_p7fmt_test.go`; `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 P7_SLOW=1 go test -count=1 -run TestP7BlockCountRunsOut -timeout 600s ./compress/brotli`

```
panic: runtime error: index out of range [4] with length 0

goroutine 19 [running]:
.../compress/brotli.(*bitReader).decode(...)
	compress/brotli/brotli.go:312 +0x133
.../compress/brotli.(*decoder).switchBlock(...)
	compress/brotli/brotli.go:547 +0x29
.../compress/brotli.(*decoder).metaBlock(...)
	compress/brotli/brotli.go:798 +0x6a5
.../compress/brotli.(*decoder).run(...)
	compress/brotli/brotli.go:698 +0x2c7
.../compress/brotli.NewReader.func1()
	compress/brotli/brotli.go:63 +0x86
FAIL	git.radon.win/radon/radlib-go/v2/compress/brotli	24.916s
```

- **Suggested fix:** When a category has one block type (`n < 2`), do not call switchBlock: set `remaining` back to 1<<28 when it reaches zero (the count means nothing there), in all three places metaBlock tests it. Also recover in the goroutine NewReader starts and hand the pipe ErrCorrupt, so that no decoder fault can end the process.

### P7FMT-9 (low; bug) compress/xz: Reader.Read with an empty buffer never returns

- **Repo:** radlib-go
- **Where:** `compress/xz/xz.go:165-200 (Read), with compress/lzma/reader.go Read returning (0, nil) for an empty buffer`
- **What is wrong:** Read loops until the block reader returns data or an error. For `len(p) == 0` the LZMA2 reader correctly returns (0, nil) once data is ready, and the loop calls it again for ever.
- **Trigger:** `r.Read(nil)` or a zero-length slice on a reader with data left (some callers probe a reader this way; io.ReadFull with an empty buffer does not call Read).
- **Impact:** The goroutine spins at 100% CPU and never returns. zstd, lz4, snappy and ppmd readers return (0, nil).
- **Evidence:** `compress/xz/zz_p7_p7fmt_test.go`; `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP7ReadEmptyBuffer ./compress/xz`

```
--- FAIL: TestP7ReadEmptyBuffer (3.02s)
    zz_p7_p7fmt_test.go:25: Read with an empty buffer never returns (the goroutine spins)
```

- **Suggested fix:** Return (0, nil) at the top of Read when len(p) == 0 and z.err == nil.

### P7FMT-10 (low; bug) doc/pdf: Writer.Image panics on a large image because width*height*3 overflows

- **Repo:** radlib-go
- **Where:** `doc/pdf/wimage.go:118 and :122`
- **What is wrong:** The pixel and alpha buffers are made with capacity `width*height*ncomp` in int, with no check. On 32-bit platforms the product wraps for any image of 2^31 samples or more (27000 x 27000 RGB, which a decoder can return as a 729 MB paletted or gray image), and on every platform for an image with huge bounds such as image.Uniform; `make` then panics.
- **Trigger:** `w.Image(image.NewUniform(color.White))` anywhere; a decoded image of about 715 megapixels or more on 386 or arm.
- **Impact:** Panic ("makeslice: cap out of range") in place of the error the function can return.
- **Evidence:** `doc/pdf/zz_p7_p7fmt_test.go`; `GOPRIVATE=git.radon.win GOTOOLCHAIN=go1.26.12 go test -count=1 -run TestP7ImageSizeOverflow ./doc/pdf   (also fails with GOARCH=386)`

```
--- FAIL: TestP7ImageSizeOverflow (0.00s)
    zz_p7_p7fmt_test.go:23: Writer.Image panicked: runtime error: makeslice: cap out of range
```

- **Suggested fix:** Check the size in int64 (or with math/bits) before allocating and return an error such as "pdf: image too large"; a pixel limit (the decoders use one) would also bound the memory.

## Suspected or minor (not in the JSON)

- **encoding/yaml, flow depth times tokens:** `fetchMore` calls `staleSimpleKeys`, which walks one entry per open flow collection, for every token. 999 `[` followed by `a,` pairs costs about 13 s per MB (measured 1.3 s at 100 KB, 2.6 s at 200 KB): linear, bounded by maxDepth 1000, but 1000 times the normal rate. A counter of live simple keys would remove it.
- **compress/lzma on 32-bit, dictionary of 2 GiB or more:** `reset(int(min(DictSize, 1<<31-1)))` is fine, but P7FMT-7's growth ends in an out-of-memory crash there long before 2 GiB. Covered by P7FMT-7's fix.
- **doc/pdf woutline.go:** `visible()` is called per item and recurses, so writing an outline costs depth times items; only a caller-built deep outline is slow.
- **doc/xlsx write.go `xml()` cols loop:** `maxKey(s.widths)` is recomputed for each column (16384 squared map visits at worst, about 2 s) when a caller sets every column width.
- **doc/epub `checkXHTML`:** a body of `</body><body>` passes (xml.Decoder does not require one root), so the page gets two body elements. Caller-supplied markup; AddMarkdown cannot produce it.
- **encoding/desktopentry `Entry.File`:** an Extra key of "" is written as an empty line and its value is lost.
- **encoding/vcard `logical`:** quoted-printable is detected on the first physical line only, so an `ENCODING=QUOTED-PRINTABLE` parameter that sits on a folded continuation line does not get soft-break joining.
- **Other readers and `Read(nil)`:** only compress readers were tried (zstd, lz4, snappy, ppmd return; xz hangs: P7FMT-9). Readers outside this area that loop on an inner reader were not tried.

## Earlier fixes spot-checked

`go test -count=1 -run 'Issue|Regress|Hostile|F[0-9]|Bughunt'` over encoding/{yaml,toml,ini,vcard,ics,desktopentry,urilist,cbor,plist}, compress/... and doc/{pdf,docx,xlsx,epub,rtf}: all ok (yaml issue419, cbor issue418, plist issue420, deflate64 issue354, ics regress_beginend, the doc hostile_f4/f5 sets, xlsx b4_regress). While reading: #331 (ics BEGIN/END property refused by writeProp), #252 (ini quote scan is one pass), #254 (toml header table cached in htab/hflags), #160 (toml readLimited), #179 W3 (vcard MaxParams counted before splitting) all hold in the code as it stands. No sibling of those was found beyond the findings above.

## Coverage

Read line by line (non-test sources):

- encoding/yaml: scanner.go, parser.go (P7FMT-1). Not read: resolve.go, the rest of decode.go, encode.go, node.go, fields.go.
- encoding/toml: parse.go, decode.go, limit.go, record.go, metadata.go (P7FMT-3). Not read: encode.go, fields.go, types.go.
- encoding/ini: ini.go, marshal.go, both whole (P7FMT-2).
- encoding/vcard: decode.go, encode.go, vcard.go (P7FMT-4).
- encoding/ics: decode.go, encode.go, time.go, ics.go. Clean.
- encoding/desktopentry: desktopentry.go, entry.go (P7FMT-5).
- encoding/urilist: urilist.go. Clean (Windows paths traced by reading: drive, UNC host and localhost rules hold).
- compress/snappy: snappy.go decode and encode entry, frame.go reader and writer. Clean (32-bit length wraps are caught).
- compress/lz4: block.go decodeBlock (wild copies stay inside the buffer the frame reader gives it), frame.go next(). legacyBlock, slide and the encoder not read.
- compress/bzip2: it is a writer only (bzip2.go, huffman.go read). Clean.
- compress/bsdiff: Patch, readN, offtin, Diff, search. Clean (oldPos overflow cases traced; growth is documented).
- compress/lzma: decoder.go, reader.go (P7FMT-6, P7FMT-7). Encoder, opt.go, writer.go not read.
- compress/xz: xz.go (P7FMT-9). seek.go, writer.go not read.
- compress/zstd: zstd.go from the Reader down (frame, block, literals, Huffman, FSE, sequence execution and its wild copies), bitread.go, dict.go, the reader half of seekable.go. Clean: every table index and copy bound was checked, with the 32-bit offset case. dcz.go, dict_build.go and the encoders not read.
- compress/brotli: brotli.go, all (P7FMT-8). tables.go only for the transform list; the encoder files not read.
- compress/bcj: bcj.go converters, reader, writer. Clean (x86 mask index traced: at most 7).
- compress/ppmd: decode.go read. model.go, model8.go, codec8.go, encode.go **not read**; FuzzDecode and FuzzDecodeI ran 50 s each with no failure instead.
- compress/deflate64: not re-read (pass 3 read inflate.go fully).
- doc/pdf writers: wimage.go, writer.go, canvas.go, woutline.go, wfont.go (P7FMT-10). Standard-font tables not read.
- doc/docx write.go, doc/xlsx write.go, doc/epub write.go: read, no finding (docx reader clamps gridSpan to 64, so a read-then-write cannot blow up the grid; opc.Escape covers text and attributes).
- image writers that take caller or file data: image/qr render.go, image/iptc Encode and EncodeResources, image/xmp marshal.go. Clean (xmp depth 64 bounds the indentation growth). The image packages in scope have no pixel encoders of their own.

## Not done or not verified

- Not read: the files listed as not read above; doc/odf and doc/rtf writers (rtf.go and words.go are readers; pass 4 read them); doc/markdown html.go; image/qr encode.go and matrix.go; image/meta rewrite.go (pass 4 read it); image/sixel has no encoder.
- P7FMT-6 is shown by a unit test of `window.valid`/`getByte` under GOARCH=386 plus the trace into decode; a full 2 GiB stream was not run on 386.
- P7FMT-8's stream is synthesized by the test (470 MB, 25 s); it was run once.
- Times were measured once or twice on shared cores; the ratios are the evidence. Figures marked "by the same growth" are not run.
- No -race (the only goroutines read are brotli's decoder and bzip2's block workers; neither shares state beyond what channels hand over). No darwin or windows run.
- Dependencies, licences, secrets in history, govulncheck and release checks were outside this task.

## Risks and open questions

- P7FMT-8 shows the brotli decoder goroutine has no recover: any index fault there ends the process. A recover that turns a panic into ErrCorrupt is cheap insurance whatever else is fixed.
- P7FMT-7 needs a decision on a default dictionary limit; without one, a streaming caller's memory is set by the file.
- The two quadratic findings (P7FMT-1, -2) were both missed by timing probes in pass 6 because the shapes need two parts (deep indentation plus a tab line; a map target). The unread halves of yaml and toml (typed decode, encoders) may hold more of the same.
- Severity is my call on the scale of passes 4 to 6: quadratic costs that need hundreds of KB, 32-bit-only panics and crashes that need hundreds of MB are medium; doc promises and writer injection that need caller-supplied names are low.

## Next

engineer-lead: assign fixes to engineer-senior. P7FMT-3, -4, -6, -9, -10 are one or two lines each; P7FMT-1 and -2 need a small cache; P7FMT-8 needs the three count checks and the recover; P7FMT-5 needs a rule for names; P7FMT-7 waits for Josh. A reviewer other than the fixer re-runs the repro tests. Model: Fable 5.2.
