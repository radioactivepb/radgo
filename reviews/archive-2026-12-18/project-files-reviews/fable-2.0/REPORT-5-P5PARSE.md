# 2.0 confirming hunt, pass 5: P5PARSE (parsers that passes 3 and 4 did not read)

- **Status:** Done.
- **Role and task:** engineer-reviewer with the engineer-security-auditor checklist for input handling, on Fable 5.2 (claude-fable-5-2). Read line by line the doc/ and image/ decoders that REPORT-4-LIBPARSE.md lists as not read, in radlib-go v2 at 6a2be7a2; check that each pass-4 parser fix has no unbounded sibling.
- **Verdict:** Changes required. Overall risk: **High**. 14 confirmed findings: 5 high, 7 medium, 2 low. All are unbounded CPU or memory on untrusted input; no panic and no memory-safety or crypto finding. The bar for 2.0 (a pass with no confirmed high or medium) is not met.
- **Evidence:** read-only worktree of 6a2be7a2 (removed after the run); each finding has a test that fails now. Tests: `repro-tests/radlib-go/<pkg>/zz_p5_p5parse_test.go` (doc/pdf, doc/docx, doc/markdown, image/apng, image/avif, image/qr). Env as in BRIEF.md (go1.26.12, linux/amd64, 4 shared cores, so times vary by about 2x between runs). JSON: `findings/FABLE-5-P5PARSE.json`.

## Findings

| ID | Severity | Title |
|---|---|---|
| P5PARSE-1 | high | doc/pdf: /ActualText is not capped: each marked-content span gives the whole string as one Char.Text (160 KB PDF = 200 MB of text, 3.8 GiB allocated) |
| P5PARSE-2 | high | doc/pdf: show() walks the whole marked-content stack for every string shown (1.8 MB of content = 43 s, quadratic) |
| P5PARSE-4 | high | doc/pdf: TextString strips language escapes by copying the string once per escape (800 KB string = 17.5 s, and it runs again for every BDC) |
| P5PARSE-6 | high | doc/docx: parseTree copies a text element's text again after every child element inside it (2.9 KB docx = 9 s and 19.8 GiB allocated) |
| P5PARSE-9 | high | image/avif: an item with several extents is copied for every grid tile and all copies are held (208 KB file = 814 MiB in Parse) |
| P5PARSE-3 | medium | doc/pdf: blockText copies the whole block for every hyphenated line (80,000 lines = 6.4 GiB allocated, quadratic) |
| P5PARSE-5 | medium | doc/pdf: gs and cs redo work proportional to the resource on every operator (3,000 gs operators = 16 s and 24 GiB allocated) |
| P5PARSE-7 | medium | image/apng: every frame is rebuilt and decoded with all shared ancillary chunks: frames x shared bytes (1.1 MB file = 3-6 s, quadratic) |
| P5PARSE-8 | medium | image/avif: parseIref checks each dimg target against all earlier ones (1 MB file = 7 s in Parse, quadratic per box) |
| P5PARSE-12 | medium | doc/markdown: with Strikethrough (GFM default), unmatched ~ closers walk the whole delimiter stack (160 KB = 3 s, worse than quadratic) |
| P5PARSE-13 | medium | doc/markdown: with Autolinks (GFM default), every "www." after an underscore scans the rest of the text (200 KB = 9 s, quadratic) |
| P5PARSE-14 | medium | doc/markdown: the #394 fix is incomplete: with Smart, closing quotes still walk back over other unmatched delimiters (360 KB = 5.8 s) |
| P5PARSE-10 | low | image/qr: findFinders scans every candidate for each finder pattern found (quadratic in the patterns of a very wide image) |
| P5PARSE-11 | low | image/apng: Parse inflates every iCCP chunk again (up to 64 MiB each) when the earlier ones did not decode (979 KB PNG = 2.4 GiB allocated) |

### P5PARSE-1 (high) doc/pdf: /ActualText is not capped: each marked-content span gives the whole string as one Char.Text (160 KB PDF = 200 MB of text, 3.8 GiB allocated)

- **Repo, labels:** radlib-go; bug, security
- **File:** doc/pdf/interp.go:627-628 (BDC), interp.go:737-741 (show), textlayout.go:57
- **What is wrong:** The #387 fix caps the text of one code at 32 runes (maxCodeText) for ToUnicode and glyph names, but the third text source, /ActualText, has no cap. Every `BDC` whose property list has /ActualText decodes the whole string again with TextString, and the first glyph shown inside the span carries all of it as Char.Text. The property list can be a named resource, so one string in the file is used by any number of spans.
- **Trigger:** A page with `/S /P BDC (x) Tj EMC` repeated 2,000 times and a /Properties entry whose /ActualText is 100,000 bytes.
- **Impact:** Page.Chars holds spans x string bytes; Page.Text and Reader.Text return it. 160,628-byte PDF: 200 MB of text, 3,817 MiB allocated, 4.8 s. Text grows as (content bytes / 30) x (string bytes), the same shape as #387. With the string in a Flate stream the file is a few KB.
- **Evidence:** `go test -count=1 -run 'TestFableP5ActualTextUnbounded' -v ./doc/pdf`

```
zz_p5_p5parse_test.go:35: pdf 160628 bytes: text 200002000 bytes, 3817 MiB allocated, 4.822581702s, err <nil>
zz_p5_p5parse_test.go:37: a 160628-byte PDF gave 200002000 bytes of text
--- FAIL: TestFableP5ActualTextUnbounded (4.82s)
```

- **Suggested fix:** Cap the text one span gives (for example 64 KiB, or a per-page text budget reported like the other interpreter caps with ErrTooLarge), and decode a named property list once per interpreter pass (cache by the dictionary identity, as #396 does for fonts).

### P5PARSE-2 (high) doc/pdf: show() walks the whole marked-content stack for every string shown (1.8 MB of content = 43 s, quadratic)

- **Repo, labels:** radlib-go; bug, security
- **File:** doc/pdf/interp.go:704-710 (show), interp.go:630-637 (BDC/BMC push, no depth limit)
- **What is wrong:** Every BMC and BDC pushes an entry on interp.actual, with no depth limit. show() then looks for the innermost span with /ActualText by walking the stack from the top; when no span has one it walks all of it, for every Tj, TJ string, ' and ".
- **Trigger:** `BMC ` repeated n times, then `()Tj ` repeated n times (the strings may be empty; no font is needed).
- **Impact:** n x n steps. 200,000 + 200,000 operators (1.8 MB of content) take 43 s; 50,000 + 50,000 take 2.1 s (x20 for 4x). Content is normally Flate-coded, so the file is a few KB, and the 50,000,000-operator cap allows far larger n. Page.Chars, Page.Text and Reader.Text are all affected.
- **Evidence:** `go test -count=1 -run 'TestFableP5MarkedContentStackQuadratic' -v ./doc/pdf`

```
zz_p5_p5parse_test.go:51: n=50000: 2.112728538s, n=200000: 42.858978397s (x20.3)
zz_p5_p5parse_test.go:53: 4x the content took 20.3x the time
--- FAIL: TestFableP5MarkedContentStackQuadratic (44.97s)
```

- **Suggested fix:** Keep the index of the innermost active span (update it on BDC push and EMC pop) so show() reads it in O(1); also bound the stack depth (1024, like the gstate stack, is plenty).

### P5PARSE-4 (high) doc/pdf: TextString strips language escapes by copying the string once per escape (800 KB string = 17.5 s, and it runs again for every BDC)

- **Repo, labels:** radlib-go; bug, security
- **File:** doc/pdf/text.go:40-60 (stripLangEscapes); callers interp.go:628 (/ActualText on every BDC), font.go:362-363 (CIDSystemInfo)
- **What is wrong:** stripLangEscapes finds the first U+001B, finds the next one, builds a new string without that pair and starts again from the beginning. A UTF-16 string of k escape pairs after any other character is copied k times.
- **Trigger:** String `FE FF 00 41` followed by `00 1B 00 1B` repeated n times, as /ActualText of a property list (or as /Registry of a CIDSystemInfo).
- **Impact:** n = 50,000 (200 KB string): 1.27 s; n = 200,000 (800 KB): 17.5 s (x13.7 for 4x). Because /ActualText is decoded again on every BDC (P5PARSE-1), a page that opens the same named property list 1,000 times (about 20 KB of content) multiplies that by 1,000. Page.Chars, Page.Text, Reader.Text.
- **Evidence:** `go test -count=1 -run 'TestFableP5LangEscapesQuadratic' -v ./doc/pdf`

```
zz_p5_p5parse_test.go:88: n=50000: 1.274620051s, n=200000: 17.501159592s (x13.7)
zz_p5_p5parse_test.go:90: 4x the string took 13.7x the time
--- FAIL: TestFableP5LangEscapesQuadratic (18.78s)
```

- **Suggested fix:** Strip in one pass into a strings.Builder (copy the text outside escape pairs once).

### P5PARSE-6 (high) doc/docx: parseTree copies a text element's text again after every child element inside it (2.9 KB docx = 9 s and 19.8 GiB allocated)

- **Repo, labels:** radlib-go; bug, security
- **File:** doc/docx/xmltree.go:64-71 (CharData case, the copy is at :69) with flush() at :33-38; used for every XML part through reader.tree (read.go:141)
- **What is wrong:** Text is gathered in one shared buffer for the element `cur`. Any start or end tag flushes it (cur.text = string(buf)). When more character data arrives for the same element, `cur != top`, so the code starts over with `append(buf[:0], top.text...)`: it copies all the text the element already has, then flush copies it again into a new string. The comment says split character data is linear; that holds for comments and CDATA only, not for child elements.
- **Trigger:** `<w:t>` holding `a<w:x/>` repeated n times. The node limit is 4,194,304, so n can be 20 times larger than in the test.
- **Impact:** Read copies n x n / 2 bytes twice: n = 50,000 1.8 s and 1,307 MiB; n = 200,000 9.0 s and 19,831 MiB, from a docx of 2,906 bytes (the XML deflates 500:1). At the node limit that is hours. The same parser reads styles, numbering, footnotes and core properties (dc:, cp: elements are text elements too).
- **Evidence:** `go test -count=1 -run 'TestFableP5TextWithChildElementsQuadratic' -v ./doc/docx`

```
zz_p5_p5parse_test.go:43: n=50000: 1.763499025s 1307 MiB; n=200000 (docx 2906 bytes): 8.978453485s 19831 MiB (x5.1)
zz_p5_p5parse_test.go:45: 4x the input allocated 19831 MiB, was 1307 MiB
--- FAIL: TestFableP5TextWithChildElementsQuadratic (10.76s)
```

- **Suggested fix:** Keep the text per open element: a strings.Builder (or start offset) on the element stack, set elem.text once at its end tag. No copy when text resumes after a child.

### P5PARSE-9 (high) image/avif: an item with several extents is copied for every grid tile and all copies are held (208 KB file = 814 MiB in Parse)

- **Repo, labels:** radlib-go; bug, security
- **File:** image/avif/avif.go:356-362 (itemData: `make([]byte, 0, it.size)` and append per extent), called through itemTile for each tile in itemLayer (avif.go:483) and for alpha tiles (avif.go:547)
- **What is wrong:** itemData joins an item's extents into a new buffer. Its only bound is it.size <= len(file) for that one item. Extents may overlap each other and those of other items, so every tile of a grid (up to 65,535) can claim the whole file in two extents; each gets its own copy, and the layer keeps them all until decoding ends. This happens in open(), so Parse and DecodeConfig (metadata only) pay it too. It is not #267 (extents with zero-size fields, fixed): here every extent is paid for in the file.
- **Trigger:** A grid item of 50 x 80 tiles; each tile item has two extents that together cover the file. About 50 bytes of boxes for each tile.
- **Impact:** Memory held = tiles x file size, and the file is about 50 bytes x tiles, so quadratic: 208 KB file (4,000 tiles) 814 MiB; 830 KB (16,000 tiles) about 13 GiB. Decoder.Parse, DecodeImage, DecodeAll, Decode, DecodeConfig. MaxPixels does not apply (no pixel is decoded).
- **Evidence:** `go test -count=1 -run 'TestFableP5GridTileExtentsCopied' -v ./image/avif`

```
zz_p5_p5parse_test.go:116: 208259-byte file, 4000 tiles: Parse = &{64 64 8 false false false false 1 0 2 2 2 false 0 -1 (0,0)-(0,0) [] [] []}, <nil>; allocated 814 MiB
zz_p5_p5parse_test.go:121: Parse of a 208259-byte file allocated 814 MiB
--- FAIL: TestFableP5GridTileExtentsCopied (0.43s)
```

- **Suggested fix:** Charge joined bytes to a budget for one open() (for example the file size once, or MaxTotal): refuse the file with ErrTooLarge when the copies of multi-extent items together pass it. Single-extent items alias the file and stay free.

### P5PARSE-3 (medium) doc/pdf: blockText copies the whole block for every hyphenated line (80,000 lines = 6.4 GiB allocated, quadratic)

- **Repo, labels:** radlib-go; bug, security
- **File:** doc/pdf/textlayout.go:519-523 (blockText)
- **What is wrong:** To join a word broken across lines, blockText takes b.String(), resets the builder and writes the string back without its last byte. That copies all text of the block so far, once for every line that ends in letter + hyphen and is followed by a lower-case letter.
- **Trigger:** A page of n short lines `(aa-)'` at normal leading: they form one block and every line is "hyphenated".
- **Impact:** LayoutText (so Page.Text and Reader.Text) allocates lines x block bytes / 2: 20,000 lines 433 MiB and 0.2 s, 80,000 lines (560 KB of content) 6,461 MiB and 2.7 s. 4x the lines is 15x the memory churn.
- **Evidence:** `go test -count=1 -run 'TestFableP5HyphenJoinQuadratic' -v ./doc/pdf`

```
zz_p5_p5parse_test.go:73: n=20000: 212.031682ms 433 MiB, n=80000: 2.725144761s 6461 MiB (x12.9)
zz_p5_p5parse_test.go:75: 4x the lines allocated 6461 MiB, was 433 MiB
--- FAIL: TestFableP5HyphenJoinQuadratic (3.19s)
```

- **Suggested fix:** Collect the block in a []byte (or bytes.Buffer) and drop the hyphen with a truncate of one byte.

### P5PARSE-5 (medium) doc/pdf: gs and cs redo work proportional to the resource on every operator (3,000 gs operators = 16 s and 24 GiB allocated)

- **Repo, labels:** radlib-go; bug, security
- **File:** doc/pdf/interp.go:902-911 (extGState, case "D"); interp.go:1026-1034 (initialColor, case "DeviceN"), called from setColorSpace on every cs/CS
- **What is wrong:** Sibling of #396 (a direct font loaded again on every Tf). `gs` rebuilds the dash array from the ExtGState /D entry, resolving and appending every element, each time the operator runs. `cs`/`CS` with a DeviceN space allocates one float per colourant name each time. Neither array has a length cap and neither result is cached.
- **Trigger:** A 200,000-element /D array (or DeviceN names array) in the resources and `/G gs ` (or `/C cs `) repeated 3,000 times: 18 KB of content.
- **Impact:** 418 KB PDF: gs 16.2 s and 23,945 MiB allocated; cs 2.4 s and 4,594 MiB. That is 5 ms and 8 MiB for each 6 bytes of content, up to the 50,000,000-operator cap. Page.Chars, Page.Text, Reader.Text (the text device ignores dashes and colours, but the interpreter still builds them).
- **Evidence:** `go test -count=1 -run 'TestFableP5PerOperatorResourceWork' -v ./doc/pdf`

```
zz_p5_p5parse_test.go:118: gs: pdf 418443 bytes, 3000 operators: 16.17135756s, 23945 MiB allocated
zz_p5_p5parse_test.go:120: gs: 3000 operators (18000 bytes of content) took 16.17135756s
zz_p5_p5parse_test.go:118: cs: pdf 418458 bytes, 3000 operators: 2.36425859s, 4594 MiB allocated
zz_p5_p5parse_test.go:120: cs: 3000 operators (18000 bytes of content) took 2.36425859s
--- FAIL: TestFableP5PerOperatorResourceWork (18.69s)
```

- **Suggested fix:** Parse an ExtGState once per interpreter pass (cache by dictionary identity, as interp.direct does) and cap /D (a dash array longer than a few hundred entries is not real); for DeviceN, cut the names array at the limit the specification gives, 32 colourants.

### P5PARSE-7 (medium) image/apng: every frame is rebuilt and decoded with all shared ancillary chunks: frames x shared bytes (1.1 MB file = 3-6 s, quadratic)

- **Repo, labels:** radlib-go; bug, security
- **File:** image/apng/apng.go:251-277 (parse: every iCCP, sRGB, gAMA, cHRM, PLTE, tRNS, sBIT chunk is appended to shared), apng.go:334-349 (frameImage)
- **What is wrong:** frameImage writes every shared chunk (with a fresh CRC) into the stream of every frame, and image/png then reads and CRC-checks them all again. Nothing bounds the shared chunks: repeated or huge iCCP chunks are all kept, although image/png ignores iCCP, sRGB, gAMA, cHRM and sBIT.
- **Trigger:** A 1x1 APNG with n frames and one iCCP chunk of 70 x n bytes (half the file is the chunk, half the frames).
- **Impact:** DecodeAll costs frames x shared bytes: 282 KB 0.22 s, 1.13 MB 3.2 s (x14 for 4x), so about 50 s at 4.5 MB. MaxPixels and MaxTotalBytes do not help (the frames are 1x1).
- **Evidence:** `go test -count=1 -run 'TestFableP5SharedChunksPerFrameQuadratic' -v ./image/apng`

```
zz_p5_p5parse_test.go:56: 282073 bytes: 221.571527ms; 1128073 bytes: 3.175433701s (x14.3)
zz_p5_p5parse_test.go:58: 4x the file took 14.3x the time
--- FAIL: TestFableP5SharedChunksPerFrameQuadratic (3.40s)
```

- **Suggested fix:** Put only what image/png uses into the rebuilt stream (the first PLTE and the first tRNS; drop iCCP, sRGB, gAMA, cHRM, sBIT), which bounds the shared part at about 1 KB.

### P5PARSE-8 (medium) image/avif: parseIref checks each dimg target against all earlier ones (1 MB file = 7 s in Parse, quadratic per box)

- **Repo, labels:** radlib-go; bug, security
- **File:** image/avif/parse.go:766 (parseIref, `it.isDimgInput(to)`), parse.go:355-362 (isDimgInput, linear)
- **What is wrong:** For every target of a dimg reference box the parser scans the targets already read to refuse a repeat. One box may list 65,535 targets (2.1e9 comparisons), and a file may hold one dimg box for each of its 65,536 items.
- **Trigger:** ftyp + meta with hdlr and an iref box of 8 dimg boxes, each from a different item to items 1..65535. No image data is needed: the cost is paid before anything else is checked.
- **Impact:** Decoder.Parse, DecodeImage, DecodeAll, Decode and DecodeConfig: 128 KB 0.83 s, 1.05 MB 7.1 s; 16,000 against 64,000 targets is x15. A 10 MB file takes over a minute.
- **Evidence:** `go test -count=1 -run 'TestFableP5IrefDimgQuadratic' -v ./image/avif`

```
zz_p5_p5parse_test.go:49: 32093 bytes: 54.492536ms; 128093 bytes: 825.586252ms (x15.2); 1048737 bytes: 7.062421288s
zz_p5_p5parse_test.go:51: 4x the entries took 15.2x the time
--- FAIL: TestFableP5IrefDimgQuadratic (7.95s)
```

- **Suggested fix:** Use a set (map[uint32]struct{}) per item while reading its dimg box, or sort a copy and look for neighbours that are equal.

### P5PARSE-12 (medium) doc/markdown: with Strikethrough (GFM default), unmatched ~ closers walk the whole delimiter stack (160 KB = 3 s, worse than quadratic)

- **Repo, labels:** radlib-go; bug, security
- **File:** doc/markdown/inlines.go:663 (opener search stops at `openersBottom[idx]`, a pointer), :714-721 (a match unlinks the delimiters between and the opener), :750 (`openersBottom[idx] = oldCloser.prev`)
- **What is wrong:** openersBottom holds a pointer to a delimiter. When a `~` closer finds no opener, the bound becomes the delimiter before it; a later `*` match then removes that delimiter from the stack (it lies between the pair, or is the opener). The search for the next `~` closer never meets the bound again and walks every unmatched opener left on the stack. Current cmark keeps source positions in openers_bottom and compares positions, which survives removal.
- **Trigger:** `~*_a` repeated n times (every second `~` closer walks all the `_` openers left so far), or `*a ` x n followed by `~~*` x n.
- **Impact:** Parse and ToHTML with nil options (GFM) or Strikethrough: 40 KB 64 ms, 160 KB 2.6-3.1 s (x40 for 4x); `*a `/`~~*`: 240 KB 3.5 s (x20). About a minute at 500 KB. MaxNodes does not stop it.
- **Evidence:** `go test -count=1 -run 'TestFableP5StrikethroughDelimsQuadratic' -v ./doc/markdown`

```
zz_p5_p5parse_test.go:31: 60000 bytes: 170.601001ms; 240000 bytes: 3.501002745s (x20.5)
zz_p5_p5parse_test.go:31: 4x the input took 20.5x the time
zz_p5_p5parse_test.go:34: 40000 bytes: 63.668184ms; 160000 bytes: 2.587736451s (x40.6)
zz_p5_p5parse_test.go:34: 4x the input took 40.6x the time
--- FAIL: TestFableP5StrikethroughDelimsQuadratic (6.32s)
```

- **Suggested fix:** Give each delimiter a position (source offset or a counter) and keep positions in openersBottom, stopping when `opener.pos < bottom`, as cmark does.

### P5PARSE-13 (medium) doc/markdown: with Autolinks (GFM default), every "www." after an underscore scans the rest of the text (200 KB = 9 s, quadratic)

- **Repo, labels:** radlib-go; bug, security
- **File:** doc/markdown/autolink.go:129-131 (autolinkFirst, www case) and :38-65 (validDomain)
- **What is wrong:** `_` is both a boundary before "www." and a legal domain character. validDomain runs to the end of the domain-like run before it refuses the candidate for an underscore in its last two labels, and autolinkFirst then tries the next "www." in the same run, which scans the same tail again.
- **Trigger:** `www._` repeated n times in one paragraph.
- **Impact:** Parse and ToHTML with nil options (GFM) or Autolinks: 50 KB 0.54-0.67 s, 200 KB 9.1-9.8 s (x15-17 for 4x); 1 MB is about 4 minutes. MaxNodes does not stop it (no node is made).
- **Evidence:** `go test -count=1 -run 'TestFableP5AutolinkWWWQuadratic' -v ./doc/markdown`

```
zz_p5_p5parse_test.go:41: 50000 bytes: 535.750802ms; 200000 bytes: 9.088082278s (x17.0)
zz_p5_p5parse_test.go:41: 4x the input took 17.0x the time
--- FAIL: TestFableP5AutolinkWWWQuadratic (9.62s)
```

- **Suggested fix:** When validDomain refuses a run that ended at offset e, skip candidates that start before e (they are inside the same run and end at the same place).

### P5PARSE-14 (medium) doc/markdown: the #394 fix is incomplete: with Smart, closing quotes still walk back over other unmatched delimiters (360 KB = 5.8 s)

- **Repo, labels:** radlib-go; bug, security
- **File:** doc/markdown/inlines.go:661-673 (opener search), :728-747 (quote cases: only the matched pair is removed)
- **What is wrong:** #394 removes a matched quote pair from the delimiter stack. Delimiters of other kinds between an opening quote and its closer stay, so when unmatched `*` openers sit between the pairs, the k-th closing quote walks back over k of them before it reaches its opener.
- **Trigger:** `*a 'b ` repeated n times, then `c' ` repeated n times (Options.Smart).
- **Impact:** Parse and ToHTML with Smart: 90 KB 0.16 s, 360 KB 5.8 s (x35 for 4x). Opt-in option, as LIBPARSE-16 was.
- **Evidence:** `go test -count=1 -run 'TestFableP5SmartQuotesOtherDelimsQuadratic' -v ./doc/markdown`

```
zz_p5_p5parse_test.go:47: 90000 bytes: 164.76797ms; 360000 bytes: 5.817458547s (x35.3)
zz_p5_p5parse_test.go:47: 4x the input took 35.3x the time
--- FAIL: TestFableP5SmartQuotesOtherDelimsQuadratic (5.98s)
```

- **Suggested fix:** Search quote openers through a per-character chain (each delimiter links to the previous delimiter of its own character), so other kinds are not visited; or keep one stack per delimiter character.

### P5PARSE-10 (low) image/qr: findFinders scans every candidate for each finder pattern found (quadratic in the patterns of a very wide image)

- **Repo, labels:** radlib-go; bug
- **File:** image/qr/detect.go:292 (handle: `for _, f := range fs.cands`), called from findFinders for every pattern found
- **What is wrong:** Every finder pattern that passes the cross checks is compared with all candidates kept so far, and the list has no cap (triples() later keeps 24).
- **Trigger:** An image tiled with 7x7 finder patterns. The row step grows with the height, so it needs a wide, low image: 160,000 x 24.
- **Impact:** qr.Decode: 40,000 x 24 0.17 s, 160,000 x 24 (3.8 megapixels, a few KB as PNG) 2.9 s for one of the four binarised passes; x17 for 4x the pixels. Needs an unusual aspect ratio, so low.
- **Evidence:** `go test -count=1 -run 'TestFableP5FinderCandidatesQuadratic' -v ./image/qr`

```
zz_p5_p5parse_test.go:37: 40000x24: 165.639976ms (15000 candidates); 160000x24: 2.930303313s (60000 candidates) (x17.7)
zz_p5_p5parse_test.go:39: 4x the pixels took 17.7x the time
--- FAIL: TestFableP5FinderCandidatesQuadratic (3.13s)
```

- **Suggested fix:** Cap the candidates (a few hundred is far more than triples() uses) or bucket them by position.

### P5PARSE-11 (low) image/apng: Parse inflates every iCCP chunk again (up to 64 MiB each) when the earlier ones did not decode (979 KB PNG = 2.4 GiB allocated)

- **Repo, labels:** radlib-go; bug, security
- **File:** image/apng/apng.go:252-254 (parse: `if info.ICC == nil { info.ICC = iccp(c.data) }`), apng.go:302-316 (iccp)
- **What is wrong:** The guard meant to read only the first iCCP chunk tests the result, not that a chunk was seen. A profile that inflates to just under the 64 MiB cap and then fails its checksum leaves info.ICC nil, so the next iCCP chunk is inflated too, and so on for every chunk in the file. Parse is documented as reading metadata without decoding pixels.
- **Trigger:** 16 iCCP chunks of 61 KB, each 60 MiB of zeros with a wrong Adler-32.
- **Impact:** Decoder.Parse, DecodeAll and Decode: 978,893-byte file, 1.7-2.0 s and 2,459 MiB allocated (in turn, not held). Linear in the file, about 2.5 GiB of churn per MB, so low.
- **Evidence:** `go test -count=1 -run 'TestFableP5ICCPRetriedPerChunk' -v ./image/apng`

```
zz_p5_p5parse_test.go:87: 978893-byte PNG with 16 iCCP chunks: Parse <nil>, 1.659905313s, 2459 MiB allocated
zz_p5_p5parse_test.go:89: Parse (no pixels decoded) of a 978893-byte file allocated 2459 MiB
--- FAIL: TestFableP5ICCPRetriedPerChunk (1.84s)
```

- **Suggested fix:** Remember that an iCCP chunk was seen and skip the rest (PNG allows one).

## Pass-4 fixes: do they hold, and do they have siblings?

Ran the pass-4 regression tests in doc/pdf, doc/docx, doc/markdown, doc/rtf and doc/odf (`hostile_f4_test.go`, by test name): all pass at 6a2be7a2.

| Pass-4 fix | Holds | Sibling found |
|---|---|---|
| #387 pdf text of one code capped | yes | **P5PARSE-1**: /ActualText is the third text source and has no cap |
| #396 pdf direct font loaded on every Tf | yes | **P5PARSE-5**: gs (/D) and cs (DeviceN) redo resource-sized work per operator |
| #394 markdown smart quotes | for quote-only input | **P5PARSE-14**: not when other delimiters sit between the pairs; **P5PARSE-12** is the same class for `~` |
| #385 isCodeFont (docx, rtf, odf) | yes | none in the font-name paths; **P5PARSE-6** is another quadratic in the same docx reader |
| #386 pdf page tree, #395 codespace ranges | yes | none found in the files read |
| LIBPARSE-13 rtf index from ToUpper used on the original | yes | none: every ToLower/ToUpper result in doc/ and image/ is indexed consistently (checked by grep and by reading each site) |
| LIBPARSE-7, -8 image/meta per-item copies | not re-run (image/meta is outside this area) | **P5PARSE-9** (avif copies per tile), **P5PARSE-11** (apng iCCP per chunk), **P5PARSE-7** (apng shared chunks per frame) |
| LIBPARSE-11, -12 docx Markdown padding and fences | yes | doc/odf, doc/rtf, doc/xlsx and doc/epub have no Markdown writer, so no sibling |
| LIBPARSE-15 odf MaxCells wrap | yes | not looked for again in xlsx (pass 4 read xlsx/read.go) |

## Suspected, not confirmed

- doc/pdf interp: `BMC`/`BDC` with no matching `EMC` grow interp.actual without a limit (32 bytes each, up to the 50,000,000-operator cap, about 1.6 GiB). Needs 200 MB of decoded content, which the default MaxStreamSize (512 MiB) allows. Fixing P5PARSE-2 with a depth cap closes it.
- doc/markdown collectFootnotes: `visit` recurses once for each footnote that is first referenced inside another (`[^1]: [^2]`, `[^2]: [^3]`, ...). A chain of 20,000 ran in 0.1 s; the default MaxNodes keeps a chain under about 170,000. With MaxNodes < 0 (trusted input) a chain of millions could reach Go's 1 GiB stack limit, which is a fatal error, not a panic. Not tested at those sizes.
- image/avif findAlpha (grid path): for each tile it scans all items and each item's refs (tiles x items). With 65,535 tiles that is 4e9 steps; it needs a file of about 3 MB that also passes itemLayer, so it was not built.

## Coverage

Read line by line (non-test sources):

- doc/pdf: security.go (clean: key lengths clamped before every slice, AES and RC4 keys checked, V5 hash loop bounded, password candidates tried in a fixed order; no home-made primitive beyond the specified Algorithm 2.B), textlayout.go (P5PARSE-3), bidi.go (clean; reverseRuns is linear), annot.go (clean), object.go (clean), text.go (P5PARSE-4), the rest of interp.go: state, colour, paths, marked content, show, forms, ExtGState (P5PARSE-1, -2, -5).
- doc/internal/opc: opc.go, reader and writer (clean).
- doc/docx: text.go, xmltree.go (P5PARSE-6), symbol.go; model.go is types only.
- image/apng (P5PARSE-7, -11), image/gifanim (clean), image/anim (clean), image/sixel (all, clean).
- image/webp: webp.go (container, alpha, animation: clean), vp8l.go (lossless: Huffman build and decode, colour cache, back references, transforms: clean), vp8.go header, partitions and frame setup only.
- image/avif: parse.go (P5PARSE-8), avif.go (P5PARSE-9).
- image/colorspace: colorspace.go, css.go (clean; MapToGamut's search was checked for NaN and Inf hangs and has none; nits only: `rgb (1,2,3)` and `1.` are accepted though CSS refuses them). named.go is a table, not read.
- image/qr: decode.go (clean), detect.go to triples/decodeAt (P5PARSE-10).
- doc/markdown: table.go, autolink.go (P5PARSE-13), processEmphasis in inlines.go (P5PARSE-12, -14), the URL paths of html.go (SafeHTML: unsafeURL plus NormalizeURL percent-encode every control character and keep existing %XX, so `java&#9;script:` and `&#1;javascript:` come out as relative URLs: clean).
- Sibling XML readers checked against P5PARSE-6: doc/xlsx shared strings and cell text, doc/odf tree.go, doc/epub toc.go and text.go (all linear).

Tested but not read line by line:

- doc/markdown blocks.go, the rest of inlines.go, html.go, node.go, textmap.go: about 75 further pathological inputs (autolink, footnote, table, strikethrough, raw HTML, backtick, link, lazy-continuation, NUL and smart-punctuation shapes) timed at two sizes with GFM + Smart. Only the three shapes reported are superlinear.

## Not done or not verified

- **Not read:** image/webp vp8.go from parseIntraMode on (residuals, prediction, loop filter); image/avif color.go and transform.go; the AV1 decoder avif calls; image/qr detect.go after decodeAt (sampling, alignment), encode.go, matrix.go, rs.go, render.go; image/docscan, image/vectorize, image/gfx (they take decoded images, not files); every writer: doc/pdf w*.go, canvas.go, writer.go, doc/docx write.go, doc/xlsx write.go, doc/epub write.go; doc/pdf glyphs.go, matrix.go, tables.go, fontprog.go, gen.go.
- No fuzzing (pass 3 did), no -race (no goroutines in these parsers), no 386, darwin or windows run. The apng, gifanim, webp and avif size fields were checked for 32-bit wrap by reading only (none found).
- Dependencies, licences, secrets in history, govulncheck and release checks were outside this task.
- Times were measured once or twice on shared cores; ratios (4x input) are the evidence, absolute seconds are rough.

## Risks and open questions

- The pattern from pass 4 continues: limits are per item (stream, part, frame, tile) and nothing bounds work or output per document. In doc/pdf the interpreter now has four per-operator amplifiers found across two passes (Tf, gs, cs, BDC); a per-page work or text budget would close the class instead of one site at a time.
- Severity is my call, on pass 4's scale: a few KB to a few hundred KB giving gigabytes or minutes is high; quadratic costs that need hundreds of KB or an opt-in option are medium.
- P5PARSE-12 and -13 hit the default options (nil *Options means GFM), so any service that renders user Markdown is exposed.

## Next

engineer-lead: assign fixes to engineer-senior (P5PARSE-3, -4, -8, -11 are a few lines each; -1, -2, -5 belong in one doc/pdf change; -12 and -14 in one doc/markdown change). A reviewer other than the fixer re-runs the repro tests after each fix. Model: Fable 5.2.
