# Bug hunt 05: compress/ and archive/ (radlib-go main @ 25ea1cab)

Worktree: ~/work/wt-5. Tests in zz_bughunt_test.go in each package dir.

### archive/sevenzip: bind pairs that reuse one out stream make outStream build an exponential reader tree (memory/CPU bomb from a ~200-byte archive)
- Package/file:line: archive/sevenzip/reader.go:459-504 (outStream), header.go:389-398 (bind pairs not checked for uniqueness)
- Severity: high
- Labels: bug, security
- Status: CONFIRMED (test)
- What is wrong: The folder parser accepts bind pairs whose `out` values repeat (and coders may declare up to 32 in/out streams), and outStream recurses once per bound input with no memoisation or "each out stream used once" check. A folder of k BCJ2 coders whose four inputs are all bound to the next coder's single output makes outStream build 4^k coders (each BCJ2 allocates ~77 KiB of bufio buffers), all held live until the read fails. The depth cap (32) and maxCoders (32) do not bound this, and none of the header limits (MaxFiles, MaxHeaderSize, budget) apply. With a packed header the blow-up happens inside NewReader/NewReaderOptions itself (and so in archive/extract.File), otherwise in File.Open.
- Repro: archive/sevenzip/zz_bughunt_test.go, TestBughuntBCJ2BindTreeBlowup (builds the header with wrapHeader from fuzz_header_test.go).
  `go test -count=1 -run TestBughuntBCJ2 -v ./archive/sevenzip`
  ```
  k=3 archive=112 bytes: NewReader err=sevenzip: not a valid 7z archive, allocated 1 MiB
  k=4 archive=131 bytes: ... allocated 6 MiB
  k=5 archive=150 bytes: ... allocated 25 MiB
  k=6 archive=169 bytes: ... allocated 103 MiB
  ```
  4x per coder: k=8 (207 bytes) ~1.6 GiB, k=10 ~26 GiB, k=12 (~245 bytes) ~400 GiB -> OOM kill. Header layout: EncodedHeader; PackInfo(pos 0, 1 stream, size 1); UnpackInfo with one folder: k x [flag 0x14, id 03 03 01 1B, numIn 4, numOut 1], Copy [0x01 0x00], dummy [0x11 0x00 numIn 0 numOut 3k]; binds in 4i+j -> out i+1; unpack sizes all 1.
- Suggested fix: In folder(), reject a folder where any in or out index appears in more than one bind pair (7-Zip's CheckStructure does this: each in/out stream bound at most once, binds + packed cover every in exactly once); optionally also mark streams visited in outStream.

### compress/lz4: skippable frame of 2 GiB or more fails on 32-bit ("bufio: negative count")
- Package/file:line: compress/lz4/frame.go:252
- Severity: low
- Labels: bug
- Status: CONFIRMED (test, GOARCH=386)
- What is wrong: The skippable-frame size is a uint32 and is passed to bufio.Reader.Discard as `int(n)`. On 386/arm (32-bit int) a size of 2^31 or more becomes negative, Discard returns bufio.ErrNegativeCount, and the reader fails on a valid stream that 64-bit builds (and the reference lz4) read. compress/zstd does the same skip correctly with io.CopyN(int64(...)).
- Repro: compress/lz4/zz_bughunt_test.go, TestBughuntSkippable2GiB (skippable frame of size 1<<31 of zeros, then Encode("hello")).
  `go test -count=1 -run TestBughuntSkippable ./compress/lz4` -> ok
  `GOARCH=386 go test -count=1 -run TestBughuntSkippable ./compress/lz4` -> `got "", bufio: negative count; want "hello", nil` FAIL
- Suggested fix: `io.CopyN(io.Discard, z.r, int64(n))` (map a short copy to io.ErrUnexpectedEOF), as compress/zstd does.

## Notes (checked, not bugs)
- archive/extract: path cleaning (filepath.IsLocal, incl. Windows colon/reserved names), os.Root use, symlink rules (".." only leading, no symlinked parents, Overwrite cannot replace a non-empty dir), hard links copied through the root, MaxBytes/MaxFiles. No escape found. The 7z symlink branch does not Close rc (fileReader.Close is a no-op, so harmless). Note that extract.File is affected by the sevenzip finding above (packed header -> blow-up inside NewReaderOptions).
- archive/zipx: AES/ZipCrypto readers, AES extra parsing, checkedReader size/CRC/auth, LZMA/PPMd framing; PPMd model is bounded at 256 MiB by the ZIP framing (documented).
- archive/sevenzip: AES KDF power capped at 24 (same as 7-Zip), key cache, BCJ2 decoder, setStreams/build offsets, PPMd cap.
- compress/lzma window grows with output (dict size from input is not preallocated); compress/zstd window limits, skippable frames (int64 CopyN); compress/xz block header, index, seekable index limits; compress/internal/seekable; compress/snappy frame (allocates up to 16 MiB per chunk header before reading, bounded); compress/bzip2 writer goroutines; compress/brotli goroutine (leak without Close is documented).
- Short fuzz runs (40 s each, -parallel 1) with no failures: bsdiff FuzzPatch, xz FuzzSeekable, zstd FuzzSeekable, snappy FuzzDecode, lz4 FuzzDecode, ppmd FuzzDecode and FuzzDecodeI, deflate64 FuzzDecode.

## Coverage
- Read closely: archive/extract, archive/zipx (zipx.go, crypto.go), archive/sevenzip (reader.go, header.go folder/streams/substreams parsing, coders.go AES and BCJ2), compress/lzma reader.go and window, compress/internal/seekable, compress/xz/seek.go and xz.go reader, compress/zstd frame header/block paths and seekable.go, compress/lz4 frame.go reader.
- Skimmed: compress/snappy (frame.go, decode), compress/bzip2 writer (concurrency), compress/bsdiff Patch, compress/brotli reader setup, compress/bcj converter entry points, compress/ppmd reader constructors, archive/squashfs (writer only, no untrusted input).
- Fuzzed only (not read): compress/deflate64, compress/ppmd model code.
- Not reached: encoders in depth (brotli enc_*, zstd enc_*, lzma encoder/opt, ppmd encode, sevenzip writer.go, xz writer), compress/internal/sais, zstd dict_build.go, bcj per-architecture converters.
