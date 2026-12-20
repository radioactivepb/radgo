# Pass 8, area P8ARC: compress/ and archive/ decoders not read line by line before

Target: radlib-go v2 7e8dc556. Reviewer: Opus 5.5 (engineer-reviewer, engineer-security-auditor stance), own worktree, read-only. Date 2026-12-17.

Result: **no high or medium finding.** One low, confirmed.

## Findings

### P8ARC-1 (low, bug): archive/sevenzip: Writer.Close returns nil on a second call after the first failed

- File: archive/sevenzip/writer.go:819-826 (`if z.done { return nil }` ... `z.done = true` set before closeFolder, encodeHeader, the header write, Flush and the start-header write).
- What's wrong: when any step of Close fails, Close returns the error once. Every later Close returns nil, though the archive has no header and its start header is still zeros.
- Trigger: a destination write fails (disk full, closed pipe), then Close is called again (`defer z.Close()` after an explicit Close, or a retry).
- Impact: a swallowed write error; the caller can believe a broken archive was written. lz4 and bzip2 writers keep returning their error.
- Evidence: repro-tests/radlib-go/archive/sevenzip/zz_p8_p8arc_test.go, `go test -count=1 -run TestFableP8ARC -v ./archive/sevenzip`:
  `first Close: disk full; second Close: <nil>` then FAIL.
- Suggested fix: `if z.done { return z.err }` (z.err is nil after a Close that succeeded), or set done only on success.

## Suspected (not confirmed, not in the JSON)

- archive/sevenzip LZMA/LZMA2 coders pass `MaxDictSize: -1`, so the window grows to min(dictionary, declared unpack size), up to 2 GiB - 1 (lzma checkDict cap). This is the documented #432 choice (release notes: "Not limited: LZMA and LZMA2 in archive/sevenzip"), so not a finding. On GOARCH=386 the last doublings (1 GiB, then 2 GiB - 1) cannot be allocated and the runtime ends the process with a fatal "out of memory" instead of an error; a tiny archive that decodes about 1 GiB of output reaches it. Not run (would need a 1 GiB decode on 386). It belongs with the lead's open question on a `sevenzip.ReaderOptions.MaxDictSize`.
- archive/sevenzip header.go substream sizes: the sum may wrap (pass 6 note). Followed into the reader: File.Size then shows a huge value, and File.Open hands `int64(skip)` < 0 to io.CopyN, which returns 0, nil; the file reader then hits EOF before its size and returns a wrapped ErrUnexpectedEOF. No panic, no memory cost; only a nonsense Size from a crafted header. Not a finding.
- archive/sevenzip coders.go cbcReader drops the tail of a read that is not a multiple of 16 bytes when the source gives one before EOF. A packed stream read through io.SectionReader + 64 KiB bufio never does (ReaderAt must fill); only a crafted archive that feeds AES from another coder could, and it then only corrupts its own data (CRC catches it).

## Spot checks of earlier fixes (all pass at 7e8dc556)

issue357/358 (sevenzip, zipx), issue354 (deflate64 pending match), issue431/432 (lzma, xz), issue433 (brotli goroutine recover), issue434 (zstd), compress bughunt4: each file's tests run by name, all ok.

## Coverage

Read line by line (non-test):

- archive/sevenzip: reader.go whole (Open/outStream/newCoder were read in pass 3; the rest now: limits, setStreams, build, File.Open caching and skip, fileReader, wrapErr, Close); coders.go whole (7zAES key derivation and cache, cbcReader, BCJ2 range decoder and Read); writer.go Close, encodeHeader, putNumber, putBits (P8ARC-1). Rest of writer.go skimmed.
- compress/lz4 frame.go whole: Reader (Read, WriteTo, next, slide, emitted, frameEnd, frameHeader, modernHeader, legacyBlock) and Writer. Clean (block sizes bounded, 32-bit skippable size fixed by #258, content size sign handled).
- compress/xz seek.go whole; compress/internal/seekable whole. Clean (index chunked read, record and stream limits, offset sums checked in seekable.New; Seek overflow lands on the negative-position error).
- compress/zstd dcz.go whole. Clean.
- compress/deflate64 inflate.go: streaming half re-read after #354 (huffman, step, ensure, starve, decodeAppend, Reader.fill/refillInput/Read/WriteTo/Close). Clean.
- compress/ppmd codec8.go whole (variant I range decoder, decodeSymbol, ReaderI, DecodeI); model8.go restore path (specialFreeUnit, expandTextArea, restartModel, refresh, cutOff, usedMemory, restoreModel) compared with 7-Zip's Ppmd8.c: faithful. model.go header and allocator start read; createSuccessors' ps arrays match the C sizes.
- compress/brotli: goroutine lifecycle and Close-mid-stream (write errors stop the decoder). compress/bzip2: writer goroutines on a write error (no leak).
- archive/zipx zipx.go decompressor/compressor glue re-read (PPMd I header, LZMA limits, RegisterDecompressors).

Run:

- GOARCH=386: ppmd random-stream stress (variant H and I, mem 2 KiB-1 MiB, restore 0/1) 100 s, clean; fuzz 40-45 s each: sevenzip FuzzReader, xz FuzzSeekable, ppmd FuzzDecodeI, lz4 FuzzDecode, all clean.
- amd64: ppmd stress 100 s clean (earlier attempt).

Not read line by line: ppmd model.go updateModel/createSuccessors/rescale/glueFreeBlocks and model8.go updateModel/createSuccessors/reduceOrder/rescale (covered only by the stress and fuzz runs; they are ports of 7-Zip and any decoded symbol sequence is one an encoder could make); sevenzip writer.go compressor/folder code; all encoders (lzma, brotli, zstd, xz writer, ppmd encode). archive/tar, cpio, rar, iso9660, ar, cab and squashfs readers do not exist in radlib-go (squashfs is a writer, read in pass 5; archive/extract uses the standard library's tar and zip). No -race run (no new goroutines in scope); no darwin/windows paths in these packages.

Model: Opus 5.5.
