# 2.1 review 1, 2026-12-17

Reviewer: engineer-reviewer (Opus 5.5). Read-only: own detached worktrees
(/root/work/wt-rev1-*), nothing pushed, nothing merged. Each branch was
reviewed from `git diff origin/v2...origin/<branch>` at the head named below.

| Repo | Branch | Head | Verdict |
|---|---|---|---|
| radlib-go | v2-341-argon2-bcrypt | 77b813d | **Approve with nits**: merge after 2.0 |
| radlib-go | v2-343-semver-lru-glob | 952c92a | **Approve with nits**: merge after 2.0 |
| radlib-go | v2-342-bmp-ico-tiff | 069f57d | **Changes required** (2 blockers, image/tiff) |
| radui-go | v2-187-window-size-icon-monitors | 34b0c4f | **Approve with nits**: merge after 2.0 (fix the flaky e2e test first or with it) |
| radui-go | v2-186-rich-clipboard | 26233f5 | **Approve with nits**: merge after 2.0 |

## Gates run (all by me, on this machine, linux/amd64)

Per branch: gofmt; `go build ./...`; `go vet` for linux/amd64, windows/amd64,
darwin/arm64 and linux/386 (radui also built for windows/arm64 and linux/arm64);
`go test -short` on the touched packages, again with GOARCH=386 and with -race;
apicompat against origin/v2. Every branch is clean on all of them.

apicompat (vs origin/v2): 341: 0 failing, 2 compatible. 343: 0 failing,
3 compatible. 342: 0 failing, 4 compatible. 187: 0 failing, 14 compatible.
186: 0 failing, 15 compatible. All new packages are marked
Experimental.

Fuzzing: I ran each new fuzz target for 45 s with -parallel=2. They are crypto/argon2
FuzzVerify (1.1M execs), crypto/bcrypt FuzzCompare (1.4M), storage/lru FuzzOps,
text/glob FuzzCompileMatch, FuzzPathMatch and FuzzIgnore, text/semver FuzzParse,
FuzzParseDialects, FuzzCompare, FuzzInc and FuzzParseRange, image/bmp, image/ico
and image/tiff FuzzDecode, and radui window FuzzClipCodecs. None failed. Fuzzing
does not find the resource blowups below, so I wrote PoCs for them by hand.

X11 e2e (own Xvfb with -noreset, RADUI_E2E=1): 187 `-run E2E ./window` passes,
but TestX11SizeIconMonitorsE2E failed in 3 of 10 runs (see 187 S1). On 186,
`-run E2E ./window ./internal/x11` passed 3 times out of 3.

Not run: Windows and macOS code (build and vet only), Wayland on a real
compositor (only the in-process fake compositor tests ran), and the GUI
examples, which were built but not driven.

Examples: every new package's Example functions ran as tests, and all passed.

## Merge conflicts between branches

- radlib-go: each pair of branches conflicts in DECISIONS.md, and 343 × 342
  also conflicts in README.md. Both are append-only: keep both sides. NOTICE,
  docs/PACKAGES.md and the code merge cleanly.
- radui-go 187 × 186: DECISIONS.md, window/doc.go (two new sections) and
  window/winapp_windows.go (both add methods after `clipboard`). Keep both
  sides of each. Both branches add window/wlfake_linux_test.go with identical
  content, so it does not conflict. I resolved the conflicts as a union in a
  scratch worktree and never committed it. `go vet ./window ./widget` then
  passes for linux/amd64, windows/amd64 and darwin/arm64. Run gofmt on
  winapp_windows.go after resolving.

---

## radlib-go v2-341-argon2-bcrypt (77b813d): Approve with nits

What I checked:

- Argon2 against RFC 9106. The H0 input order and widths, H' (section 3.3,
  32-byte chunks), the m' rounding to 4p·floor(m/4p) with a minimum of 8p, and
  the first two blocks per lane all match the RFC.
- The address-block generation for Argon2i and Argon2id (first half of pass 0),
  including the pass-0/slice-0 pre-step and the counter increment. This matches
  the RFC.
- indexAlpha, compared case by case with the RFC's reference-area rules and
  x/crypto's arithmetic: area size, the `index==0 || sameLane` decrement, and
  start = ((slice+1) mod 4)·segLen after pass 0. It matches.
- G/P with the BlaMka multiply, and the XOR-into-previous rule from pass 1 on.
  Correct.
- RFC 9106 vectors, x/crypto vectors and 44 PHP/libsodium hashes all pass.
- bcrypt: the key is the password plus NUL, cut to 72 bytes, as in x/crypto.
  EksBlowfishSetup runs 2^cost rounds of key then salt, and the 64 ECB
  encryptions of "OrpheanBeholderScryDoubt" keep 23 bytes. Parsing is strict:
  exactly 60 bytes, no CR/LF smuggling, `$2$` and `$2x$` give ErrUnsupported,
  and the cost cap is checked before any work. The Blowfish tables are
  generated from pi, not copied, and checked against Eric Young's vectors.
- Licensing: only test vectors were copied (x/crypto BSD-3 and Openwall public
  domain), and NOTICE §13 records them.
- Both comparisons run in constant time.
- Limits are checked before allocation. MaxEncodedLen is 1024. Parameters that
  do not fit the address space are refused on 386.

Findings:

- **Should fix**: crypto/argon2/phc.go:28-30. The default Verify limits admit a
  single stored hash costing 1 GiB × 16 passes × 64 lanes. DECISIONS says that
  is about 45 s of CPU and 1 GiB per call. Logins run in parallel, so a few
  edited rows (or a hostile import) can tie up a server. API.md "Limits and
  budgets" asks for a total-work budget, not only per-parameter caps. Fix: add
  a memory×time budget to VerifyOptions (for example MaxWork in KiB·passes,
  default 256 MiB × 4) and/or lower DefaultMaxTime. The example already shows
  the right pattern (VerifyWith limited to the app's own Params), so say in the
  Verify doc that apps should do this.
- **Nit**: crypto/bcrypt CompareHashAndPassword refuses passwords over 72 bytes
  (ErrPasswordTooLong). This is a deliberate break from x/crypto and is
  documented in DECISIONS. Also put it in the package README "differences from
  x/crypto" so people migrating see it. PHP hashes of long passwords will never
  verify.
- **Nit**: the package READMEs (gomarkdoc) were not regenerated (stated in
  DECISIONS). Regenerate before the 2.1 tag.

## radlib-go v2-343-semver-lru-glob (952c92a): Approve with nits

What I checked:

- semver against SemVer 2.0.0 by direct probes:
  - Leading zeros are rejected in numbers and in numeric pre-release
    identifiers. "0a", "-1" and "--" are accepted as alphanumeric identifiers.
  - Empty identifiers are rejected. uint64 overflow is an error.
  - The §11 ordering example sorts correctly.
  - Range semantics match node-semver: ^0.0.3, ^0.2.3, ~1.2, hyphen ranges with
    partial upper ends, the pre-release exclusion rule (`<2.0.0` vs 2.0.0-rc.1,
    `>1.2.3-alpha.3` vs 3.4.5-alpha.9), `*` excluding pre-releases, and Inc
    from a pre-release.
  - Inc reports overflow at MaxUint64.
  - The node and x/mod oracle corpora run in the tests.
  - Limits: 256 B per version, 4096 B per range and 256 comparators.
- glob: matching is an NFA simulation, O(m·n) with no backtracking, so star
  bombs are not exponential. Brace expansion is counted without expanding, with
  limits on expansions (1024), depth and length. Matcher state is pooled, so
  Match is safe for concurrent use. The ignore-file limits cover file size,
  rule count, total bytes and file count. The git-oracle corpus runs in the
  tests.
- lru: expiry is a heap. OnEvict runs outside the lock. GetOrLoad does
  singleflight with per-caller ctx. The model tests cover all three policies.

Findings:

- **Nit**: storage/lru/cache.go:221. A panic in a GetOrLoad load runs on the
  cache's own goroutine, so it kills the program and the caller cannot recover
  it. This is documented. Consider recovering it and returning it to the
  waiters as an error that wraps the panic value. Callers expect a loader panic
  to behave like their own code panicking.
- **Nit**: lru's Status says that comparisons against hashicorp ARC and
  libCacheSim S3-FIFO traces are not done yet. That is fine for Experimental,
  but track it in PLAN.

## radlib-go v2-342-bmp-ico-tiff (069f57d): Changes required

BMP and ICO look solid. BMP bounds the headers (MaxDimension, MaxPixels before
allocation), RLE work and stream reads. Embedded PNG/JPEG must match the header
size before decoding. ICO caps entries and size, and checks the PNG header
pixels before decoding. icc.NewRGB is an additive, validated constructor. The
problems are in image/tiff:

- **Blocker**: image/tiff/ifd.go:338-340 (with tiff.go:21, maxMetaBytes = 16 MiB).
  Open reads ICC, XMP and JPEGTables eagerly for every page, up to 16 MiB each,
  and keeps them in File.Pages. Every page can point at the same bytes, and
  1024 pages are allowed. PoC: a 1.1 MB file (one 1 MiB blob, and 1024 tiny
  IFDs that all reference it) makes `tiff.DecodeConfig` allocate and keep
  **3073 MiB** (2.1 s). With 16 MiB blobs in a file of about 17 MB that becomes
  about 48 GiB, so the process is OOM-killed. This is reachable from
  image.Decode and image.DecodeConfig on any upload, and it breaks API.md
  "Limits and budgets" (a small hostile file must not take unbounded memory).
  Fix, either of:
  - Read the blobs lazily (keep the entry and read it in Decode or in an
    accessor), or
  - Charge them to one per-File metadata budget (for example 16 MiB total)
    and skip any that do not fit.
  Add the PoC as a regression test.
- **Blocker**: image/tiff/decode.go:384. Every JPEG strip or tile clones the
  whole JPEGTables value (up to 16 MiB) and makes image/jpeg parse it twice
  (DecodeConfig and Decode). The page may have up to 2^20 strips. PoC: tables
  padded with COM segments to 1 MiB, and 2048 eight-row strips that all point
  at one 8×8 JPEG: 1.1 s, about 0.55 ms per strip. At 2^20 strips that is about
  10 minutes for a 9 MB file, and hours with 16 MiB tables. The work is not
  bounded by the page budget (API.md: work budget, nothing quadratic). Fix:
  - Cap JPEGTables at something real (real tables are under 1 KiB; 64 KiB is
    generous) and refuse larger ones with ErrTooLarge or ErrFormat.
  - Count the bytes handed to image/jpeg against the page's work budget.
- **Should fix**: image/tiff/decode.go:201. Each chunk may read
  `2*len(dst)+64 KiB` of stored data. With tiny strips (64 B) and 2^20 of
  them, the decoder reads and copies about 64 GiB from a file of about 9 MB.
  Measured: 2^16 strips took 1.6 s on a 594 KB file, so about 26 s at the 2^20
  maximum. It is linear, but with roughly 1000× amplification. Fix: keep a
  running total of raw bytes read per page and refuse past, for example,
  2 × page bytes + file size. Alternatively, drop the 64 KiB slack when the
  chunk is small (use max(2·len(dst), 4 KiB)).
- **Nit**: tiff's Status says the libtiff pics-3.8.0 set has not been run yet.
  Run it before flipping the package to Stable.

## radui-go v2-187-window-size-icon-monitors (34b0c4f): Approve with nits

What I checked:

- The API is additive (14 compatible, 0 failing). The setters return errors.
  ErrIconUnsupported matches errors.ErrUnsupported, so the result is
  documented, not a silent no-op. MonitorEvent has the Target method. The doc
  section and Example are present.
- Wayland:
  - xdg-output v3 is used correctly: the Info is complete at wl_output.done,
    and its own done is used only below v3.
  - xdg-toplevel-icon-v1 is used correctly. The icon object is destroyed right
    after set_icon (allowed). The buffers stay alive until the next icon or
    close. They are destroyed only after their icon object is gone, which meets
    add_buffer's "kept alive while the icon exists".
  - Output removal (global_remove) is handled.
  - SetSize while maximized, fullscreen or tiled is dropped, as xdg-shell
    requires, and SetSize documents this.
- Win32: ICONINFO and DEVMODEW offsets are correct (dmSize at 68,
  dmDisplayFrequency at 184, sizeof 220). HICONs are freed after replacement
  and after DestroyWindow. AdjustWindowRectExForDpi gives the frame.
  EnumDisplayMonitors uses a process-wide callback under a mutex.
- Cocoa: the screen-change notification goes through the actions array, and
  the observer is removed on close. A per-window screen frame is checked in
  sync.
- X11: _NET_WM_ICON drops the largest images when the request would exceed the
  server's maximum. The work area is _NET_WORKAREA cut to each monitor.

Findings:

- **Should fix**: window/x11size_e2e_test.go:94-97. TestX11SizeIconMonitorsE2E
  fails in 3 of 10 runs on Xvfb with "_NET_WM_ICON after SetIcon(): type 6".
  SetIcon() sends DeleteProperty and only flushes. The test then reads the
  property on a second connection, which the server may serve first. Fix the
  test: poll until the property goes, or Sync the app's connection first.
  Optionally, make setIcon/setSize do a round trip so the change is visible
  when the call returns.
- **Should fix**: window/monitor.go:24-26 vs window/winmonitor_windows.go:116.
  Monitor.Name is documented as "the display's model name on macOS and
  Windows". On Windows it is the GDI device name (`\\.\DISPLAY1`). Either fix
  the doc, or use EnumDisplayDevicesW on the device name to get the monitor's
  DeviceString (the model).
- **Nit**: window/winmonitor_windows.go:122-125. The DEVMODEW is built in a
  `[220]byte` and read through `*uint16`/`*uint32` casts. That works on amd64
  and arm64, but it relies on the array's alignment. A small struct with the
  fields up to dmDisplayFrequency (plus a padding array) would be clearer and
  checked by the compiler.
- **Nit**: Windows setSizeLimits only applies at the next resize
  (WM_GETMINMAXINFO), so a window already larger than a new max stays larger.
  This is documented for min only. Say it for max as well, or call SetWindowPos
  with the current size to make Windows re-clamp.

Real-machine checks still owed (Windows, macOS, a Wayland compositor with
xdg-toplevel-icon such as KWin 6.2+): SetIcon in the task bar, Dock and title
bar; Monitors on mixed-DPI setups; MonitorEvent when a window is dragged
between screens and when a display is hot-plugged.

## radui-go v2-186-rich-clipboard (26233f5): Approve with nits

What I checked:

- API: SetClipboardData, ClipboardTypes and ClipboardData on App, Window and
  widget.Root. Types the platform cannot carry are reported with an error that
  matches errors.ErrUnsupported; the others are still offered.
- Codecs:
  - CF_HTML offsets are bounds-checked, and StartFragment -1 falls back to
    StartHTML.
  - DROPFILES: pFiles is checked, and wide or ANSI paths are read.
  - DIB: stride·h is checked against len(d) with no overflow possible, since
    stride ≤ len ≤ 64 MiB. Only byte-aligned 8-bit masks are read. The
    all-zero-alpha rule is applied.
  - Fuzzed 45 s.
- Windows: GlobalSize is capped at 64 MiB before GlobalLock, and the handle is
  freed when SetClipboardData fails.
- X11: targets are served from the owned selection, through the existing INCR
  path. Text is no longer offered when the item has none.
- Wayland: one data source offers every type, and the text aliases only when
  there is text. Serving follows the existing text pattern.
- The X11 e2e test passed 3 out of 3. The Wayland fake-compositor tests pass.

Findings:

- **Nit**: window/x11clipdata_linux.go:98-104. ClipboardTypes looks up a name
  for every TARGETS atom: one GetAtomName round trip each without XDND, and a
  growing cache with it. TARGETS can be up to 64 MiB (16M atoms). Cap the list
  (for example the first 1024 targets). X11 clients can already disrupt each
  other, so this is not a security issue, but a buggy owner should not hang
  the app.
- **Nit**: widget/clipdata.go:168. RichText's HTML copy writes any link
  string into href, including `javascript:`. The value is escaped, so it
  cannot break out of the attribute, but drop hrefs whose scheme is not
  http, https, mailto or relative. Rich-text targets differ in how well they
  sanitize.
- **Nit**: window/winclip_windows.go:138. Formats go on the Windows clipboard
  in sorted MIME order ("image/png" before "text/html" before "text/plain").
  Windows readers that honour format order would prefer them in that order.
  Put the richest format first, then text.

Real-machine checks still owed: on Windows, copy and paste HTML with Word and
a browser, files from and to Explorer (CF_HDROP), and screenshots (DIBV5/PNG)
with Paint. On macOS, the same set with Finder, Safari and Preview.
