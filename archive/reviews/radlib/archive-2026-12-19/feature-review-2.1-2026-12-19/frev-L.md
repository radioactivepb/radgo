# 2.1 feature review: frev-L (radlib-go, L-rated features #342 and #346)

Reviewer: engineer-reviewer on Fable 5.2, high effort. Date: Dec 19 2026.
Base: origin/v2.1 at 7282d403. Detached worktree /root/wt-frev-L (removed). No code pushed.
Platform: Linux amd64 (Ubuntu 24.04), GOARCH=386 tests, linux/arm64 under qemu-aarch64 user-mode emulation (not a real arm64 machine), `go vet` and test builds with GOOS=darwin (arm64, amd64) and GOOS=windows. Nothing ran on real macOS, Windows or arm64 hardware. The box was heavily loaded (load average about 40 on 4 cores).

Overall: **Changes required** for #342 (two HIGH, two MEDIUM, all in the hostile-input limits; image/tiff mostly). **Approve with nits** for #346.

Issues filed (all radlib-go, labels bug + size: S, milestone v2.1.0):

| Issue | Severity | Summary |
|---|---|---|
| [#557](https://git.radon.win/radon/radlib-go/issues/557) | HIGH | image/tiff: one strip or tile buffer can be 32 bytes per MaxPixels pixel: 2 GiB at the default limit; a 166-byte file panics `tiff.Decode` on 386 |
| [#558](https://git.radon.win/radon/radlib-go/issues/558) | HIGH | image/tiff: JPEG tiles escape the work bound when BitsPerSample is 0 or 1: a 4.4 KiB file costs minutes of CPU and about 160 GiB of allocation |
| [#559](https://git.radon.win/radon/radlib-go/issues/559) | MEDIUM | image/tiff, ico, bmp: a very large MaxPixels wraps the derived bounds (ordinary images refused), and negative means the default instead of "no limit" (DECISIONS rule, #108) |
| [#560](https://git.radon.win/radon/radlib-go/issues/560) | MEDIUM | image/tiff, bmp, ico: eight hostile-input limits have no test (removing each keeps the suite green) |

## #342 image/bmp, image/ico, image/tiff: findings (4 issues)

### What was checked
- Read all non-test code: bmp (bmp.go, parse.go, decode.go, encode.go), ico (ico.go, decode.go, encode.go), tiff (tiff.go, ifd.go, lzw.go, decode.go, encode.go), and icc.NewRGB (added by this feature).
- `go test -short` on the three packages: pass on amd64 and GOARCH=386. `go vet` with GOOS=linux, windows, darwin: clean. gofmt clean. `go run ./internal/apicompat -only-breaks`: 0 failing (API is additive).
- Fuzzing: the three `FuzzDecode` targets ran 20 s each with no crasher, but `go test -fuzz` was starved by the box load (bmp 139k execs, tiff 56k, ico only 30), so I also ran an in-process mutation harness over the same seed corpus (bit flips, boundary values in both byte orders, truncation, splices; panics recovered, each input timed and its allocation measured): bmp 731k inputs, ico 54k, tiff 1.13M on amd64, and bmp 122k, ico 13k, tiff 144k on GOARCH=386. No panic, no input over 45 ms, none over 64 MiB with MaxPixels 2^16. (The harness did flag a mutant with the bmp MaxPixels check removed, so it detects that class.)
- Interop against Pillow 13 and ImageMagick 6.9 on 301x277 noise images (large enough to hit the LZW table reset): we decode 62 Pillow TIFFs (L, RGB, RGBA, CMYK, I;16, 1-bit, P; none, LZW, Deflate, PackBits, LZW+predictor, JPEG) and 19 ImageMagick TIFFs (tiles, planar, planar tiles, 2- and 4-bit grey, rows-per-strip 1, JPEG tiles) pixel-identical to Pillow's own decode (JPEG within 4 levels); Pillow decodes all 30 TIFFs `Encode` writes (6 image types x none/LZW/Deflate, with and without predictor) to identical pixels; Pillow BMPs (5 modes) decode identically; Pillow reads our BMP (24-bit and V5 alpha) and ICO (BMP entries plus a 256 PNG entry) output identically.
- Mutation checks of the shipped tests: see #560.

### HIGH and MEDIUM (filed)
- **#557** `image/tiff/decode.go:107,158-165`, `ifd.go:338`: chunk buffer is TileWidth*TileHeight*spp*bps/8 with spp up to 16, so 32 bytes per MaxPixels pixel regardless of page size. Probe: 166-byte file, 1x1 page. GOARCH=386, default limits: `panic: makeslice: len out of range` from `tiff.Decode`. amd64 scaled down (MaxPixels 2^20): 32 MiB allocated; at the default it is a 2 GiB buffer, allocated and cleared (not run at full size, to spare the box). Same missing byte-size guard: `Decoder{MaxPixels: 1<<29}` on 386 panics in `newDest` (`image: NewRGBA Rectangle has huge or negative dimensions`); bmp has this guard, tiff does not.
- **#558** `image/tiff/decode.go:38-43,158-165,195,397-415`: `check` returns for JPEG pages before validating BitsPerSample; with BitsPerSample 0 `chunkBytes` and `pixelBytes` are 0, so the work bound and the read budget do not scale with tile area, and the JPEG budget counts only stored bytes. A 125-byte progressive JPEG (one AC scan of end-of-band runs) is a valid 8192x8192 image for image/jpeg (about 320 MiB allocated per decode). Probe: 284-byte file, 3 tiles, 24576-pixel page: 960 MiB allocated, 1.0 to 2.3 s. 512 such tiles pass every bound (4.4 KiB file); 32 with BitsPerSample 1; 4 with 8 (the documented bound).
- **#559** `image/tiff/decode.go:164,536`, `image/ico/decode.go:326`, `image/bmp/decode.go:472`; docs at `bmp/parse.go:66`, `ico/ico.go:80,83`, `tiff/ifd.go:14-18`: `Decoder{MaxPixels: math.MaxInt64}` (or 1<<60) makes tiff refuse a 1024x1024 image and `ico.DecodeMax(r, math.MaxInt)` refuse any entry over 1 MiB. Negative values mean the default here but "no limit" in webp, apng, avif and jpegmeta (`MaxPixels int` there, `int64` here), against DECISIONS.md 2026-12-09 ~10:40 AM CT and #108. Needs the lead's call on the type while the packages are unreleased.
- **#560**: mutants that survive `go test -short`: tiff work bound (`decode.go:165`), per-strip read limit (`decode.go:205`), maxChunks (`decode.go:155`), maxIFDEntries (`ifd.go:146`), page MaxPixels (`decode.go:30`) and tile MaxPixels (`decode.go:144`) each alone; bmp maxOffsetGap (`decode.go:423`); ico PNG-entry MaxPixels (`decode.go:143`). Caught: IFD loop, MaxPages, shared-strip read budget, bmp MaxDimension and MaxPixels, ico MaxEntries, ico size check, ico stream entry cap, bmp zero-alpha rule, LZW early change.

### LOW / NIT (not filed)
- LOW ico `decode.go:155-162` (`decodeEntry`): a BMP entry is decoded in full (up to MaxPixels, 64 MiB by default) before its size is compared with the directory, so a "16x16" entry whose DIB header says 4096x4096 allocates 64 MiB and then fails with ErrFormat. Fix: check the DIB header size first (needs a header-only DIB parse in image/bmp).
- LOW ico `decode.go` `readDir` and `DecodeMax` (`io.ReadFull`/`io.CopyN` errors): the reader's own error is replaced by `io.ErrUnexpectedEOF`, so a real I/O error reads as truncation. Fix: wrap the error, mapping only io.EOF.
- LOW bmp `decode.go:61-75` (`DecodePrefix` doc): "The work is proportional to len(data)" is not true; every call allocates the full-size image and scans every pixel (`hasAlpha`), so cost is O(width*height) per call. Fix the sentence.
- LOW bmp `decode.go:90-93`: `DecodePrefix` on BI_JPEG/BI_PNG with biSizeImage 0 returns io.ErrUnexpectedEOF for ever, while `DecodeImage` (AllowEmbedded) decodes the same file. Fix: treat 0 as "to the end of data" once decoding succeeds, or document.
- LOW tiff `encode.go:201-211`: an `*image.Paletted` with transparent palette entries is written as a palette image and the alpha is dropped without notice, although the doc says alpha is written when some pixel is not opaque. Fix: fall through to the NRGBA path when the palette has a non-opaque colour, or say so.
- LOW tiff `ifd.go:79` (`readAt`): `!(err == io.EOF && n > 0)` tests the requested length, not the bytes read, so a short read with io.EOF (caller's `size` larger than the reader) is returned as zero-filled data. Fix: check the count ReadAt returned.
- LOW tiff `decode.go:540-563` (`open`): `image.DecodeConfig`/`image.Decode` wrap the reader in bufio, so they always take the stream path and buffer the whole stream (up to 528 MiB; io.ReadAll growth makes the peak higher) even for DecodeConfig. Documented under Limits; worth reading only up to the first IFD for DecodeConfig later.
- NIT tiff `ifd.go:115-130` (`Open`): a broken next-IFD link keeps the pages before it, but an IFD loop after valid pages fails the whole file.
- NIT tiff `decode.go:545-549`: `Decode` on an io.ReaderAt+Seeker leaves the offset at the end of the file.
- NIT bmp `Decode` doc (`decode.go:485-487`): does not say that a truncated file decodes without an error (DecodeImage's doc does); callers of `image.Decode` usually rely on the error.
- NIT ico `decode.go` `Select`: `8*px` wraps on 32-bit for px over 2^28. `EncodeCursor`: hot spots are not checked (negative or past the image wraps to uint16).
- Open item for the lead: #342 asked for bmpsuite, a set of real-app ICO/CUR files and libtiff pics-3.8.0. None is in the tree; each package's Status and DESIGN.md say so, but nothing tracks it now that #342 is closed.

### Not covered
- bmpsuite, real-world icon sets, libtiff pics-3.8.0 (entropymine.com is not reachable from this box); browser-rule parity for BMP/ICO beyond reading the code against DESIGN.md.
- 16-bit RGB TIFF interop (Pillow reduces it to 8 bits; only the in-tree im-rgb16 and im-msb tests cover it); CMYK+alpha and grey+alpha pages; old-style JPEG; EXIF/ICC/XMP content beyond bounds.
- `bmp.Info.Profile` colour accuracy; `ico.Select` against Chromium's source.
- The 2 GiB allocation of #557 and the 512-tile run of #558 at full size on 64-bit.

## #346 sys/ffi callbacks from C into Go: OK (nits only)

### What was checked
- Read callback.go, callback_slots.go, callback_386.go, callback_linux.go, callback_darwin.go, all four assembly files (linux/darwin x amd64/arm64), CALLBACKS.md, doc.go, the Go-to-C call paths (ffi_linux.go, ffi_darwin.go, trampolines) and the tests.
- By reading, per architecture:
  - amd64 (Linux and macOS): stack alignment at every libSystem call is 16 bytes (entry 8, `CALL cbcommon` 0, `ADDQ $8` 8, `PUSHQ BP` 0, `SUBQ $256` 0); BX and R12 are saved and restored, R13-R15 untouched; stack arguments at 16(BP); slot index from the return address is right; futex arguments (202; wait with R10 = NULL) are right; -dynlink builds do not use R15 here (only LEAQ of globals).
  - arm64 (Linux and macOS): frame is 256 bytes and 16-byte aligned; x19, x20, x27 saved; x18 untouched; the C caller's LR travels in x12 (veneers only use x16/x17) and is stored as a proper frame record; futex is 98 with x0-x3 set; macOS saves and restores errno around the pthread calls.
  - 386: `NewCallback` returns an error matching errors.ErrUnsupported; `GOARCH=386 go test -short ./sys/ffi` passes.
  - Lock-free queue (push-only CAS stack, swap-all by one dispatcher; ABA is harmless for push; the dispatcher finishes walking the list before any request can complete), the two sleep/wake pairs (Linux futex on state and on cbSeq; macOS one mutex and condition variable with every check under the mutex) have no lost wake-up; the dispatcher blocks in a system call so the runtime's deadlock detector is not triggered and its P is released; `Free` during a call, panic, `runtime.Goexit` and stale-slot paths behave as documented.
- Ran on linux/amd64 with fake cgo: all `Callback` tests in sys/ffi and sys/ffi/dynlink (qsort, one P, nested, 32 foreign threads, stack and float arguments, panic and Goexit, slot limit and reuse, leak), also with GOMAXPROCS=1 x3, and under `-race` with CGO_ENABLED=1. linux/arm64 under qemu-aarch64 (glibc 2.39 sysroot): all 8 dynlink callback tests pass.
- Probe: 12 goroutines sorting through one callback while 2 goroutines create, call and free callbacks, GOGC=1, GOMAXPROCS=2: 142k comparator calls, no hang, no wrong result; also clean under `-race` with real cgo.
- Mutation checks, all caught: panic not zeroing results (TestCallbackPanic), freed slots reused newest first and no slot limit (TestCallbackLimit), wrong stack-argument address (TestCallbackArgsAndResults), R12 not restored (crash).
- `go vet` and test binaries build and link for darwin/arm64, darwin/amd64, linux/arm64, linux/386. apicompat: 0 failing.

### LOW / NIT (not filed)
- LOW `sys/ffi/doc.go:119-127` (Status): it says the darwin live tests pass on macOS 27, which predates callbacks; it does not say that callbacks on darwin are built and vetted only (CALLBACKS.md and HANDOFF section 5 do, and it gates the tag). Add one sentence to Status.
- LOW `sys/ffi/callback.go:56-68` (`CallbackArgs.Int`): no note that a C argument narrower than 64 bits (int, bool, char) has undefined upper bits on amd64 and linux/arm64, so handlers must truncate (`int32(a.Int(i))`); Frame's doc has this note for results and helpers in narrow.go, callbacks have neither.
- LOW `callback_*_arm64.s`, `callback.go:35-46`: x8 (the indirect-result register) is not captured, so a callback whose C signature returns a struct over 16 bytes cannot be written on arm64; x87 `long double` results on amd64 likewise. Not stated in CallbackArgs or CALLBACKS.md. One doc line.
- NIT `callback.go:227-238` (`raceSync`): one global atomic orders every ffi call with every handler, so under `-race` real races between unrelated callers and handlers can be hidden. Acceptable; say so in the comment.
- NIT `callback.go:117-128` (`NewCallback` doc): the dispatcher goroutine and one OS thread stay for the life of the process (in CALLBACKS.md only); goroutine-leak checks in callers' tests will see it.
- NIT `callback_test.go:71-74`: TestCallbackSlotTable is skipped under `-short`, which is what the gates run; the live TestCallbackLimit covers the last slot on linux only.

### Not covered
- Any run on macOS (TestLiveCallback*, errno keeping, the pthread waits) and on real arm64 hardware; this is the known open item on #346 and in HANDOFF.
- Foreign-thread signal delivery under fake cgo, IBT/BTI/shadow-stack processes, musl, callbacks from signal handlers (documented as unsupported).
- radui follow-ups (live-resize redraw, NSTextInputClient, NSDragging) are separate issues.
