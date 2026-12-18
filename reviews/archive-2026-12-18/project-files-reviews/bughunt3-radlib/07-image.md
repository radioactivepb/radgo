# Findings: image/ (radlib-go main @ 25ea1cab)

### meta: HEIF iloc parser amplifies 3 KB into 1.5 GB (extent count with zero-size fields)
- Package/file:line: image/meta/heif.go parseIloc (the `for range n` extent loop and `get(0)`)
- Severity: high
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: `get(0)` succeeds without consuming input, so with offset_size = length_size = base_offset_size = index_size = 0 each item's extent loop (n up to 65535, read from 2 bytes) appends 65535 [2]uint64 entries (1 MiB) for 10 bytes of input. The locs map keeps all items, so the memory stays live. Any `meta.Read`/`ReadBytes` of an untrusted HEIC/AVIF file can be made to allocate gigabytes (item count is up to 2^32 for iloc v2).
- Repro: image/meta/zz_bughunt_test.go TestHeifIlocAmplification (iloc v2, 300 items, extent count 0xFFFF, sizes 0). `go test -count=1 -run TestHeifIloc ./image/meta` -> "3046-byte file made Read allocate 1590 MiB".
- Suggested fix: reject zero offSize/lenSize extents (or require offSize/lenSize in {4,8} when n>0, cap n and the total extents by remaining bytes / minimal extent size).

### avif: iloc extent loop amplifies a few KB into GBs (offset/length size 0)
- Package/file:line: image/avif/parse.go parseIloc (extent loop around line 530, `uN(0)` consumes nothing)
- Severity: high
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: offSize/lenSize/baseSize of 0 are accepted, so each item's up to 65535 extents (read from a u16) append 16-byte extent structs without consuming input: 10 bytes of file -> 1 MiB. maxItems is 65536, so a small file can request tens of GB; all of it is live until parse ends. Reached from Decoder.Parse/DecodeImage/DecodeConfig/Decode (and so image.Decode) before any pixel limit applies.
- Repro: image/avif/zz_bughunt_test.go TestIlocAmplification (ftyp avif, meta{hdlr pict, iloc v2 with 300 items, sizes 0, extent count 0xFFFF}). `go test -count=1 -run TestIlocAmp ./image/avif` -> allocation well over 100 MiB for a ~3 KB file (observed: 1590 MiB for a 3083-byte file).
- Suggested fix: require offSize and lenSize to be non-zero when an item has extents, or bound n by the remaining bytes / (offSize+lenSize+idxSize), and cap total extents.

### avif: track.samples is quadratic in the stsc/chunk count (CPU DoS from a ~3 MB file)
- Package/file:line: image/avif/parse.go samplesPerChunk / samples (~lines 1150-1200)
- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test of the function; reachable from trackSource for "avis" files, parse of stsc/stco is bounded only by maxTableEntries = 2.59M)
- What is wrong: samplesPerChunk scans stsc backwards from the end for every chunk, called twice per chunk. With stsc entries first = 1..N (strictly ascending, accepted) and N chunks, chunk c scans N-c entries: O(N^2). Entries are 12 bytes each, so N = 200k is about 2.4 MB of stsc plus 0.8 MB of stco, with stsz carrying a single "all samples" size.
- Repro: image/avif/zz_bughunt_test.go TestSamplesQuadratic: n=50000 1.1 s, n=100000 4.1 s, n=200000 20.6 s (shared, loaded machine). `go test -count=1 -run TestSamplesQuad -v ./image/avif`
- Suggested fix: walk stsc once alongside the chunk index (stsc is strictly ascending), instead of searching per chunk. Same for delta(i) (O(len(stts)) per frame, avif.go:724).

### xmp: Parse is quadratic in the number of distinct top-level properties (1.2 MB packet = 37 s)
- Package/file:line: image/xmp/xmp.go parseRDF -> merge -> Packet.Set -> Packet.Get (linear scan per property)
- Severity: medium
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: every top-level property (also each attribute on rdf:Description) is added through Set, which does a linear Get over all earlier properties. A packet with N distinct property names costs O(N^2) string comparisons. Packets in PNG iTXt, WebP, TIFF, HEIF and GIF carry no 64 KB limit, so meta.Read(...).ParseXMP / xmp.Parse of an untrusted file can pin a CPU for minutes.
- Repro: image/xmp/zz_bughunt_test.go TestZZManyProps (rdf:Description with N attributes a:p0..). `go test -count=1 -run TestZZMany -v ./image/xmp`: n=25000 (306 KB) 2.7 s; n=50000 9.5 s; n=100000 (1.2 MB) 37 s.
- Suggested fix: keep a map[[2]string]int index while parsing (or append and de-dup at the end with a map), keeping "later replaces earlier" semantics.

### colorspace.Parse returns NaN channels for lch()/oklch() with a huge hue (code comment says Parse must not)
- Package/file:line: image/colorspace/css.go parseFunc (lch/oklch branch) and hue()
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: hue() multiplies without bounds (`a.v * 360` for turn, `* 180 / pi` for rad), so "1e308turn" or "1e308rad" yields +Inf. hsl/hwb survive (they reduce the hue), but LCH/OKLCH compute cos/sin of Inf = NaN and Parse returns err == nil with NaN R/G/B/Alpha. The comment in the same function says unbounded chroma was clamped precisely so that Parse never returns Inf/NaN.
- Repro: image/colorspace/zz_bughunt_test.go TestZZInfHue: Parse("lch(50 50 1e308turn)") and Parse("oklch(0.5 0.1 1e308rad)") return NaN components with nil error. `go test -count=1 -run TestZZInfHue -v ./image/colorspace`
- Suggested fix: after converting, reduce with math.Mod(h, 360) and return false if the result is not finite.

### colorspace.Parse accepts control characters 0x10-0x19 in hex colours
- Package/file:line: image/colorspace/css.go parseHex (`c := h[i] | 0x20`)
- Severity: low
- Labels: bug
- Status: CONFIRMED (test)
- What is wrong: OR-ing with 0x20 maps bytes 0x10-0x19 onto '0'-'9', so they pass the validity loop; ParseUint then fails and its error is discarded (`v, _ :=`), so "#\x11\x11\x11" and "#\x10\x10\x10\x10\x10\x10" parse successfully as black instead of ErrSyntax.
- Repro: image/colorspace/zz_bughunt_test.go TestZZHexControl; `go test -count=1 -run TestZZHex -v ./image/colorspace` -> Parse accepted.
- Suggested fix: check the error from ParseUint, or test digits and (c|0x20) letters separately.

## Coverage
- Read closely: exif (all), iptc (all), jpegmeta (all), meta (meta.go, heif.go), xmp (xmp.go, marshal.go), xcursor decode, sixel, anim compositor, gifanim (parse/decode), apng (chunk parse), colorspace/css.go, avif/parse.go (iloc, iinf, ipma, stbl tables, samples), icc lut.go/mpe.go allocation paths, webp.go (RIFF/VP8X/ANMF parsing).
- Dynamic testing: 4,800 random mutations of the avif corpus through Parse/DecodeImage/DecodeAll (no panic, no hang); ~200 mutations of the icc corpus through Parse + NewTransform + Bytes/Words/Float (no panic; each is slow); 26 hostile SVGs (dash, pattern, marker, mask/clip/use cycles, huge numbers; all fast, no panic); vectorize on odd bounds (empty, 1xN, negative Min: no panic).
- Skimmed only: gfx (existing hostile/fuzz tests are extensive), svg, docscan, vectorize, qr (FuzzDecode/FuzzDecodeGrid exist), icc link/pipeline/curve.
- Not reached: webp vp8.go / vp8l.go (bitstream decoders), avif color.go / av1 pixel path, gfx blur/filter/layer internals, qr/encode, svg style/paint/convert internals.
- Checked and found fine (no bug): exif tag/IFD parsing and bounds, IPTC IIM and Photoshop resource parsing, meta GIF/PNG/WebP/TIFF readers, xcursor size/overflow handling, sixel growth/clamping, anim.Over arithmetic.
