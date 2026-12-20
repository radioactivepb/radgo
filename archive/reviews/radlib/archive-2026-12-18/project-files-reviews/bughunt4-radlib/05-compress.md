# Bug hunt 4, worker 05: compress/, archive/, hash/ (radlib-go main @ 99260141)

Worktree: /home/user/work/wt-compress (removed at the end). Model: Opus 5.5.

## Findings

### COMPRESS-1: compress/zstd encoder writes corrupt frames at levels 13-22 (binary-tree match finder grafts a match cut short by the block end)
- Severity: high. Labels: bug.
- Status: CONFIRMED (test, plus libzstd 1.6.0 rejects the output)
- Where: compress/zstd/enc_opt.go:291-295 (`optMatcher.btCollect`, levels 16-22) and compress/zstd/enc_match.go:393-397 (`lazyMatcher.btStep`, btlazy2, levels 13-15). Limit set at enc_opt.go:266 / enc_match.go:372: `lenLimit := min(m.nice, end-ip)`, where `end` is the current block end.
- What is wrong: when a candidate matches `ip` up to `lenLimit`, the code puts `ip` in place of the candidate node and takes over the candidate's two subtrees (`son[ptr1] = son[pair]; son[ptr0] = son[pair+1]`). That is right only if the two strings are equal for the full compare length. When `lenLimit` is `end-ip` (a position within `nice` bytes of the block end), the strings were only compared up to the block end and may differ after it. The binary tree is then out of order. In a later block, the search skips the bytes it takes as shared (`l := min(len0, len1)`) and reports a match whose bytes differ: wrong offset and length. libzstd avoids this by dropping the rest of the search at `ip+matchLength == iLimit` ("drop, to guarantee consistency", zstd_opt.c / zstd_lazy.c).
- Trigger: any stream with more than one block: a Writer with Flush, a WindowLog under 17 (smaller blocks), or any one-shot Encode over 128 KiB. Levels 13-22 only. Levels 1-12 use other match finders.
- Impact: silent data corruption on ordinary, non-hostile input.
  - With the default checksum, the frame fails with "checksum mismatch" in our decoder and in libzstd 1.6.0. The data is lost: the bad output is only noticed when someone decompresses it.
  - With `NoChecksum: true`, it decodes without error to different bytes.
  - In-repo users: archive/squashfs uses level 15 with NoChecksum for every data block (squashfs.go:193). Its BlockSize may be up to 1 MiB, and any BlockSize over 128 KiB gives multi-block frames, so the SquashFS/AppImage image is silently corrupt. app/update MakePatch (release.go:61) uses Level 19 with a dictionary, so update patches over 128 KiB can be undecodable. The package doc itself suggests Level 19.
  - Measured rate: 300 KiB run-heavy random inputs, one-shot Encode: 25 of 500 fail at level 19, 6 of 500 at level 15, 2 at level 14, 1 at level 13. 20,000 random small Flush streams: 2 failures at level 14.
- Evidence: repro-tests/compress/zstd/zz_b4_compress_test.go
  `go test -count=1 -run TestB4Zstd -v ./compress/zstd`
  ```
  --- FAIL: TestB4ZstdOptTreeBlockEnd (0.22s)
      opt-flush-l19: 231-byte input does not round-trip: zstd: checksum mismatch
      opt-encode-l19: 131258-byte input does not round-trip: zstd: checksum mismatch
      opt-encode-l22: 131258-byte input does not round-trip: zstd: checksum mismatch
  --- FAIL: TestB4ZstdBtLazyTreeBlockEnd (0.04s)
      btlazy-flush-l14: 48-byte input does not round-trip: zstd: checksum mismatch
  --- FAIL: TestB4ZstdBtLazyOneShotSilent (0.32s)
      level 15 Encode: decodes with no error to different data (first difference at byte 265473 of 307200)
  ```
  Each frame was dumped (`B4_DUMP=dir`) and checked with python-zstandard 0.26 / libzstd 1.6.0. All 4 give "Restored data doesn't match checksum", so the encoder is at fault, not our decoder.
  Debug trace of the 231-byte case: the last sequence is `ll 0, ml 70, offset 161` at position 161, which copies from position 0 (20 zeros then 0xff). The input there is 69 zeros then 0xff, and no 70-byte match for it exists anywhere in the data.
- Found by: `FuzzRoundTrip` (25 s run; it was not in hunt 3's fuzz list). Minimised by hand.
- Suggested fix: in both functions, when `l >= lenLimit` and `ip+l == end`, end the search with `son[ptr0], son[ptr1] = 0, 0` instead of grafting. Graft only when the match reached `nice`. Checked in the worktree: with that 4-line change in each function, all three repro tests pass. The full zstd suite was not run with the change. Add the repro tests and a FuzzRoundTrip seed. Consider a corpus entry with Flush at every block size.
- Possibly the same shape, not reproduced: compress/lzma/encoder.go:583/624 (`btStep`, `lenLimit := min(e.nice, e.end-i)`, same graft). The LZMA writer only encodes positions 274 bytes before the buffer end, but `insert` adds positions up to `end-4`. With nice 273 (level 9), positions inserted near the 1 MiB buffer boundary are compared with a cut-short limit before more data arrives. Scans (60 streamed round trips up to 220 KB, 78 boundary placements at level 9 with dict 4 KiB, and 400 random boundary segments, see below) found no failure. The reviewer of the zstd fix should check whether the same guard belongs there.

## Hunt 3 fix check
- #257 archive/sevenzip bind-pair tree: TestBughuntBCJ2BindTreeBlowup (helper renamed to avoid clashing with the merged bindtree_test.go) PASS. k=3/4 refused, 0 MiB allocated. Near-miss check: folder() now requires each in stream to be bound or packed exactly once and each out stream bound at most once (wellFormed, header.go:445). Bind cycles are left, but outStream's depth cap of 32 makes them linear. No sibling path builds readers from binds.
- #258 compress/lz4 skippable 2 GiB: TestBughuntSkippable2GiB PASS (amd64; 32-bit is out of scope per DECISIONS 2026-12-11).
- hash/xxhash (hunt 3 file 08, hash part): TestBHStream PASS.

## Checked, no bug found
- archive/extract (read again in full): clean/IsLocal, os.Root writes, symlink rules (".." only leading, no symlinked parents, lexical check from the real parent), hard links copied through the root, Overwrite vs a non-empty directory, single-file names such as "..xz" (os.Root refuses), limits. No escape.
- archive/zipx Open/checkedReader (size over the declared size is refused, CRC/AES at EOF), PPMd/LZMA framing. archive/sevenzip substreams/build.
- Suspected, not filed (low): archive/sevenzip header.go:567-576 sums substream sizes in uint64 without an overflow check. Sizes {2^64-1, 5} in a 4-byte folder pass `sum <= unpackSize`, so File.Size is 2^64-1 and the next file's offset wraps. File.Open's `io.CopyN(..., int64(skip))` with a negative skip then reads from the wrong place. The CRC catches it when present, and the archive is corrupt anyway, so this is only a cleaner-error issue. Fix: reject `v > unpackSize-sum`.
- compress/bcj: all 8 converters round-trip (one-shot vs streamed writer, chunked reader, 240 inputs). x86/PPC/IA64/ARM/ARMT/SPARC/ARM64 output equals xz 5.4.5's filters byte for byte.
- compress/xz: interop both ways with xz 5.4.5 (levels, BlockSize, BCJ, Delta, check types, lc/lp/pb, -T2 multi-block, concatenated streams with padding): all pass.
- brotli Writer with random Flush, quality 0-11, lgwin 10-24 (400 streams): pass. lz4 Writer with Flush, levels 0-12, linked blocks, 64K/256K blocks (400): pass. lzma/lzma2 streamed writers (60 streams, levels 1-9): pass.
- Fuzz (25 s each, -parallel 2, -fuzzminimizetime 1x), no failures: brotli FuzzDecode, FuzzEncodeRoundTrip; zstd FuzzDecode, FuzzDecodeOptions, FuzzParseDict; bzip2 FuzzRoundTrip; lzma FuzzDecode, FuzzRoundTrip; xz FuzzDecode; lz4 FuzzDecodeBlock; zipx FuzzOpen, FuzzOpenMutated; extract FuzzTar, FuzzZip, FuzzFile; sevenzip FuzzHeader, FuzzReader; ppmd FuzzRoundTrip, FuzzRoundTripI; deflate64 FuzzDecode; xxhash FuzzStreaming. zstd FuzzRoundTrip failed: COMPRESS-1.
- hash/xxhash: reference vectors in testdata plus hunt 3's stream test. Nothing new.

## Coverage
- Read closely: archive/extract, archive/zipx Open path, archive/sevenzip folder/bind/substream/build/Open, zstd writer block path and both bt match finders, lzma encoder btStep and writer buffering, bcj reader/writer, bsdiff Patch.
- Not reached: squashfs writer internals, brotli/zstd decoders by reading (fuzzed only), ppmd model code, deflate64 (fuzzed only).
