# Archive: radlib-go PLAN.md up to the radgo cutover

Frozen on Dec 20, 2026 (CT), when radlib-go and radui-go became one module, radgo. This is radlib-go's PLAN.md copied verbatim from the old `v2.1` branch (commit d9ced614), which holds the most detail. The copy on the old `main` (commit d4636f1f) differs in one line: the "Font matching, fallback, system fonts" row of the browser gap table, where main still says sysfont "does not read fontconfig" (v2.1 has the #347 fontconfig work). The live parts (open work, backlog, the documentation gate) are summarized in [../PLAN.md](../PLAN.md). Version numbers here are the old ones: 2.0 = radgo 0.2, 2.1 = 0.3, 2.2 = 0.4. Relative links below point to files as they were in radlib-go and may not resolve here.

---

# radlib-go: web-engine foundations plan

Decisions with dates, who decided and why: [DECISIONS.md](DECISIONS.md). Read it before starting; add a line when a decision is made.

## Plan after 1.0 (Josh, 2026-12-12 7:23 PM CT)

1. Finish 1.0 on both repos: done (radlib v1.0.0, radui v1.0.0, v1.0.1 tags).
2. Josh tests on his real machines: done for 1.0 (reports in project files `testing/`); his notes became 1.1.
3. 1.1: done (radlib v1.1.0, radui v1.1.0, 2026-12-13).
4. Josh folded the planned v1.1.1 into v1.2.0 (2026-12-14, 1:05 AM CT): no v1.1.1 release or tag; its items moved to v1.2.0.
5. 2.0 milestones for API changes are set up; the sample app step is open.

**Current status (2026-12-14):** radlib main 4ede687 and radui main 15feb36 are v1.2.0 content complete, waiting on Josh's
smoke tests (`testing/v1.2.0-smoke-tests.md`), then release gates and tags (radlib v1.2.0 first, then radui re-pins to it
and tags v1.2.0). Feature freeze is on (only v1.2.0, 2.0 and bug fixes). 2.0: radlib v2 d645313, radui v2 2f4126a; the
locked API breaks are done; fold-ins (net/socks, net/netrc, auth/sasl, net/ftp, sys/pty, encoding/terminfo, text/vt)
are merged into v2 only. A thorough bug hunt comes before the 2.0 tag. Last tags: radlib v1.1.0, radui v1.1.0.

## 2.0 (milestone v2.0.0, branch v2)

Fold-ins from contributing projects, merged into `v2` only (DECISIONS.md has the API decisions per package):

- net/socks (PR #215, branch v2-215-socks, Experimental): SOCKS4/4a/5/5h client dialer from gurl, reworked to API.md: `NewDialer(proxy *url.URL, *Options)` (unknown schemes are an error, not SOCKS5), ctx bounds the setup, `ErrHandshake`, `ErrAuth`, `*ReplyError`. Tested against an in-process fake proxy only.
- net/netrc (PR #216, branch v2-216-netrc, Experimental): .netrc lookup from gurl, reworked: `Lookup(host, *Options)` with `Options.Path`/`MaxSize` and `$NETRC`, `Entry.Account`, macdef bodies skipped (gurl skipped only the macro name, so lines of a macro could set credentials).
- auth/sasl (PR #217, branch v2-217-sasl, Experimental): SASL client mechanisms from gurl, moved from net/sasl to auth/ and reworked to a `Client` interface (`Start`, `Next`) over raw bytes; `NewClient(mech, Credentials)`, `Choose(offered, Credentials)`; OAUTHBEARER now escapes ',' and '=' in the user name (RFC 5801).
- PR #220 (RadTerm radterm#32, #52), new package sys/pty, Experimental: `Open`, `Start(c, *Options)` (`Options.Size`,
  `Options.NoCtty`; keeps the caller's other SysProcAttr fields; `ErrStdin` if c.Stdin is set with a controlling
  terminal), `SetSize`/`Size` (Winsize by value), `ForegroundPgrp`. Linux tested; macOS backend added (ptmx ioctls
  TIOCPTYGRANT/UNLK/GNAME, as creack/pty and libc do), builds, not run on a Mac. Every other system, Windows included,
  returns `ErrUnsupported` (the PR built on Linux only, so importing it broke other builds). Windows ConPTY: not in 2.0
  (lead decision, 2026-12-14); os/exec cannot attach a pseudo console (PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE), so it
  would need its own process start and handle type. Close unblocking a pending Read is tested on Linux only. Branch
  v2-220-pty.
- PR #221 (RadTerm radterm#32, #52), new package encoding/terminfo, Experimental: `Parse` reads compiled entries in
  both ncurses formats (classic 16-bit and the 32-bit format ncurses 6.1+ writes, which is what a current
  /usr/share/terminfo/x/xterm-256color is) with the extended section; `Entry.Nums` is `[]int32`; extended booleans,
  numbers and strings are maps of the capabilities that are set. `Install(dir, name, compiled)` validates the name and
  the entry and writes inside dir only (os.Root, random O_EXCL temporary file, rename). Checked against ncurses 6.4
  infocmp (TestInfocmp, gated on TERMINFO_INFOCMP_DIR): 41 installed entries plus the testdata entries. Branch
  v2-221-terminfo. TODO(go1.25): finish Install's rename inside the os.Root (root.Rename) when go.mod reaches 1.25.
- #222 sys/keyring, sys/notify (locked break L3, reviews/v2.0.0-api-break-list.md): a zero `Options.CallTimeout` (and nil Options) now means `DefaultCallTimeout` (25 s per request) instead of no bound; negative means no bound; `RecommendedCallTimeout` is renamed `DefaultCallTimeout`. A ctx deadline still wins; the keyring prompt wait stays bounded only by ctx. Branch `v2-222-calltimeout`; api-breaks.txt has the API and behaviour lines; notes in `release/v2.0.0-notes.md`. Tested against the fake services only.
- sys/notify, sys/tray bug hunt V1/V3/V4 (branch `v2-bughunt-notify`): notify.New with a zero CallTimeout and no ctx deadline gives each backend attempt its own 5 s bound (1.x behaviour), not 25 s; notify.New and tray.New wrap ctx.Err() on a canceled or expired ctx and dial the bus with `SessionClientContext(ctx)`; tray doc says the dial default is 2 s.
- net/ftp (PR #218, branch v2-218-ftp, Experimental): FTP/FTPS client from gurl, reworked from a curl-shaped `Session.Run` (curl exit codes and option names) to `Dial(ctx, addr, *Options)` and a `Conn` with one method per operation, `*ReplyError`, ctx on every call, bounded replies and listings. Review fixes (reviews/radlib-go-v2-218-ftp.md): Close no longer waits for a call blocked in network I/O (B1); active mode reads the control connection while accepting, so a 425 ends the wait (B2); tests for the active-mode peer check, TLS session resumption on data connections and the per-line reply cost; Security doc notes undetected FTPS truncation. Not yet: ASCII-mode transfers, MLSD. Tested against an in-process fake server only.
- net/ftp review N7-N9 (branch `v2-218-ftp-nits`): Read on a Retrieve reader after Close returns ErrClosed; Conn lock comment and a long doc line fixed.
- v2 bug hunt net (branch `v2-bughunt-net`): N1 net/ftp Retrieve reader Close concurrent with a blocked Read no longer runs finish twice (sync.Once, mutex-guarded state); N2/N3/N4 MaxListSize, MaxReplySize and netrc MaxSize at the type's maximum no longer overflow; N5 a 1xx reply to a non-transfer command (`expect`) fails the Conn instead of shifting later replies; N6 active mode one-connection behaviour documented, IPv6 zone kept when listening (not run on a real link-local network).
- text/vt, text/vt/keys (RadTerm PR #219, branch `v2-219-vt`): experimental terminal emulator core. Reworked for the library: `NewScreen(cols, rows, *Options)` (OnReply, Scrollback, MaxImageBytes, FileMedia, Version, TermName, PointerShapeKnown) replaces the reply argument and the package variables `Version` and `PointerShapeKnown`; XTVERSION and XTGETTCAP no longer name RadTerm; kitty file media is off by default; parser and graphics limits added (intermediate bytes, oversized DCS/APC dropped, image and placement counts, placement size, cell pixels, 32-bit safe arithmetic). Review fix round (reviews/radlib-go-v2-219-vt.md B1, R1-R4, S1-S4): one image is bounded by min(DefaultMaxImageBytes, MaxImageBytes) as RGBA before it is decoded (EFBIG; sixel drawing past it is dropped) and `image/sixel.DecodeOptions(data, *Options{MaxSide, MaxPixels})` is added for that (additive); `DefaultMaxImageBytes` is 64 MiB; cluster and link tables are per Screen (`(*Screen).ClusterText`, `Base`, `LinkURI`, `CellText(Cell)` replace the package functions and `Cell.Text`) and reclaim unused ids when full; `keys.Options` is `keys.Modes` (evdev codes kept, key space documented per function); NOTICE lists the kitty placeholder diacritics; parser buffers are released after a big string, zlib over the limit is refused, the base64 payload is decoded without a copy.
- text/vt review S5/N4 (branch `v2-219-vt-followup`): tests that reclaim keeps a saved-cursor link, the edit stash and the decoded-line cache; the Cell and package docs warn that a Cell copied out may read differently after reclaim.
- text/vt bug hunt (branch `v2-bughunt-vt`, reviews/bughunt-v2-radlib-term.md): T2 LastOutput returns ok=false when C and D are at the same place (no output); T3 Text writes a blank for a spacer cell mid-row (only the spacer ending a wrapped row is skipped); T5 OSC 133 D exit status parsed as 32 bits, so PromptMark and CommandEvent agree and an out-of-range status gives HasExit false on every platform. Regression tests in shellint_test.go; bh2-* FuzzScreen seeds added.
- encoding/ics (#213, branch v2-213-ics, Experimental): iCalendar (RFC 5545) reader and writer with limits for untrusted input; review fixes for quadratic unfolding, list-parameter memory and FormatDuration(MinInt64). Big review (reviews/bigreview-v2-radlib.md): TimeProperty writes time.Local and unnamed zones as UTC instead of TZID=Local.
- sys/trash (#214, branch v2-214-trash, Experimental): `Move(ctx, path)` to the Trash or Recycle Bin, never deleting; freedesktop.org spec on Linux/BSD (renameat2 NOREPLACE), Trash portal inside Flatpak/Snap (fake portal only), IFileOperation on Windows and NSFileManager on macOS (both untested).
- font/color (#178, branch v2-178-clipbox): `Font.ClipBox(g)` (additive).
- review lows (branch v2-review-lows): storage/kv new `ErrNeedsReopen`, wrapped by the failed-commit error and later write errors; sys/trash errors from a ctx that ends during the portal call also satisfy `errors.Is(err, ctx.Err())`; encoding/ics accepts leap second 60 in DATE-TIME and rejects `P1W2D`/`P1WT1H`.
- Release notes draft: `release/v2.0.0-notes.md`.

## v1.2.0 (milestone v1.2.0)

- #201 archive/sevenzip: the PPMd option check in NewWriter resolves options through new `internal/ppmdopt` instead of building a full ppmd.Writer (no allocation; error texts and `ppmd.ErrProps` unchanged). Branch fix/201-sevenzip-ppmd-check.
- bughunt2 H2 doc/epub: `Book.Text` emits a repeated spine item once. H3 doc/odf: total `text:s` expansion per part capped at 16 Mi spaces. H4 doc/xlsx: over-long (>8192 byte) shared-formula copies are charged to a 64 MiB per-reader budget (ErrTooLarge). M2 doc/docx, M3 doc/xlsx, M4 image/svg: linear text accumulation (was quadratic per CharData token); docx field instructions capped at 1 MiB. Branch fix/h2-doc-bounds.
- #98 docs accuracy pass (net/* WebRTC packages, text/fuzzy, image/svg, compress/bsdiff); doc only. Branch docs/v1.2-sweep.
- review lows: media/mp4 streaming resets the bare-sample budget per fragment (long unbounded fragmented streams no longer hit ErrFormat after ~4.2M samples); doc/xlsx ErrTooLarge text no longer says "use Sheet.Rows"; doc/epub `Book.Text` and app/update (Windows aside file is not hidden) docs corrected; storage/kv failed-commit message reworded. Branch fix/review-lows.
- #202 tests: remaining context.WithTimeout bounds go through testutil.ScaleMax. #54 tests: table tests for nine low-coverage packages. Test only.
- bughunt-v2 T1 image/sixel: the column advance is clamped past maxSide, so repeated huge `!n` counts no longer overflow int and panic on 32-bit (GOARCH=386). Branch fix/sixel-386.
- bughunt-v2 T4 image/sixel: HLS lightness and saturation are clamped to 0..100 before conversion (no out-of-range float to uint8). Branch fix/sixel-386.
- bughunt-v2 V5 text/atom: NewTable doc now states that a duplicate name keeps its own atom number (Lookup returns the first). Doc only. Branch fix/sixel-386.
- bughunt-2 H1 encoding/sqlite: a header page count larger than the file is no longer believed, and an overflow chain tracks visited pages, so a 1 KB file with a self-pointing overflow page returns an error instead of exhausting memory. Branch fix/h2-binary-bounds.
- bughunt-2 H5 media/mp4: samples from `trun` boxes with no per-sample fields are counted across the whole file against the file-size limit. Branch fix/h2-binary-bounds.
- bughunt-2 M1 media/mp4: `stsc` runs with zero samples per chunk are skipped, not walked chunk by chunk (was quadratic). Branch fix/h2-binary-bounds.
- bughunt-2 L1 encoding/vcard: 2.1 quoted-printable line joining uses the same parameter parse as the decoder (a parameter that only contains the words no longer counts). Branch fix/h2-binary-bounds.
- bughunt-2 L2 image/apng: `NumPlays` is clamped to 2^31-1 (was negative on 386). Branch fix/h2-binary-bounds.
- #121 unicode/segment (RadTerm radterm#6): new `GraphemeState` (uint32; layout unspecified) with `Next(r) (GraphemeState, bool)`
  segments text one code point at a time with exactly the boundaries of `FirstGrapheme`/`Graphemes`; `GraphemePlain`
  is the state after an ordinary character (printable ASCII keeps it). Additive. Branch takeover/136-grapheme-state.
- #126 font/sysfont, font/sfnt: `sysfont.Index` (`NewIndex(fonts, *IndexOptions)`, `Fonts(r)`, `Match(r, families, weight,
  italic)`) finds installed fonts whose cmap has a character, for fallback without `fc-match :charset=`; sfnt gets
  `RuneRange`, `RangeSet.Contains`, `Font.Coverage`, `ReadCoverage(r, i, maxGroups)`, `DefaultMaxCmapGroups`,
  `ErrTooLarge` (fontset sketch P1). Additive. Branch takeover/141-sysfont-coverage.
- #203 encoding/urilist: `FilePathWith(uri, *PathOptions)` with `PathOptions.LocalOnly` refuses non-local hosts (no UNC
  paths on Windows). Additive. Branch fix/203-urilist-filepath.
- #204 net/ssh: a failed OpenSession no longer leaves its channel tracked by the Client. Behaviour change:
  OpenSession(Context) now returns a nil *Channel with the error when the connection fails right after the server
  confirms the open (before: a non-nil channel plus the error). Branch fix/204-ssh-opensession-leak.
- #208 net/ssh: the first transport write error fails the whole Client and closes the conn; pending and later calls
  return that error (a server *DisconnectError read first is kept). Behaviour changes: any write error fails the
  Client, including a timeout from the caller's own conn deadline; a second Close (or Close after the Client closed
  the conn) returns nil instead of "use of closed network connection"; NewClient/NewClientContext may close the
  caller's conn on a failed handshake or auth write (closing it again is safe). Branch fix/208-ssh-write-fail.
- #199 sys/dbus: `(*Conn).PeerUID() (int, error)`, the bus daemon's uid from SO_PEERCRED on the connection's own socket
  (Linux; errors.ErrUnsupported elsewhere; `ErrNotUnixSocket` for a non-Unix connection). For radui #80 (IBus) and #107 (AT-SPI) peer checks. Branch feat/199-dbus-peercred.
- sys/ffi, sys/ffi/dynlink (#161, Experimental): linux/386 backend (i386 System V cdecl, x87 float results, struct
  results through a hidden pointer) with the same API as linux/amd64, plus `Frame.Int64`, `Frame.Float32`,
  `Frame.Int64Result` and `Frame.Float32Result` on both Linux backends. dynlink's fake cgo runs on linux/386 and
  binds versioned i386 glibc symbols. Tests call 32-bit libc and libm.
- #118 sys/ffi (Experimental, PR #129): `Frame.Float32` and `Float32Result` on darwin too (darwin/arm64 packs
  4-byte stack arguments two to a slot), plus `Frame.Int32`, `Uint32`, `Int32Result` and `Uint32Result` on every
  backend. Darwin is built and vetted only (not run on a Mac). Branch takeover/129-ffi-float32.
- #119 sys/ffi/dynlink (Experimental, PR #142): live EGL/GLES 2 test on Mesa llvmpipe (surfaceless; glClearColor,
  glUniform4f, glReadPixels) and a CI `ffi-live` job with Mesa installed (`RADLIB_FFI_LIVE=require` fails instead of
  skipping, EGL and Vulkan). Docs list the tested platforms, glibc and Go releases; still "not ready for use in
  applications" (Josh, 2026-12-12). Branch takeover/142-ffi-linux-promote.
- #200 auth/oidc, auth/jose: Verify passes the caller's ctx to key fetching (jose.VerifyContext/KeyFuncContext); new
  `jose.VerifyOptions.MaxCandidateKeys` (default `DefaultMaxCandidateKeys` = 16; negative = no limit). Behaviour change: a
  token without kid whose KeySet offers more than 16 fitting keys now fails with ErrTooLarge.
- #115, #116, #117 encoding/toml (PR #132, RadTerm): new `Decoder.DecodeMetadata(v) (*Metadata, error)` with
  `Metadata.Keys`, `Undecoded`, `IsDefined` and `Key{Line, Column}`/`Path()`; `*DecodeError` gains `Line`/`Column`.
  Behaviour changes: the DecodeError message starts "toml: line N, column M: " when known; a *DecodeError returned by
  an Unmarshaler comes back as a positioned copy that unwraps to it (errors.Is matches, == does not); a failing Unmarshal parses twice to
  find the position; finite floats past float64's range (`1e400`) are a ParseError (were ±Inf). Branch
  takeover/132-toml-metadata.
- #206 auth/jose: `DecryptOptions.MaxCandidateKeys` (default `DefaultMaxCandidateKeys`, 16) caps the keys Decrypt tries
  per recipient, like Verify. Behaviour change: Decrypt of a token without kid against a KeySet with more than 16
  fitting keys now fails with ErrTooLarge.
- #207 auth/oidc: RemoteKeySet runs one JWKS fetch at a time, detached from the caller's ctx (bounded by Client.Timeout
  or new `DefaultFetchTimeout`, 30 s); callers wait only until their ctx is done. An expired cache is served at once
  while it refreshes in the background (behaviour change: before, the caller waited for the refresh).
- #209 doc/markdown: `Options.MaxNodes` (default `DefaultMaxNodes` = 524,288; negative = no limit) bounds the nodes
  of one document. Past it Parse keeps the rest as plain text (a block cut: one final paragraph; an inline cut: the
  rest of the block); Parse has no error result. Hostile input at the default: about 200 MB, was 350-500 B per input
  byte. Also: GFM `www.` autolinks were quadratic in a text of many of them. Branch fix/209-markdown-node-budget.
- sys/fileop (PR #133, Experimental): new package. File-manager `Copy`, `Move`, `Remove` with progress, cancellation,
  conflict `Resolution`s and a cross-device copy-and-delete fallback; built to avoid data loss (temp file + rename,
  replaced items set aside until the new one is complete, Move removes sources last). Branch takeover/133-fileop.
- #210 doc/markdown: runs of blank lines in deeply nested lists and footnote definitions parse in linear time (64 KB
  took about 24 s, now about 10 ms): as in cmark, a blank line after another stops at the first list it reaches. No
  API or output change; no depth cap needed. Branch fix/210-markdown-nested-lists.
- #211 doc/markdown: new `ParseErr(src, opt) (*Node, error)` returns Parse's tree plus an error wrapping new
  `ErrTooLarge` when `Options.MaxNodes` cut the document or `Options.MaxPaddedCells` ended a table. Additive.
- #212 doc/markdown: with GFM autolinks, Link and Text offsets are right after entities, backslash escapes and Smart
  punctuation (they could point past the end of the source with Smart on, or at the wrong bytes), and in table cells
  after an escaped `\|` (#223); task-list text after an entity too. No output change. Branch fix/211-212-markdown
  (both; tables: fix/223-table-escape-offsets).
- #223 doc/markdown: in a table cell with escaped `\|`, TableCell End and Text/Link offsets after the escape are no
  longer one byte early per escape (the cell's content map now has spans around each escape, and plain text runs end
  at them). No API or output change (HTML byte-identical to main on 400,000 random table inputs x 2 option sets).
  Branch fix/223-table-escape-offsets.
- #170 net/mimesniff: isMP4 no longer matches ftyp box sizes of 2^31 and over on 32-bit platforms; 386 seed tests for
  snappy, apng, mimesniff. Branch test/170-386-length-seeds.
- #123 font/sfnt: variable TrueType fonts through main's `Font.Instance`: gvar outlines (IUP, phantom points), HVAR or
  phantom-point advances, MVAR metrics, avar 2, Style from wght/ital/slnt; new `Font.AdvanceWidth` and
  `Font.NormalizedCoords`. Branch takeover/162-sfnt-variations (PR #162). Behaviour changes against v1.1:
  - a TrueType font's `Instance` used to draw and measure as the default instance; it now varies outlines, advances
    and side bearings;
  - CFF2 instances get the new coordinate pipeline (float32 normalization, HarfBuzz segment-map rules, avar 2 deltas,
    avar applied even when its axis count differs from fvar's), so their outlines and advances can move slightly,
    and they now vary Metrics and Style too;
  - `GlyphAdvance`'s lsb varies at an instance (HVAR lsb map, or the TrueType outline's xMin, which costs a glyph
    load); `AdvanceWidth` gives the advance alone;
  - a region axis with coordinate 0 and an invalid (start, peak, end) now scales by 0, as in HarfBuzz (was 1);
  - a glyf outline whose points overflow float32 (nested 2x2 transforms) is now ErrMalformed, as CFF already was;
  - doc/pdf `AddFont` refuses a non-default instance (ErrUnsupported).
- #124 font/shape (PR #163): `NewFont(sf.Instance(...))` shapes that instance as HarfBuzz does: varied advances,
  GPOS ValueRecord and anchor VariationIndex deltas (GDEF 1.3 store), varied glyph extents, GSUB/GPOS
  FeatureVariations. No new API. Behaviour changes: shaping an instance varies positions and may pick other feature
  tables (rvrn), also at the default instance when a record holds there; static fonts are unchanged. Branch
  takeover/163-shape-variations.
  Hostile stores (review fix round): a store that HarfBuzz's sanitizer would charge more than 64 per byte (at least
  16,384; aliased or overlapping item data) has no deltas in shape/color; many-region rows are computed once and
  only rows that exist are remembered. An item variation store of 6 or 7 bytes is now ErrMalformed in sfnt (was
  a store with no items), as HarfBuzz's minimum size of 8.
- #124 font/color (PR #166): `color.New(sf.Instance(...))` paints that instance as HarfBuzz does: PaintVar* formats,
  VarColorStop and ClipBox format 2 take their deltas from COLR's item variation store (through its DeltaSetIndexMap).
  No new API. Behaviour change: variable COLR v1 fonts at an instance no longer paint the default instance. Branch
  takeover/166-color-variations.
- #176 image/gfx (RadTerm radterm#16, PR #177): `RasterizeMaskClip(p, m, tol, clip)` and a reusable `Rasterizer`
  (`Rasterize`, `RasterizeClip` into a caller's `*Mask`; 0 allocations warm). Clip-invariant: for paths within
  RasterizeMask's 16384 px limit the mask is exactly RasterizeMask's cut to clip; larger paths (COLRv1 backgrounds)
  are framed by clip, so memory follows clip. Additive. Branch takeover/177-gfx-clip-rasterizer.
- sys/fileop bug hunt H1 (high, bughunt-v1.2-radlib-sys-net.md): on a case-insensitive destination "README" and
  "Readme" are both kept ("Readme (2)"); before, the second silently replaced the first and a cross-device Move then
  removed both sources. Branch fix/fileop-bughunt.
- sys/fileop bug hunt M1: Replace (asked or remembered) never replaces or merges into an item the same call wrote;
  the later source is written next to it as KeepBoth, without asking. Behaviour change. Branch fix/fileop-bughunt.
- sys/fileop bug hunt M2: Copy no longer fails when the destination refuses chmod (gvfs MTP/SMB, some sshfs); the
  error is ignored like Chtimes'. Branch fix/fileop-bughunt.
- sys/fileop bug hunt L1: KeepBoth numbers by the new item's kind ("report (2).pdf" next to a folder "report.pdf").
  Branch fix/fileop-bughunt.
- sys/fileop bug hunt L2: a merging Move onto a hard link of the source entry removes the source name instead of
  leaving it behind. Branch fix/fileop-bughunt.
- sys/fileop bug hunt L3: Move drops a source inside an earlier source (or named twice) instead of failing after
  moving it. Branch fix/fileop-bughunt.
- sys/fileop review S1 (fix/fileop-bughunt): a case-variant conflict with an item that existed before the call (the
  user's "Photos" after the call made "Docs") is asked about again; only names this call wrote that differ by letter
  case can count as its own. Branch fix/fileop-bughunt.
- sys/fileop review S2: Move([link, link/x]) no longer returns nil with x left behind; only sources inside real
  folders of an earlier source are dropped. Branch fix/fileop-bughunt.
- sys/fileop review S3: a merge keeps only the written names (no FileInfo, no extra Lstat per item): ~70 B instead of
  ~315 B per item over main. Branch fix/fileop-bughunt.
- sys/fileop review N3/N4: when dst is not listed in the folder, `ours` compares identity with every name written
  there (NTFS dotless i); a default-run stand-in test covers non-ASCII case folding. Branch fix/fileop-fold-nits.
- sys/fileop M9 (Mac smoke 2026-12-14, test only): TestCaseInsensitiveDestination/Merge wrote "README" and "Readme"
  into one source folder under t.TempDir(), which folds case on APFS (and NTFS), so "upper"/"upper x" were overwritten
  before the copy; fileop itself copied what existed. Where the temp folder folds names the variants are now separate
  sources; new default-run TestCaseFoldSeparateSources runs that form on stand-in lookups. Branch fix/m9-fileop-casefold.
- sys/fileop bug hunt L4: the counting and movability walks stop on cancel. Branch fix/fileop-bughunt.
- sys/fileop bug hunt L5: doc says Copy and cross-device Move drop alternate data streams and the Mark of the Web /
  macOS quarantine. Branch fix/fileop-bughunt.
- bughunt F1 font/sfnt: gvar glyph offsets are computed in 64 bits, so offsets of 2^31 and up no longer wrap on 386 into bytes inside the table (same result as amd64). Branch fix/bughunt-lows.
- bughunt F2 font/sfnt: `Metrics` at a variable instance adds the MVAR xhgt/cpht deltas whenever OS/2 is v2+ and long enough, even from a default of 0, as HarfBuzz does. Branch fix/bughunt-lows.
- bughunt L6 sys/ffi: `Open` and `Sym` pin the OS thread around dlopen/dlsym and the dlerror read (linux and darwin). Branch fix/bughunt-lows.
- bughunt2 C1 net/turn (high): over TCP/TLS a STUN length field over 65524 no longer panics the reader goroutine (buffer sized for 20+65535). Branch fix/h2-net.
- bughunt2 C2 net/websocket: the message reader holds the read lock, so Close from another goroutine no longer drains the stream beside a reader that is mid-message (data race); it closes without waiting, as documented. Branch fix/h2-net.
- bughunt2 C3 net/doh: `LookupIP` of an internationalized name matches answers against the A-label it sent (was always "no such host"). Branch fix/h2-net.
- bughunt2 C4 net/httpcache: an empty `Request.Method` is GET (was forwarded as unsafe and deleted the cached entry). Branch fix/h2-net.
- bughunt2 C5 net/httpcache: a HEAD that revalidates and gets a 200 keeps the stored GET response. Branch fix/h2-net.
- bughunt2 C6 net/turn: Close no longer writes the Transactor's Rc while maintain or a channel bind is in `Do` (data race); its 2 s context bounds the final Refresh. Branch fix/h2-net.
- bughunt2 K1 storage/kv: a commit whose meta page write or the sync after it fails leaves the DB refusing writes (Begin(true) returns that error) until it is closed and reopened; before, the next write reused the failed commit's pages, which a reopen could read (Check: page used by a bucket and the free list). Reads keep working. Branch fix/h2-sys.
- bughunt2 M1 sys/idle, sys/power: an empty D-Bus reply (screen saver, Mutter, logind) no longer panics Time, Locked or Inhibit. Branch fix/h2-sys.
- bughunt2 M2 app/update: on Windows, Apply moves the target aside before moving the update in (a running exe cannot be replaced, only renamed); the next Download or Apply removes the aside file. **Josh (Windows):** build `GOOS=windows go test -c -o update.test.exe ./app/update`, run `update.test.exe -test.run "ApplyRunningExecutable|ApplyAside" -test.v` from a normal folder; both must PASS (the first replaces the running test exe). Untested on real Windows. Branch fix/h2-sys.
- bughunt2 L1 sys/idle: Watch keeps one bus connection per bus between polls (was a new session, and on fallback system, connection every poll). Branch fix/h2-sys.
- bughunt2 L2 sys/power: a tiny POWER_NOW/CURRENT_NOW no longer gives a wrapped TimeToEmpty/TimeToFull (-2562047h on amd64); out-of-range, NaN or negative estimates are 0 (unknown). Branch fix/h2-sys.
- bughunt2 L3 sys/netmon: the netlink/routing-socket reader keeps going after ENOBUFS (buffer overflow in a burst) and reports a change; before, events stopped silently. Branch fix/h2-sys.
- bughunt2 L4 intl/number: FormatString exponents saturate: past float64's range is infinity whatever the exponent, a zero mantissa is zero, a nonzero value below 1e-100000 formats by fraction-digit rounding (still an error with significant digits or scientific notation). Branch fix/h2-sys.

## Team and order of work (set 2026-12-09, lead; no library work starts until Josh says go)

**Team.** The project runs on the Rad Engineering Team plugin. Every worker loads its matching `engineer-` skill, replies in the shared handoff format, and never merges its own work.

| Role | Default model |
|---|---|
| lead | Opus |
| senior | Opus (Fable only for the hardest work) |
| junior | Sonnet (Haiku for mechanical work) |
| reviewer | Fable 5.2 medium, a standing thread (Opus for small diffs) |
| QA | Opus |
| security auditor | Fable |
| release | Sonnet |

The reviewer is never weaker than the author. Decisions are logged in [DECISIONS.md](DECISIONS.md).

Current task state: [TASKS.md](TASKS.md) (copy of the project's list, kept in step by the lead).

**Status (2026-12-09, 2:42 PM CT, Josh):** no release work for now, so v0.5.0 release prep is on hold; the version match with the other library still stands. Keep TASKS.md, DECISIONS.md and this file current so handoff is easy, and remove done or stale items as they merge. This team reviews and merges the open branches of both teams, except the ones handed to the other team (see DECISIONS.md, 2:42 PM CT). The senior's API sketches for tasks 21, 22 and 23 are at 9bf475f, ce9e316 and cab8bc4 and wait for the reviewer.

**Order of work** (Josh, handoff-2026-12-09.md section 0). A later tier does not start while an earlier tier has items that can be acted on.
1. Get familiar: read the handoff, both PLAN.md files, API.md, DECISIONS.md and the open branches and PRs.
2. Bugs and fixes: crashes, wrong behaviour and security first.
3. Minor modifications: doc-gate gaps, API consistency, merging or closing finished branches.
4. Major modifications: API breaks and restructures, then releases (radlib v0.5.0, radui v0.5.0 matched).
5. Features.

**Ready briefs, radlib-go** (role, model; the lead may change a model per task). Refreshed 2026-12-09 against the real branch list. Already merged and gone from the list: PR #9 `fix/outlinetext-holes-topo`, `fix/win32-call-escape`, `fix/dxf-zero-height-text`, `fix/textenc-html-doc`, `be/fix-zstd-window`, `be/web-origin`, `au/sys-ffi-objc-3`, `fix/app-build-v2-review`, `fix/cleanup-merge-wrap`, `fix/ffi-stubcount-dynlink`, `fix/p2c-nearest-lineweight`, `au/doc-pdf`, `au/encoding-app`, `be/docs-http3`, `be/docs-httpcache`. Gone entirely (merged and deleted): `fix/yaml-alias-budget`, `fix/websocket-oidc`, `fix/unicode-bugs`.
- Tier 1: familiarize. Each worker reads the files above first.
- Tier 2, bugs and fixes (all review work: reviewer, Fable medium, one branch at a time, regression test shown failing without the fix):
  - `fix/dxf-followups` (2 commits): both patches were already on main, so there was nothing to review; the branch is gone. `be/fix-http3-path` and `be/fix-httpcache-status` were the same case and the reviewer deleted them on 2026-12-09 (their documentation-gate commits are on main through `be/docs-http3` and `be/docs-httpcache`).
  - Open items on main to check, then a senior (Opus) only if still open: the DXF zero-height text and `EncodeFile` HTML-mode items are merged (`fix/dxf-zero-height-text`, `fix/textenc-html-doc`); the reviewer confirms in the code.
  - Security pass over the new parsers and network code after the fixes: security auditor, Fable.
- Tier 3, minor:
  - Review and merge the documentation and audit branches: `au/docs-p2c-drawing`, `au/docs-p2c-cleanup`, `au/docs-p2c-pdf` (combined on `jr/docs-p2c`), `au/api-review`, `au/sys-desktop`, `au/markdown-gfx`: reviewer, Fable medium (Opus for the small ones). `au/docs-used`, `au/fuzz-net`, `au/fuzz-formats`, `au/image-webp-exif`, `au/intl-tables`, `au/zstd-squashfs`, `au/text` and `au/web-html-css` are no longer on the remote. Branches that only add PLAN notes are folded into PLAN.md by a junior (Sonnet).
  - `au/sys-ffi-objc` and `au/sys-ffi-objc-2` (23 commits each, differ from each other; `au/sys-ffi-objc-3` is merged): reviewer decides what is left, keeps at most one, deletes the other.
  - `be/fetch-core` (4 commits, WIP): keep as the web/fetch pick-up point; `be/web-origin` is merged and gone.
  - `be/httpencoding` (1 commit, not on main) next to the `be/sketch-httpencoding` sketch (6 commits, signed off): reviewer, Fable medium, checks what it is and reviews or closes it.
  - Documentation-gate audit (used packages, browser packages, rest), checking accuracy: junior, Sonnet, reviewer checking.
  - AppImage runtime checksum pin in `build.go` (`AppSpec.AppImage.RuntimeSHA256`): junior, Sonnet.
  - Record each paused `sketch/*` and `be/sketch-*` branch (btree, diff, displaylist, fetch-origin, font-match, fuzzy, geom, glob, image-ico-bmp-incremental, js-engine, jsonc, jsonpatch, lru, msgpack, semver, web-csp, web-dom, web-layout, eventloop, httpencoding, wpt) in PLAN.md as a planned item linking its branch: junior, Sonnet.
  - Delete merged branches: junior, Haiku.
- Tier 4, major:
  - `remove/v0.4.0-legacy` (1 commit; net/ntlm, crypto/md4, net/bloburl): needs Josh's decision first, then senior, Opus, with a release note.
  - `tk/apicompat` (API compatibility check against the last tag): merged as internal/apicompat (ce78704); branch gone.
  - API review list and `api-breaks.txt` for v0.5.0, from `au/api-review`: senior, Opus, with the reviewer.
  - v0.5.0: QA, Opus, runs the checks (including `go test -race`); release, Sonnet, tags only after the reviewer confirms every commit since v0.4.0 was reviewed and Josh says yes.
- Tier 5, features (each starts with a reviewed API sketch; huge browser features stay paused until Josh says):
  - Repo-survey fold-ins: wait for Josh's pick.
  - `feat/dwg` (7 commits, unverified items listed): not merged until provenance is confirmed (ODA spec only, no LibreDWG); the clean-room writer is a senior (Opus) session that never saw LibreDWG.
  - JS engine (`sketch/js-engine`), web/* (`be/fetch-core`, `sketch/web-*`), storage/*, text/* sketches: senior, Opus; the JS engine is staged across workers.

> **Josh's guiding line (2026-12-08, via the lead PM):** "Basically the radlib and radui should be moving towards a beautiful library set right now at light speed but also following our rules and correctness ideals."
> In practice: maximum speed through more parallel builder-and-reviewer pairs, never by skipping steps. An API sketch is reviewed before code; then branch, independent review, merge. Correctness and a clean, consistent API come first; naming, error handling, docs and package layout stay consistent across both libraries. If reviews queue up, add reviewers or slow the builders; never thin out a review.

> **Documentation gate (merge gate, both libraries; Josh via the lead PM, 2026-12-08 9:31 PM CST):** "Also, please make sure everything that's being done in the libraries are documented well. I don't want to end up with an API that can only be reasoned about by learning the whole library lol"
> 1. **Package doc.** Every package says what it is for, when to use it and when not to, and gives a short quick start a newcomer can follow without reading other packages.
> 2. **Godoc.** Every exported identifier has godoc covering behaviour, errors, concurrency safety, ownership and lifetime, zero values, and units.
> 3. **Examples.** Every package of real size has at least one runnable Example test (Example_xxx), so the docs are compile-checked.
> 4. **Self-contained.** A package is understandable on its own. Cross-package concepts (origin, display list, DOM node and the like) get one canonical doc page that the others link to.
> 5. **Sketches and reviews.** API sketches include the planned package doc. Reviewers reject any branch where a public API isn't documented, or where using it needs knowledge from outside its own docs.
> 6. **Backfill.** The audit worker runs a docs pass that lists the packages failing items 1-3 and fixes them in this order: used packages, then browser packages, then the rest.
> 7. **Top-level guide.** Each repo gets a guide (README or doc.go) with a map of the package areas and where to start.
>
> **Documentation gate, additions (Josh, 2026-12-08 10:50 PM CST, restated):** the gate above is a required merge gate and reviewers enforce it. Specifics:
> - Package docs give purpose, when to use it, and a standalone quick start. Every export documents errors, concurrency safety and units.
> - Runnable Examples for every package of real size. A concept shared by many packages gets one explanation page that the others link to.
> - Reviewers reject undocumented or context-dependent interfaces.
> - The doc audit goes: packages the apps use, then browser packages, then the rest. It checks that docs are accurate (match behaviour, units, errors), not only present.
> - Each library has a top-level guide (README or doc.go) with a map of the areas and where to start.

## v0.5.0 board (2026-12-09 10:45 AM CT, lead)

Roster and flow: [TEAM.md](TEAM.md). Only today's plan runs (DECISIONS.md, Josh's standing feature pause).

**Gates before the tag** (owner → next step):
- tk/apicompat: merged as internal/apicompat (ce78704); branch gone.
- fix/v050-race-timing (radlib; branch gone): race-only time scale for web/css and doc/markdown, plus the cubic nested-list fix 8ee3e4d (lead's Opus senior thread): merged 2869dbe.
- fix/v050-radui-race (radui): merged 4067794 (branch gone); test clock for TestDamageRepaint, linux/386 vet step.
- a11y crash guards properties-set, index-in-parent, close-once (radui): approved → QA. darwin-class is a refactor only; it waits for a Mac run.
- Fail-open security fixes: webauthn, pkcs12, regex BacktrackLimit 0, matroska (Toolkit senior) → reviewer → QA → security-auditor confirms.
- jr/v050-sys-experimental: merged d8c393e (branch gone).
- Security audit of v0.4.0..main / v0.3.0..main (security-auditor) → verdict to lead.
- Release checklist and notes (release, branch rel/v050) → lead.
- QA full `go test -race ./...` on both mains after the above merge.
- radui go.mod bumped to radlib v0.5.0 in radui's release commit.

**In review, not gating:** radui fix/pdfcanvas-actualtext (approved with comment-only nits → QA), fix/a11y-env-parse, ui/widget-godoc; radlib au/docs-p2c-drawing, -cleanup, -pdf (author was Audits, now QA: findings go to the junior).

**Bugs queued (tier 2), unassigned until a gate frees a worker:**
- cad/dxf Write panics on a typed-nil entity (confirmed by QA).
- archive/extract MaxBytes/MaxFiles 0 means "no limit" (fails open; security).
- cad/cleanup: a NaN ArcOptions value turns off the deviation check.
- doc/pdf Writer.Image may overflow on a huge image.Uniform (unproven).
- font/outlinetext Options.Debug written from worker goroutines (possible race; QA sweep covers it).
- doc/pdf: ActualText marked content, so radui pdfexport stops depending on per-document ToUnicode for reordered clusters (reviewer note on fix/pdfcanvas-actualtext).
- text/bidi zero Result Offset(0) panic; "\r\n" counted as two paragraph separators (junior, queued).
- compress/zstd/zstd.test, a 6 MB test binary, is committed on main.

**Docs queued (tier 3), after the gates:** gfx.ParseColor error-text godoc (radlib) then `go generate` in radui gfx; radui widget setter/accessor docs (~100) and platform/wayland binding docs (~350); a radui "UI goroutine and threading" page (documentation gate item 4).

**Parked, idle:** radui ui/a11y-audit (9567494), ui/hidpi-keys (6fdfb97); radlib docs-guide notes and docs-js-ast (local to QA); A11Y parity; GPU; DWG.

## Documentation gate: au/encoding-app (2026-12-08 11:05 PM CST)

Done on the branch (review of 59182cb): plist.Marshal documents the cycle
error, the 512 nesting cap, the MarshalPlist nesting error and the XML year
range 0000-9999; the plist package doc states the XML integer syntax;
Instance.Close documents that it interrupts connections waiting to read and
that a peer's message cut off by Close is dropped.

General-purpose libraries, including every reusable piece of the niton
browser engine: HTML, DOM, CSS, layout, fetch, the JS engine, the event
loop and bindings live here; radui-go has the GPU renderer and the widgets.
niton itself keeps only the browser app (lead PM, 2026-12-08 6:10 PM CST;
see "Browser readiness").
Rules: pure Go, no cgo, no external dependencies, every package passes the
official conformance suite for its standard where one exists.

Status as of 2026-12-07: round 2 in progress (sections below).

## Priorities from 2026-12-09 5:18 AM CST (Josh, via the lead PM)

> "Also let's go ahead and start shoring things up NOW on radui and radon as far as API structure goes. Let make sure the general structure of things that are in play is something we are happy with, that way we can be sure not to break existing user apps when we add features and fix bugs. Only when we make breaking changes should user applications break. For the next while let's make sure to prioritize fixing bugs and removing experimental labels. Pause large feature work. All together: We want to focus on getting out a stable print2cad today over library features"

What this means:

1. **Huge browser features are paused** (revised 11:22 AM CST: "keep the library work going too ... Just keep huge browser features paused like the js engine and whatnot"): JS engine, GPU renderer, web/dom, web/layout, css engine, event loop and bindings. Each stopped at a clean point with pick-up notes. Normal library work goes on, reviewed as usual: toolkit packages, fixes, audits, fuzzing, docs, and small browser-adjacent pieces that are useful alone (origin, URL, HTTP, image decoders, CSP). New packages start in the stable shape the API review sets.
2. **Queue order:**
   - (1) read in;
   - (2) bugs;
   - (3) minor work: doc-gate gaps, API consistency, the AppImage checksum pin, merging or closing finished branches;
   - (4) major work: Run options/Step, the Primary+ token, the surface cache redesign, then v0.5.0;
   - (5) features.

   A later tier does not start while an earlier one has items that can be acted on.

### Release plan for today (lead PM for Josh, 2026-12-09 5:49 AM CST): matched v0.5.0

> "We also would like to 1.0 and version match libraries and ui today but I understand that probably won't happen. At the very least we should shoot for version matching the libraries before we 1.0 print2cad and before our next release of mentorsoft"

- **Required today:** radlib v0.5.0 and radui v0.5.0, cut from main after every commit since radlib v0.4.0 and radui v0.3.0 has been reviewed. radui v0.5.0 requires radlib v0.5.0. The API-review breaks wait for the next matched pair. app/build v2 (a break against v0.4.0) is in, with its review fixes and api-breaks.txt.
- **Stretch:** a matched v1.0.0, likely within days. The API review lists what blocks 1.0.

### Pick-up notes, v0.5.0 (paused 2026-12-09 ~5:56 AM CST until 9:01 AM)

- **radlib main bf83ea3:** every commit since v0.4.0 has been reviewed (app/build v2 plus its fixes, PR #9, PR #10, dxf, textenc, lineweight, doc/pdf, http3, httpcache, zstd, web/origin, ffi/objc, encoding-app, win32). gofmt and vet are clean on 5 targets.
  - **`go test -race ./...` fails on two timing tests only, both under load:** doc/markdown TestPathological (deeply nested lists 11 s) and web/css TestLinearBlocks (3–5 s).
  - **Fix:** merge au/markdown-gfx after its review fixes (gfx left-clip interpolation from the near endpoint, the mirrored huge-coordinate check, a count-based cubic test, a GFM table cell cap). That removes the quadratic list case. Give the timing assertions a race-aware bound.
  - **Release notes:** release/v0.5.0-notes.md (draft; the old notes-draft.md is merged into it). Rebuilt against `git log --first-parent v0.4.0..origin/main` on branch rel/v0.5.0-docs; the checklist is release/v0.5.0-checklist.md.
- **radui main ab55cfb:** genalias-sort and objc-copies are merged. Three items block the tag:
  1. widget TestDamageRepaint fails under -race every run (since v0.3.0), so the test needs to become deterministic.
  2. fix/pdfcanvas-actualtext needs its review fixes: out-of-order clusters, a documented base+mark gap, RADUI_REQUIRE_FONTS=1.
  3. build.go `check` must vet linux/386 again.
  Then pin radlib v0.5.0 in go.mod (the release commit) and tag radui v0.5.0. The builder for these was stopped by the pause with nothing pushed; restart it.
- **Waiting review (branches still on the remote):** au/markdown-gfx (fixes pending), au/sys-desktop, au/docs-p2c-* (combined on jr/docs-p2c, held), be/sketch-httpencoding (signed off). au/text, au/web-html-css, au/zstd-squashfs, au/intl-tables, au/fuzz-net, au/fuzz-formats and au/docs-used are no longer on the remote.
- **Filed:** outlinetext 16k-triangle fan takes 56 s in raster fillEdges and ignores the RecognizeContext deadline (pre-existing). archive/extract MaxBytes/MaxFiles=0 fails open (proof pending). intl/locale SetKeyword aliasing and intl/plural Samples aliasing (MentorSoft) are to be fixed after 8.

### Versioning policy (lead PM, 2026-12-09)

- **major.minor match across radlib-go and radui-go;** patch numbers are independent. radui vX.Y.* requires radlib vX.Y.*.
- **Minor and major bumps happen together.** A repo with no changes gets a tag noted "compatibility release, no changes".
- **Strict semver from v0.5.0:** a patch release fixes bugs and never changes API. A minor release may add API. A breaking change is deliberate: it is listed in api-breaks.txt and in the release note, and it waits for the next minor (major after 1.0).
- **First aligned release:** v0.5.0 for both repos, with radui skipping v0.4.0. This is pending Josh's word. 1.0 comes later, for both together.
- **Release checklist additions:**
  - diff main against the last tag and confirm every commit in the range was reviewed;
  - run the API compatibility check (internal/apicompat, from tk/apicompat ce78704) against the last tag, which fails on any break not listed;
  - a minor or major tag in one repo without the matching tag in the other fails the check.

### API stability review

Josh wants the structure of everything in use settled now, so that later fixes and features do not break apps.

**What is checked in each package:**
- names and layout;
- constructors and the Options pattern (API.md says pointer Options, with nil meaning defaults);
- error types and sentinels;
- context use;
- concurrency contracts;
- zero values.

**Outcome for each package:**
- **keep**;
- **fix before stable**, a deliberate break with a one-line release note, batched into v0.5.0;
- **stays experimental**, with the marker line `Experimental:` in its package doc.


**Who does what:**
- radlib inventory: au/api-review (`api-review/radlib.md`), written by the Browser Engine worker, now redirected.
- radui inventory: written once the radui fix list is merged. It includes the widget commits pushed straight to main (95fe441, 7dc7c3e, 0233465, 04f8123 and 7865c19), and the planned breaks a11y.Open(*Options), Run options/Step and the Primary+ token.
- Compatibility checker: internal/apicompat (from tk/apicompat ce78704), stdlib go/types only.

The proposed list of v0.5.0 breaks goes to Josh before any of them are made.

**EXPERIMENTAL, WORK IN PROGRESS (labelled per DECISIONS.md, 2026-12-09 2:46 PM CT):** `web/origin` (new since v0.4.0; the first piece of web/fetch), and `cad/dwg` (clean-room R2000 DWG writer, merged 2026-12-09 on Josh's confirmation that he supplied the ODA spec PDF; lineweight codes and the other open items in cad/dwg/PROVENANCE.md stay unverified until the AutoCAD calibration). Also, from the sketch branches merged on exp/sketches-1 (API sketches only: every function is unimplemented and panics or returns an "unimplemented" error): container/btree, encoding/jsonc, encoding/jsonpatch, encoding/jsonpointer, encoding/msgpack, math/geom, storage/lru, text/diff, text/fuzzy, text/glob and text/semver. encoding/jsonpatch vendors json-patch/json-patch-tests (commit 2a928f9, copied unmodified into testdata): Apache-2.0 as stated in its README (the upstream repo has no LICENSE file) plus the jsonpatch-js BSD notice; the licence text is in testdata/json-patch-tests.LICENSE. The sketches merged on exp/sketches-2 are also labelled: `font/fontconfig`, `font/fontset`, `image/bmp`, `image/ico`, `image/incremental`, `image/gfx/displaylist`, `net/httpencoding`, `script/js`, `script/js/parser`, `sys/ffi/dynlink` (a working but experimental loader hook), `web/csp`, `web/dom`, `web/eventloop`, `web/fetch` (types and header rules only; the loader is not written), `web/layout`, `web/wpt` and `web/wpt/server` (the rest are unimplemented API sketches). The label is in each package doc, the README status row and here. The internal and command packages these bring carry the label in their package docs too (no README row): `sys/ffi/internal/dl`, `sys/ffi/dynlink/internal/vkprobe`, `sys/ffi/dynlink/internal/vkprobe/vkdemo`, `web/layout/internal/fontset`, `web/wpt/internal/wptfile` and `web/wpt/cmd/wptimport`. The sys packages that have run only against fake services (portal, notify, tray, hotkey, power, netmon, idle, ffi, objc) carry the marker line `Experimental:` in their package docs (merged d8c393e). **Moved (#33, 2026-12-11):** every API sketch named in this paragraph and the one below, except `web/fetch`, `web/origin`, `cad/dwg`, `sys/ffi/dynlink` and the sys packages (which work in part), now lives under `internal/sketch/<same path>` with its DESIGN.md; `script/js/ast` stays public. Paths in this file and in the sketches' own docs are the public paths they will take; the list is in README "Packages" and release/v1.0.0-plan.md.

**EXPERIMENTAL, WORK IN PROGRESS (merged from feat/scan on exp/scan, 2026-12-09):** `image/docscan` (document photo cleanup), `image/vectorize` (line drawings to lines, arcs, circles and dots) and `text/ocr` (printed text recognition) are paused feature work, merged so feat/scan can be deleted. Each carries the label and the `Experimental:` marker line in its package doc and a README status row. Not done: `text/ocr` has no trained character model, so `NewBuiltin` returns `ErrModel` until one is trained with `text/ocr/tools/train` (fonts used for training must have licences that allow it); the Windows engine has not been run on Windows; docscan and vectorize were tuned on synthetic images only and have smoke tests only. Python helpers (not runtime dependencies) are in `text/ocr/tools/train` and `image/docscan/tools`.

**Known issues, exp/scan-2 (engineer-senior, 2026-12-09, after the final review's blockers were fixed):** `text/ocr`: `Builtin` is unreachable today (`NewBuiltin` returns `ErrModel`); `Recognize` checks ctx only between lines; `findLines` can be quadratic, so add a budget before a model lands; the Windows engine has never been run on Windows; the training-font licence question must be settled before any model merges. `image/docscan`: `Process` has no ctx, and peak memory is several times the pixel count (about 7 B/pixel measured, roughly 1 GB at the default 2²⁷-pixel limit). `image/vectorize`: `Trace` has no ctx (none added); `Options.MaxShapes` (`DefaultMaxShapes` 10000) refuses noise and halftones with `ErrTooLarge`, and arc and line joining stops after 4·MaxShapes² pairwise comparisons, leaving the rest unjoined (a 9,996-arc sheet that took 7m53s now takes about 1.5 s); arcs drawn 1 px wide trace to no shapes; small thick arcs (r ≤ 11 px, 3 px wide) come out as lines with spur fragments; `Line` shapes carry `Center` {-0.5, -0.5}. Also in each package doc and README row.

**Stable/experimental list (#97, 2026-12-11):** every public library package states its status in its package doc (`# Status` with a `Stable:` or `Experimental:` line); `TestPackageStatus` in internal/apicompat fails for one that does not. The package docs are the list. The 132 packages that carried no `Experimental:` line were marked Stable: each had an API review verdict of keep or fix before stable (api-review/radlib.md; its breaks were #34-#45, all closed, and its add-only fixes were spot-checked, e.g. textenc `Decoder.Err`, not re-audited package by package), except `media`, which was not in the review (shared types only). The 35 packages with an `Experimental:` line stay Experimental and outside the v1 promise (#33); one graduates by dropping that line in a minor release. Sketches are under internal/sketch and have no status requirement.

### radlib v0.4.1 candidates

**main is not a patch base.** main already has app/build v2 (bf24f81, dc7a46c), which another project merged and which is under review now. It is a feature, and may be an API change. So v0.4.1 will be cut from a `release/v0.4` branch made from v0.4.0, with reviewed fixes cherry-picked onto it. If the app/build v2 review shows no break, it waits for v0.5.0 in any case.

Candidates for v0.4.1, each to be reviewed before merge:

- PR #10 fix/cleanup-merge-wrap (MergeCollinear direction wrap at π): review in progress.
- fix/dxf-zero-height-text: a builder is working on it. `Read` then `Write` currently drops TEXT whose height is 0.
- fix/textenc-html-doc: a builder is working on it. It is a doc change only: EncodeFile must not be used with HTML mode for files.
- Anything the au/docs-p2c-* fuzzing finds.

### Paused feature work (2026-12-09, pick-up notes on each branch)

Every branch below builds. Each has "Pick-up notes" at the top of its DESIGN.md (or in PICKUP.md). Pick-up order, once Josh lifts the pause: approved sketches first, then the ones with a review result, then the rest.

| Branch | Head | Review status |
|---|---|---|
| sketch/fetch-origin | 95265f8 | Approved. Implementation order: web/origin, then fetch-core. |
| be/sketch-httpencoding | 71a2670 | Approved, with three fetch changes (drop Raw for a devtools tee; TransferSize; §2/13/20 moves). Verify trailing-byte and unknown-coding behaviour first. |
| sketch/web-dom | 13b76de | Approve with changes, no full re-review needed. Changes: event targets always `*Node`, insert/remove steps in spec order, AddEventListener returns an error, parser sink fixes, element-aware style oracle, HTML/CSP element slot, error consistency, doc gate. Element is 320 B, not 128. The web/html owner reviews the sink part. |
| sketch/js-engine | 58e1d75 | Doc gate done. Jobs go through host hooks onto the web/eventloop queue; `Agent.RunJobs` is a fallback only. Open questions 13 and 14. |
| sketch/web-csp | a206e05 | Needs another round. Required: zero `List` must block; ParserMetadata zero means parser-inserted; AddPolicy race; one policy container, typed and called directly from fetch; non-ASCII handling; malformed-header splitting; 'self' scheme rules; redirect leak in reports; doc gate; two spec deviations. |
| sketch/image-ico-bmp-incremental | f316f24 | Needs another round. Required: work bound counted in decoded output (measured at 6.46x, not 3x); memory budget and page-wide hook; int64 arithmetic in BMP/ICO; ICO real size; sniff before MIME; CMYK and orientation; doc gate. |
| sketch/web-layout | 11f3b5e | Not reviewed yet. Left to do: godoc on query.go and paint.go, a quick-start example, DESIGN §9 and §20 rewritten for font/fontset. |
| sketch/font-match | 8180783 | Not reviewed yet. font/fontset and font/fontconfig skeletons. Four open questions block implementation: where it lives, the sfnt additions, the web-font sharing key, and layout's reply on names. |
| sketch/displaylist | 1c03227 | GPU sketch revision, part done. Required items 1, 2 and 5–8 are done. Item 3 is done except the toolchain line and radui's static window test. Item 4 (signal masking) is not done. The shim passed rc-check on Go 1.24.7, 1.25.0, 1.26.0 and 1.27.0. |
| be/sketch-eventloop | 273b20d | Reviewed (approve with changes, all handled). Paused; 3 JS-microtask questions open (nil realm for host microtasks, HostError for Go panics, Interrupted check between jobs). |
| be/sketch-wpt | 0a0c293 | Reviewed (approve with changes, all handled). Paused; open: public web/wpt placement, sharing the subset with radui, size budget. |
| tk sketch/semver 5411d3f, jsonc 808c6ca, jsonpatch 4436ca8, glob 4a182fa, diff 4e2d01c, fuzzy 41f61b5, lru 2060324, btree f931508, msgpack ab1a846, geom 9750fc0 | | Not paused (toolkit resumed): revisions pending, after tk/apicompat. |

GPU permanent loader: the plan is written as a document only (recommended option E, a "guest loader" running the system ld.so on a thread the Go runtime doesn't manage). It is under review. It goes here and to Josh once reviewed.
## Reviewer notes: text/regex, buffer, fts, spell, highlight audit (2026-12-09 4:00 AM CST, branch au/text)

Earlier notes (spell.Suggest, fts repeated words, highlight scopes, regex optimiser) were skipped. Checked: ECMAScript edge cases against V8 (node 22) and JavaScriptCore (bun), 377 hand-picked cases (lookbehind, named groups, \p and /iu, /iv, \q{}, set operations, Annex B escapes, lastIndex, surrogates): no differences except known engine gaps (node 22 has no modifiers or duplicate names; V8 /iv \p{ASCII}; JSC rejects huge counts). FuzzCompile and FuzzOniguruma 45 s each: clean.

Fixed (one commit each, each with a test that fails without it):
- regex: BacktrackLimit and SearchLimit did not count possessive or failed repeats or back references, so x*y over 30,000 x ran seconds under a limit of 1000. One unit per 8 characters now.
- regex: lookaround kept a snapshot of all its capture slots until the match ended (1.8 GB for 100,000 characters, 300 optional groups). Only changed captures are kept.
- regex: ExecUTF16 panicked on a negative lastIndex; now clamped to 0.
- regex: compiling under i walked the whole fold table per literal (60,000 alternatives: 5.6 s, now 0.2 s).
- regex: a{4294967297} compiled as a{1}; on 386 the digit loop overflowed int. Counts saturate at 1<<30.
- highlight: Highlighter.changed copied the whole line table per edit (500,000 lines: 23 ms and 20 MB per keystroke); now in place.
- buffer: Apply with wrapping Off+Len panicked mid-way with a group open.

Open:
- regex: no default BacktrackLimit (documented; callers must set it). Compile cost is quadratic in the number of same-named duplicate groups (100,000: 37 s, 800 KB pattern) and memory is about 1 KB per group; callers should cap pattern size. {n,m} with both above 1<<30 is no longer an out-of-order error.
- buffer: the append-only add area never shrinks (repeated SetText grows it without bound); NextGrapheme, NextWord, Column copy the whole line (a 50 MB single line costs that per cursor move). FIXED on fix/115-buffer (2026-12-14, radui-go #115): 64 KB add blocks plus own allocations for inserts over 16 KB; moves segment a window around the offset; Column walks chunks.
- fts, spell: NOT reviewed in this pass (only the earlier reviewers' work stands); highlight bundled grammars not timed on 20,000-character hostile lines (the probe was cut off).

## Reviewer notes: post-release review of v0.3.5..v0.4.0 (2026-12-09 12:20 AM CST)

v0.4.0 was tagged before 69 of its commits had been reviewed by the
project reviewer (write-up: /mnt/project-files/release/v0.4.0-unreviewed-commits.md
in the project files). **Rule from now on: before any tag, diff main
against the last tag and confirm every commit in the range was reviewed.**

Reviewed afterwards, nothing found that needs a patch release:

- Mechanical: `go vet` clean on linux amd64/386/arm64, darwin/arm64,
  windows/amd64, freebsd/amd64; font, yaml and cad tests pass on 386; all
  25 new fuzz targets ran 10 s each without a failure.
- net/http3 (`:path`, Response.TLS) and net/httpcache (Cache-Status):
  read line by line, no findings.
- encoding/yaml alias budget: read; alias and merge bombs, deep nesting
  and 300,000-key documents finish or fail in under 1 s and under 500 MB.
  Note: a document under 100 KB can still allocate about 500 MB (the
  1.7M-visit floor), as the comment says; callers with many concurrent
  untrusted documents should know.
- cad/dxf: oversized and malformed files read in under 0.5 s and written
  files read back. Open: `Read` then `Write` drops TEXT whose height is
  0. Write documents that it leaves such text out, but height 0 is valid
  DXF ("use the text style's height"), so Read should resolve it from
  the style or Write should keep it.
- cad/cleanup: every entry point with NaN, Inf, huge, tiny and
  degenerate input and tolerances, 60,000 points each: no slow case.
- font/sfnt: advances, outlines (control bounds) and cmap lookups equal
  fontTools on all 276,188 glyphs of 36 installed fonts, TrueType and CFF.
- font/sysfont: scan limits and FIFO handling read, no findings.
- text/textenc `EncodeFile`: UTF-16LE/BE output correct, replacement
  returns ErrNoEncoder. Open (doc): with the HTML error mode it writes
  `&#NNNN;` references into the file; the doc should tell file writers to
  use Fatal and handle the error.
- Not read closely: script/js/ast (experimental; vet, tests and FuzzWTF8
  only), font/shape and font/color changes (tests and fuzzing only).

## Current state and next steps (2026-12-08 10:45 AM CST)

Read this first when picking the project up, for example from a new
account. Everything needed is in the two repos; nothing lives only in a
chat.

**Released.** `v0.4.0` on 2026-12-08 11:55 PM CST at 3c8cce3 (app/build, textenc.EncodeFile, font, dxf, yaml, http3, httpcache fixes; radui-go `v0.3.0` requires it; notes in the Gitea release). Before it: v0.3.3 to v0.3.5 (see their releases). Before those: `v0.3.2` on 2026-12-08 at d75e27a (app/update re-verify, doc/pdf budget, outlinetext speed, RecognizeContext and prefilter, spell, fts; app/update on Windows unverified, test exe attached to the release). Before it: `v0.3.1` on 2026-12-08 (gfx.Rect.Contains, sys/assoc.Open on Windows, deterministic MergeCollinear; radui-go `v0.2.1` requires it). Before it: `v0.3.0` at a081b07 (radui-go `v0.2.0` requires it; notes in the Gitea release). Before it: `v0.2.0` at e4d3665. Published tags never move: fixes after this go into v0.3.1 or v0.4.0. Everything listed under "On main since the tag" and "Branches waiting" below as merged is in v0.3.0; cad/dwg is not (removed, clean-room rewrite under way). Release
rule: gaps are fine, wrong behaviour is not; a package that was not
checked against a reference carries a `# Status` / `Experimental:` section
in its package doc and a mark in the README (API.md, "Stability and
experimental packages"). Experimental now: image/svg, script/js/ast,
auth/oauth2, auth/oidc, net/{stun,turn,ice,dtls,srtp,rtcp,rtp,mdns},
sys/serial, sys/win32, cad/*, font/outlinetext.

**State at 2026-12-08 3:30 PM CST.** v0.3.1 holds everything merged so
far (image/svg limits, web/sri, sys/serial and feat/cad included); main
is v0.3.1 plus PLAN edits. Branches: main and feat/scan only. feat/scan
(RadTrace: image/docscan, image/vectorize, text/ocr, [wip]) was reviewed
2026-12-08 2:15 PM CST and NOT merged; Josh: leave it, do not merge or
delete. To pass it needs tests checked against a reference or corpus,
Examples, a trained `text/ocr/model.bin`, removal of
`image/vectorize/debug_tmp.go`, the Windows vet fix at
text/ocr/windows.go:124, a doc comment on vectorize's String, and image
size limits for untrusted input. Open PRs: none.

**Current batch (lead: Library Manager, started 2026-12-08 3:30 PM CST):**
hardening for v0.3.2: the open reviewer findings below. PRs from app
projects are reviewed and merged by the Library Manager only.

**Approvals.** Josh, 2026-12-08: a confirmation relayed by the lead project
manager counts as Josh's yes, tags and releases included.

**Reporting line.** The lead project manager (session "Project manager for
three teams") is the Library Manager's liaison with Josh, confirmed by Josh
2026-12-08. Status, blockers and requests for Josh go through it. Standing
rules: on Josh's word to pause, every thread stops at a clean point and
writes pick-up notes here; when Josh is low on usage, only the project he
names runs.

**Waiting board (cross-project; the Library Manager keeps it current and
sends it to the lead project manager on every change).
Updated 2026-12-08 9:35 PM CST. Tagged: radlib-go v0.3.5 (bab7214, Unicode 18), v0.3.4 (5f7e2e4); radui-go v0.2.3 (11511c2). Untagged on main: cad/dxf (a070fcb, e6d3a42), yaml alias budget, websocket/oidc, p2c parser limits. Apps paused until 2026-12-09 8:00 AM CST (lead PM wakes them). Usage limit stopped all threads 00:35-03:06 UTC; all resumed.**

| Who | Waits on | For |
|---|---|---|
| Library Manager | after PR #9 | pre-existing on main: a 16,000-triangle ring sharing one vertex overruns the outlinetext deadline (55.7 s); fix after PR #9 lands to avoid conflicts |
| Library Manager | builders | js-ast doc fixes (review: merge after fixes); web/fetch+origin sketch revision (review: approve with changes, 16 items); fonts fix round |
| Library Manager | auditors | web/html+css (then web/dom, web/layout sketches); doc/pdf; markdown/gfx/colorspace; sys/ffi/objc/assoc/dirs/memfd; GPU renderer + display list + libvulkan de-risk sketch |
| Library Manager | Josh | DWG calibration check; Windows run of the v0.3.2 app/update test exe; RadTrace 0.2.3-test3 (published 8:00 AM); Mac run of radui ⌘W; Windows serial checklist for rv/mentorsoft-sys (step 6 error text) |

**app/update on Windows (PM decision, 2026-12-08 3:40 PM CST).** Unverified:
no app adopts app/update on Windows until Josh's run of its test binary
(`go test -c` for windows/amd64, attached to the v0.3.2 release) passes.

**Review then merge (lead PM rule, both repos, restated 2026-12-08 4:55 PM CST).**
Every code change goes to a branch, gets an independent review, then the
Library Manager merges it. Builders never push code to main; only PLAN.md
updates go straight to main. Exception logged: radui-go d50bd17 and c6193ff
(v0.2.3 shortcuts, macOS ⌘W) went to main before review. Their review must
pass, or its fixes must land, before any v0.2.3 tag.

**Release checklist (every tag in either repo).** After pushing a tag and
its Gitea release: tell the lead PM in one line the version and whether it
touches serial/drive I/O (sys/serial etc.) or radui widgets, menus or
shortcuts; update the waiting board.

**Next release.** v0.3.2 (fixes only) when the hardening batch passes
review; tags only with Josh's yes. Windows code (sys/win32, radui
Windows backend) stays experimental until more of Josh's real-Windows
runs.

**v0.3.3 (2026-12-08 4:10 PM CST).** In on main, untagged: RadTrace PR #7
(outlinetext junk-shape checks: counters, solidity, pair solidity) and
PR #6 (pass-1 cluster raster cache, output identical to main), reviewed
and merged by a reviewer with fixes on top (shape checks bounded to
clusters of at most 64 rings, hull sort n log n, NoHoleMatch documented
for bridged counters, negative MaxPairSolidity means default). Known: in
heavy bold faces (DejaVu Sans Bold, Inter Bold) "S" can read as "5".

**Where each workstream stopped.** Each section below ends with its own
pick-up point: web platform (web/cors paused, then filters and text in
image/svg, web/csp), documents (SQLite-format writer paused), media,
WebRTC, desktop (net/ipp, sys/hid, sys/bluez parked), app infrastructure
(protobuf, gRPC, msgpack, CRDT held until after the release), JavaScript
engine (deferred to the very end, staged plan in its section).

**Open reviewer findings** are in the "Reviewer notes" sections, newest
first. The ones that matter most (spell.Suggest and fts repeated words are
fixed, see below; README Testing rows added 2026-12-08; doc/pdf
MaxDecodeTotal, app/update re-verify and legacy signatures, and the
outlinetext budget and prefilter fixed 2026-12-08 3:20 PM CST):
sys/serial's Windows Close change (8ee33c1) is unrun. The
parked security reviewer's unread list (stun, turn, mdns, ice, rtp, rtcp,
desktopentry Exec quoting, dbus client, websocket server, sse, web/html)
is under "Security and protocol reviewer notes".

**How to work here.** Push tested work to main, `git pull --rebase`
first. Before a push: gofmt, `go vet` for linux amd64/386/arm64,
darwin/arm64 and windows/amd64, tests. Auth is the `RADON_GIT_TOKEN`
environment variable. Reference tools and review methods are in
"Checks before pushing" and the reviewer sections.

## Outstanding work, not in progress (added 2026-12-08 4:00 PM CST)

One list of everything planned or deferred that nobody is working on now.
Details live in the section named in each line. Checked against the tree on
2026-12-08: items already done (brotli block split, zip PPMd, zstd decoder
speed-up and seekable zstd, SVG nested-opacity and mask-chain budget) are
not listed. Tags need Josh's yes.

**In progress (not open, do not duplicate):** clean-room cad/dwg writer
(blocked on the ODA spec PDF from Josh; brief at the end of this file) and
the orphaned feat/scan branch (not merged; Josh decides keep or delete).

- **JavaScript engine (script/js).** Only script/js/ast exists. Staged plan
  and test262 targets in "JavaScript engine"; Josh wants it last, split
  into stages across several coordinated workers.
- **App infrastructure held until after the release:** protobuf (draft:
  project files wip/radlib-protobuf-wip.tar.gz), gRPC, msgpack, CRDT.
- **Web platform:** web/cors (draft at project files wip/web-cors/headers.go,
  untested), web/csp (CSP3), image/svg filters (417 resvg tests) and text
  (398), SVG perf follow-up (style sharing, cheaper cascade Style; 100k
  elements take 2.5 s to parse). See "Round 4: web platform".
- **Documents:** SQLite-format writer for encoding/sqlite (draft at
  radlib-wip/sqlite-wschema.go.txt, not compiled), PDF rendering (doc/pdf
  "Next"), and the "possible later" lists for XLSX, DOCX, RTF, QR in
  "Pick-up for the remaining formats". EPUB and ODF readers exist; check
  their "possible later" notes before treating them as complete.
- **Media and codecs:** audio/opus decoder (WIP at project files
  wip/opus-decoder/, not building: SILK decode, tests against libopus,
  hybrid, multistream remain), then Opus encode, audio/device (PulseAudio
  and CoreAudio, planned), other codecs in "Round 4: audio and video
  codecs". Deferred: Vorbis/Theora decode, PCM in MP4, Matroska
  compression/encryption, MP4 faststart.
- **WebRTC and capture (parked):** net/sctp and net/webrtc are not in the
  tree (drafts: project files radlib-webrtc-wip/net/sctp), capture, and the
  experimental stun/turn/ice/dtls/srtp/rtp/rtcp/mdns reviews. See "Round 4:
  real-time media".
- **Desktop:** net/ipp (printing), sys/hid, sys/bluez are parked. No X11
  hotkey fallback. Linux backends were only tested against fake services,
  not a live KDE session. See "Round 4: desktop integration".
- **Mac testing (test Mac offline):** a real VoiceOver check of
  examples/widgets (radui-go PLAN), and the "Mac-untested" list under
  desktop integration (sys/objc, notify, tray, hotkey, assoc, autostart,
  power, idle, netmon, app/pack, app/update).
- **sys/serial leftovers:** non-standard baud rates on Linux (termios2 /
  BOTHER), XON/XOFF, RS-485, USB details; rename bare Parity constants to
  ParityNone/ParityOdd/ParityEven before it leaves experimental; the
  Windows Close change (8ee33c1) is unrun; app/update on Windows awaits
  Josh's test run.
- **font/outlinetext:** Recognize is 10 to 20 ms per polygon and slow on
  hostile PDFs; the 4069c98 result-neutrality finding is in the reviewer
  notes.
- **Repo-survey fold-in candidates (waiting on Josh's pick):** RadTerm
  (vt, pty, terminfo), gurl (SOCKS, netrc, FTP and more), radlux
  (calculator, fuzzy matching), radlink (vCard). Fold per the
  fold-app-code-into-radlib rules; nothing folded yet.
- **Reviewer's unread list:** stun, turn, mdns, ice, rtp, rtcp,
  desktopentry Exec quoting, dbus client, websocket server, sse, web/html
  (see "Security and protocol reviewer notes").

## Done

| Package | Standard | Conformance |
|---|---|---|
| unicode/norm | UAX #15 | NormalizationTest (all) |
| unicode/segment | UAX #29 | Grapheme/Word/SentenceBreakTest |
| unicode/linebreak | UAX #14 | LineBreakTest (19,338) |
| unicode/bidi | UAX #9 | BidiTest + BidiCharacterTest |
| net/punycode | RFC 3492 | RFC vectors |
| net/idna | UTS #46 | IdnaTestV2 |
| net/url | WHATWG URL | WPT urltestdata, setters, toascii |
| net/psl | Public Suffix List | test_psl.txt |
| net/mimesniff | WHATWG MIME Sniffing | WPT MIME type tests |
| text/textenc | WHATWG Encoding (all 40) | index round trips, spec vectors |
| text/intern | string interning | unit tests |
| text/regex | ECMA-262 RegExp + Annex B | unit tests; differential tests vs V8 and JavaScriptCore |
| image/webp | WebP container, VP8, VP8L, ALPH, ANIM | bit-exact vs libwebp 1.6.0 on libwebp-test-data + generated files |
| image/anim | animation model + compositor | unit tests; WebP animations vs libwebp |
| font/woff | WOFF 1.0, WOFF 2.0 (+ collections, transforms) | 324 files from installed fonts vs fontTools |
| image/apng | APNG frames on top of stdlib image/png | canvases vs Pillow 13.0.0; fuzzed |
| image/gifanim | GIF to the anim model on top of stdlib image/gif, Firefox leniency | canvases vs Pillow on Pillow's and Go's GIF test files; fuzzed |
| image/exif | EXIF/TIFF tags, orientation transform | orientation vs Pillow exif_transpose; fuzzed |
| image/jpegmeta | JPEG markers before SOS: SOF type, ICC (multi-chunk), EXIF, XMP, JFIF, Adobe | Pillow-written files; fuzzed |

Unicode data is 18.0.0. Regenerate tables with
`internal/ucd/fetch.sh /tmp/ucd 18.0.0` and then
`go run gen.go -ucd /tmp/ucd -version 18.0.0` in each package that has a gen.go. The cloud sandbox cannot reach unicode.org
or whatwg.org; fetch.sh uses the GitHub mirrors.

### text/regex notes

- Backtracking bytecode VM (vm.go) with an explicit heap backtrack stack
  (choice points plus undo entries for captures and counters); it replaced
  the recursive closure matcher on 2026-12-07 and agrees with it on 1.7M
  random cases. Captures reset per iteration,
  empty-check rule, atomic lookaround, backward lookbehind, modifiers,
  duplicate named groups, v-mode set operations, \q{}, properties of
  strings (RGI_Emoji and its six parts, from emoji-sequences.txt and
  emoji-zwj-sequences.txt).
- v-mode with i applies MaybeSimpleCaseFolding at parse time (sets are
  closed under case equivalence), so \P{..}, [^..] and -- / && are exact.
- A first-character prefilter skips impossible start positions.
- Differential testing used throwaway generators (not committed): random
  patterns and inputs run through `node` (V8; no modifiers or duplicate
  names in Node 22) and `bun` (JavaScriptCore), compared on match indices
  (d flag). About 400k cases agree. Known engine bugs where we follow the
  spec instead: V8 does not case-fold v-mode \p{..} and set operations
  (`/\p{ASCII}/iv` misses U+212A; `/[a--b]/iv` misses "A"); JSC accepts
  `\😀` as an identity escape in u/v mode.
- Limits: no recursion while matching. ErrStackLimit past 2^24 backtrack
  entries (about 4 per iteration of a group repeat, so ~4M iterations).
  Programs over 2^22 instructions and nesting over 2000 are SyntaxErrors.
  Capture-heavy patterns run ~9 MB/s (closure matcher: ~5), literals and
  single-character loops 100+ MB/s.
- Compile cost (2026-12-10, TASKS L30, security R2): classes append
  ranges and sort once when read (charSet.dirty/norm), strings dedup
  through a map, A--B--C subtracts B|C once, propSet ranges are decoded
  once and shared (clipped), and case-fold closures of sets over 256 code
  points are interned per compile (setMemo; smaller ones fold by member).
  A 377 KB shuffled class compiles in 0.04 s (31 s before), a 274 KB
  \q{} class 0.05 s (33 s), \p{L} x 20,000 with iu 0.15 s and 3 MiB kept
  (22 s, 784 MiB). Compile is now O(n log n) in the pattern, times at most
  the largest property's ranges (about 700) for unions of properties, so
  no pattern-size limit was added.
- Named groups (2026-12-10, TASKS L34, security R4): the parser keeps a
  name -> group numbers map; every backreference to a name shares that
  one slice (read only after parse), so 10,000 same-named groups and
  10,000 \k<g> keep 10,000 ints (was 939 MiB, 2.8 s; now 40 ms). The
  duplicate-name check compares a new group only with the last group of
  that name: earlier ones are pairwise exclusive, so if the new one can
  take part with any of them it can with the last. Alternatives are
  altFrame nodes with a parent pointer (no per-group path copy); two
  groups are exclusive when, below their nearest open common frame, the
  closed frame on the old side and the open one on the current side
  belong to the same disjunction. Same answers as the pairwise check on
  300,000 random patterns (ECMAScript and Oniguruma, compile result and
  match indices identical to main). 100,000 distinct names: was 24 s,
  now fails fast on DefaultMaxCaptureGroups (1<<16, V8's limit);
  64,000 compile in about 0.2 s. DefaultMaxBackreferences is 1<<16 too.
  Both are fixed (no option; Compile takes none) and wrap ErrTooLarge.
  The matcher charges the scan over a name's groups (one step per 8)
  against the work budgets. Contexts a program keeps drop the compile
  memo (ctx.kept).
- Cost bounds (2026-12-10, security R5, R6, R7, branch fix/regex-r5-r7):
  the step counted by the work budgets now also covers 4 instructions
  run (instsPerStep), 8 literal or v-class string characters compared,
  and 16 capture slots cleared by a loop iteration, saved or compared by
  a lookaround, or reset between attempts (slotWork). Before, a path
  could run any number of instructions between two backtracks, so the
  R6 pattern (65,536-group alternation, which also gets the largest
  per-unit allowance, then a loop of 60 a?) cost 270 ns a step: 100 KB
  ran 31.7 s, now 4.4 s, and 400 KB 112 s, now 15.2 s (37 to 41 ns a
  step, inside the documented 60 s per MB; other worst shapes 7 to 30 ns).
  Ordinary matching speed is unchanged within noise. FindAll* has a
  result budget (Regexp.ResultLimit, default DefaultResultLimit = 1<<22
  ints plus min(2*(NumGroups()+1), DefaultMaxResultPerUnit = 256) per
  code unit; truncates like SearchLimit, undetectably): patterns with up
  to 127 groups are never cut (a 40-group lexer over 1 MB returns all its
  matches), and a|(b)x65,536 on 500 bytes, which kept 508 MiB (1,016 MiB
  allocated), now keeps 32 MiB. A literal or back reference is charged
  for the units compared up to and including the first mismatch, not its
  whole length (round 2: charging the length made a+1000 b over 1 MB of
  a stop with ErrBacktrackLimit); helpers
  copy only what they return (exec hands the capture slots to a
  callback), so MatchString on that pattern allocates 5 KiB, not 2 MiB.
  ExecUTF16 still allocates 2*(NumGroups()+1) ints per match, which its
  Match.Groups needs; AppendExecUTF16 (issue #62) appends them to a
  caller's slice instead and allocates nothing per match. Compile memoizes first sets (setMemo.firsts) and
  capture ranges (compiler.caps): a right-nested alternation 1900 deep
  went from 3.0 s and 732 MiB to 16 ms and 4 MiB. The first-set memo is
  still quadratic in memory for right-nested alternations of distinct
  characters (each level's set holds every character below it), capped
  by maxNesting: 43 MiB and 75 ms at depth 1800.
- Character test cost (2026-12-10, security R6 residual, Addendum 18,
  issue #21, branch fix/regex-class-cost): matching never looks up case
  equivalents. charTest folds every class under i into its set at
  compile time (inverted and non-Unicode too, not only u classes; exact
  because Canonicalize is idempotent, TestCanonIdempotent), simpleFold
  and legacyCanon are two-level tables (caseMap, about 50 KB, built on
  first use) instead of a binary search over the packed pairs, sets are
  tested by rangeTest (scan up to 8 ranges, else a binary search), v-mode
  class strings are stored canonical, and Oniguruma \w is an 8 KB bitmap
  for the BMP. A test of a character outside ASCII is charged 1 + cost
  units of vm.scanned (cost = bits.Len(ranges)/4 for a binary search;
  vm.charge carries units below a step), and a v-class string character
  compared 3 units. (?=[^x]*)[^x]q with i on 100 KB / 400 KB of é went
  from 15.7 s / 27.9 s to 1.0 s / 2.0 s; with 400 unreached alternatives
  25 KB went from 24.9 s, no error, to 2.2 s, ErrBacktrackLimit, and
  100 KB (184 s in the audit) to 5.1 s. TestStepCostNonASCII keeps eleven
  such shapes within 5 times (?:a|b)*?c on ASCII (1.2 to 3.2 measured).
  Not charged: the prefilter's scan (prefilter.go), linear in the input.
- Compile width (2026-12-10, security R8, issue #57, branch
  fix/regex-compile-width): first sets over maxFirstRanges become any,
  and a nullable item whose first set is already in the follow set
  shares it instead of copying it ((?:a*)? x 40,000 before 4,000
  distinct optional characters, 296 KB: 0.3 s, main 3.2 s). Remaining
  compile cost is linear but large for nullable groups before a wide
  follow set when each group adds something new: about 4 s per MB for
  runs of 4,000 (?:X*)? groups of distinct X (720 KB: 2.8 s), the same
  as main; the reviewer estimated up to 10 s per MB for such shapes.
  Callers with untrusted patterns should cap pattern size.
- Possible follow-ups: test262 property-escape data as extra testdata.

## Round 2: images and fonts (started 2026-12-07)

Rule from Josh: if the Go standard library has it, use it. PNG, JPEG
(baseline and progressive) and GIF pixels come from image/png, image/jpeg
and image/gif; radlib adds only what they lack.

Done: image/webp, font/woff, regex bytecode VM, image/apng,
image/gifanim, image/exif, image/jpegmeta (see the table above), and
font/shape (every HarfBuzz OpenType shaper).

### font/shape notes

- A port of HarfBuzz main's OpenType shaper (MIT; notice in shape.go),
  checked against HarfBuzz's test/shape/data/in-house tests with their
  expected output (not against uharfbuzz, whose bundled HarfBuzz 15 differs
  from main on ranged feature masks and a few other details): 5,252 of 5,288
  match. The comparison harness was a throwaway (a Go command reading test
  cases, a Python driver parsing the .tests files); rebuild it from the
  HarfBuzz checkout when needed.
- Pipeline, buffer limits, random feature RNG, language-tag tables
  (langtags.go from hb-ot-tag-table.hh via gentags.go) and Arabic tables
  (arabic_table.go via genarabic.go) follow HarfBuzz exactly.
- Ported shapers: default, Arabic (+ Syriac, N'Ko, Mongolian joining,
  stch, fallback forms via synthesized lookups), Hebrew, Thai/Lao, Hangul,
  Indic, Khmer, Myanmar (+ Zawgyi), USE. The syllable scanners are
  HarfBuzz's Ragel tables, and the Indic and USE category tables come from
  HarfBuzz's generated headers: `go run genmachines.go -hb <harfbuzz>`
  rewrites syllabic_tables.go.
- Remaining misses: AAT (kerx, morx, trak), cross-stream and vertical
  `kern`, Arabic PUA fonts (hb-ot-shaper-arabic-pua.hh), fonts sfnt can't
  open (dfont, CFF2, bitmap-only), Unicode 18, glyph IDs over 16 bits.

Next, in order:
1. **font/shape**: Arabic PUA fonts and cross-stream kern when convenient.
   Speed (2026-12-07): HarfBuzz-style set digests per lookup and subtable,
   cmap and GDEF caches, allocation-free matching and pooled buffers took
   900 characters of Latin from 250 to 100 µs (811 allocations to 4).
   PairPos class caches are the next step if it matters.
2. **font/color**: DONE 2026-12-07. COLR v0/v1 + CPAL, CBDT/CBLC, sbix,
   a port of HarfBuzz main's OT/Color and hb-paint (Painter mirrors
   hb_paint_funcs_t; Extents ports hb-paint-extents; hb_paint_bounded and
   hb_decycler ported; limits as HarfBuzz). font/sfnt now opens
   bitmap-only fonts (HasOutlines). Verified: 27/29 HarfBuzz main
   results-paint traces (2 CFF2 skipped; TestHarfBuzzPaint runs when
   RADLIB_HB_API points at harfbuzz/test/api, sparse clone with
   `git sparse-checkout set src test/api`), test-ot-color CBDT vectors,
   uharfbuzz goldens from testdata/gen.py. Gaps: SVG table, variations,
   non-PNG bitmaps.
3. **image/icc**: DONE 2026-12-07. Port of LittleCMS 2 (master): v2/v4
   matrix/TRC and lut8/lut16/mAB/mBA profiles, any device space, XYZ/Lab
   PCS, four intents, black point detection and compensation, built-in
   sRGB/Lab profiles, Float/Bytes/Words/Image, ToSRGB. Verified with a C
   harness over LittleCMS master (testdata/lcmsh.c; RADLIB_LCMS=<binary>
   RADLIB_ICC_DIR=<profiles> RADLIB_ICC_ALLPAIRS=1 go test -run LittleCMS):
   21,600 transforms within 2e-4. Pillow 13 bundles LittleCMS 2.19, which
   has the black point neutrality bug fixed on master in 6a5a890, so
   ibm-t61.icc perceptual/saturation differ from Pillow by up to 8 levels.
   Floating-point DToBx/BToDx (mpet) tags added the same day: segmented
   curves, matrices, float CLUTs, the Lab/XYZ normalisations; checked on
   100 profiles from testdata/genfloat.c (12,020 transforms). Named colour
   and v5 are not planned.
4. **image/avif**: DONE 2026-12-08. `video/av1` is a full AV1 decoder
   (port of the spec pseudocode, spec names kept; gentables.py regenerates
   tables.go from an av1-spec checkout), bit-exact with dav1d on every
   coding tool incl. film grain, on amd64 and 386. `image/avif` follows
   libavif's reader (non-strict, as browsers use it) and ports its
   built-in YUV->RGB converter: bit-exact with libavif built without
   libyuv (testdata/avifh.c harness) on its tests/data and on 122 files
   the tests build from the AV1 streams (mux_test.go has a small AVIF
   writer). Not done: gain maps (tmap), sato, iovl, YCgCo-Re/Ro and the
   constant-luminance matrices, large scale tile, AV2. DecodeAll fails
   when any frame fails (libavif returns the frames before it).

Known gaps: image/jpeg cannot decode arithmetic-coded or 12-bit JPEGs
(jpegmeta reports them). apng/gifanim/webp return the ICC bytes; callers
apply them with icc.ToSRGB.

## Round 2: compression and archives (2026-12-07)

Same rule: stdlib's compress/flate, zlib, gzip, bzip2 (decode),
archive/zip and archive/tar are used, not rewritten.

Done: compress/deflate64, compress/lz4, compress/snappy, compress/lzma
(LZMA, LZMA2, .lzma), compress/xz, compress/bcj, compress/bzip2 (encoder),
hash/xxhash, archive/zipx, archive/sevenzip (reader), archive/extract.
Round 3 below added the encoders and the rest.

## Round 3: compression (2026-12-07/08)

Josh said "continue all work"; the round-2 suggestions were done in this
order, all pushed to main:
1. compress/zstd encoder (levels 1-22, fast/dfast/greedy/lazy/btlazy2 and
   btopt from 16), dictionaries (ParseDict, RawDict, BuildDict fastCover
   trainer), dcz helpers (RFC 9842), archive/zipx method 93 writer.
2. compress/brotli encoder (q1-11; context clustering and static
   dictionary from q5, zopfli-style DP at q10-11).
3. compress/lzma optimal parsing at levels 4-9.
4. compress/ppmd (PPMdH + 7z range coder, encoder and decoder), wired into
   archive/sevenzip.
5. archive/sevenzip writer.
6. hash/xxhash XXH3/XXH128; seekable xz reader; zstd seekable format
   (compress/internal/seekable is the shared ReaderAt core).

Leftovers pass (2026-12-08, paused at Josh's request 00:17 UTC):
- DONE: zstd decoder about 3x faster (9340e3b, 9cfc11e). Decode ~95 to
  ~300 MB/s, streaming NewReader ~150 to 360-550 MB/s on 5 MB of Go
  source (libzstd ~1100 MB/s). Pull-based reader, pooled history, wild
  copies, FSE tables with base values folded in.
- DONE: Brotli q10-11 block splitting (compress/brotli/enc_split.go,
  ported from the reference encoder's block_splitter, cluster, bit_cost
  and metablock code): literal/command/distance block types, literal
  context maps per block type and distance context maps clustered to at
  most 256 codes, NPOSTFIX/NDIRECT chosen by cost, 1 MiB meta-blocks.
  The parser also improved: short matches (length 2-3) from a scan of
  the last 16/64 bytes, all 16 distance-cache codes, second-pass literal
  costs from the literals the first pass left, 2 passes at q10 and 3 at
  q11. Sizes (q11 ours / reference): 1 MB text 176733/174872, JS
  71373/70598, JSON 43494/44213, 1 MB binary 401205/396015, 5 MB Go
  source 718901/706053. q10 is smaller than the reference q10 on all of
  them. Speed: q11 about 0.45 MB/s (reference 0.5), q10 about 0.6 MB/s
  (reference 1.3). Remaining gap ideas: the reference's multi-start
  zopfli queue (several insert lengths per position), all dictionary
  match lengths per position, histogram RLE optimisation before
  building codes.
- DONE: ZIP PPMd (method 98). compress/ppmd variant I (model8.go,
  codec8.go: port of 7-Zip's Ppmd8.c/Ppmd8Dec.c/Ppmd8Enc.c) and zipx
  read/write. Byte-identical to 7-Zip 23.01 on 15 entries (orders 2-16,
  1-128 MiB, restart and cut-off, up to 5 MB). Minimum model memory 4 KiB:
  at 2 KiB the cut-off restore loops forever (the order-0 context alone is
  over 3/4 of memory), in 7-Zip's code too. Freeze restore (method 2) is
  rejected, as 7-Zip does.

Other ideas, not started:
- Brotli shared dictionaries (dcb; no reference implementation in the
  sandbox).
- zstd long-distance matching.
- 7z writer: encoder reuse across non-solid files; BCJ2.
- Fuzz targets for archive/zipx and compress/bcj (reviewer note below).

## Round 2: networking, Intl and app libraries (2026-12-07)

Same rule: net/http (HTTP/1.1, HTTP/2), crypto/tls, encoding/json,
encoding/base64 and friends are used as they are; packages here plug
into them (http.RoundTripper, http.CookieJar, *net.Resolver).

Done: net/http3 Transport + AltSvcTransport, net/altsvc, net/websocket,
net/cookiejar, net/httpcache, net/doh, net/dataurl, net/bloburl,
intl/locale, intl/plural, intl/number, intl/list, intl/reltime,
intl/datetime.

Intl notes: data is CLDR 48.2 JSON (internal/cldr/fetch.sh), the version
Node 22's ICU 78.3 ships; the reference is Node's Intl, through the
generator scripts in each package's testdata. intl/datetime ports ICU's
DateTimePatternGenerator and time zone name fallbacks and V8's option
model; zone rules come from Go's time package, so tzdata differences
between Go and ICU show up as offset differences. POSIX-style zones
(EST5EDT) stay canonical with no names, as in ICU.

intl/collate (done): ports ICU 78.3 collation over CLDR 48.2 rules
(gen.go and fetch.sh build data/root.txt.gz from FractionalUCA and
data/rules.txt.gz from ICU's coll/*.txt bundles). Input is NFD. Han
implicit primaries follow ICU's radical-stroke (ucadata-unihan) order.
Verified: all of CollationTest_CLDR_NON_IGNORABLE/SHIFTED (UCA_TEST_DIR,
default /tmp/uca); 297,013 comparisons from Node 22 across all 151 locales
Node lists, with random option sets and every valid co type, plus 2,587
resolvedOptions records (testdata/node_collate.js regenerates both);
fuzzed NewRules and Compare. Gaps: no sort keys (Intl has none; add a Key
method matching compareCEs if a consumer needs one); [optimize] is parsed
and ignored, as it only affects speed.

Next, in order:
1. Config formats done: encoding/toml (TOML 1.1 + 1.0, toml-test, tomllib
   differential), encoding/yaml (YAML 1.2, yaml-test-suite, npm yaml
   differential), encoding/ini (configparser semantics, differential).
   CSV, logging and flag are in the standard library (Josh's rule), so
   they are not planned.
2. SQLite file-format reader: done (encoding/sqlite). Not done: key lookup in indexes and WITHOUT ROWID tables (needs the collations), a writer.
3. Embedded KV store: done (storage/kv). Not done: nested buckets, a way to compact a file, online backup, a free list that is not rewritten whole at every commit.
4. fs watching: done (sys/fswatch). The kqueue backend passes on macOS (a recursive-watch bug fixed there); BSDs untested; Windows would need ReadDirectoryChangesW over syscall (polling works there now).
5. Standard paths: done (sys/dirs). Windows known folders (SHGetKnownFolderPath) are approximated from the home directory.
6. Keyring: done (sys/keyring, Secret Service with the DH/AES session, prompts, locking; tested against gnome-keyring 46 and secret-tool). macOS Keychain backend (generic passwords via sys/ffi) passes on macOS 27, including KEYRING_TEST_KEYCHAIN=1. Not done: Windows Credential Manager, KWallet's own API (KWallet 5.97+ serves the Secret Service anyway).
7. i18n message catalog: done (intl/message, ICU MessageFormat v1, differential against @messageformat/core). Not done: MessageFormat 2, choice/spellout argument types.

intl/number formatRange done (ICU NumberRangeFormatterImpl with V8's settings; 51,846 Node cases incl. parts/sources). Learned: identity uses ICU Formattable equality before rounding (doubles, so -0 == 0 and long decimal strings equal as doubles); shared modifiers nest as range prefix, middle prefix, outer prefix, numbers, range suffix, middle suffix, outer suffix; V8 part sources come from ICU spans that ignore currency spacing; unlisted plural range pairs give other; ICU's i operand keeps the last 18 digits (pt 1e21 is one).

intl/datetime formatRange done (ICU DateIntervalFormat + DateIntervalInfo with V8's span/part rules; 96,353 Node cases over 766 locales). Learned: V8 spans come from ICU addOverlapSpans (fields that occur twice), so a month shared by both dates is "shared"; the interval's single-date pattern uses getBestPattern without MATCH_HOUR_FIELD_LENGTH; DTPG patterns stop after 50 tokens (MAX_DT_TOKEN, tok's long style); ICU has no metazone before 1970 (missing from = 1970-01-01), so older dates get GMT offsets or location names; cldr-json fills atTime laterally from the same locale's standard formats, ICU inherits it from the parent (fr-ML).
intl/displaynames done (ICU LocaleDisplayNamesImpl + V8's DisplayNames; 140k Node cases over 766 locales, three differently seeded samples agree). Learned: V8 resolves the locale against ICU's locale bundle list (locales/*.txt incl. default-content ones; nb-SJ is in the source but not the index), not CLDR's; ICU builds dialect ids in a buffer it never clears, so a tag with script and region only tries language_script_region; deprecated region/language codes (BU, UK, iw, ...) are retried as their replacements; ucurr_getName returns the typed code when it has no name, root names its own currencies by code; some ICU lang bundles (yrl) carry a "root" language name cldr-json drops. cldr-json main/<loc>/*.json fetches fail transiently: re-check 404s before trusting a missing file.
intl/duration done (Intl.DurationFormat over intl/number units and intl/list "unit" lists; the ECMA-402 2025 algorithm, ES2025 fractional-unit rules). Reference: Bun/Node with ICU 78.3, ~12k comparable cases per sample over 766 locales (3 salts agree, output/parts/resolvedOptions). V8 and JSC still implement the older draft where they differ (fractional units with display "always", a zero minutes value shown before seconds; these cases are skipped and covered by hand tests). V8's digital separator is ICU's time separator symbol when it is "." U+FF1A or U+066B, else ":", and digital hours are never padded (what V8 and JSC do; the spec leaves both to the implementation). Known gap, in intl/number and so also here: ICU's CLDR sources give some locales their own symbols for non-default numbering systems (sv/nb/nn arab, ms arabext, ...) that cldr-json leaves out (it carries only the default and latn tables), and ICU does not ship 124 of the 765 locales cldr-json has besides `und` (ht, ss, aa, ...; ICU serves `und` through root), which V8 resolves to en-US (script variants such as az-Arab to their language); since #107 the Go side does too (cldrdata.NewService). About 2.5% of locale x numbering-system pairs differed from Node for these reasons before #107 (generate with a NumberFormat loop over `numberingSystems.json`; fix means fetching CLDR XML or ICU .txt for the symbol tables).
Gaps: intl/datetime is Gregorian only; no live HTTP/3 test in the sandbox (no UDP).

## JavaScript engine (script/js), deferred to the end

Josh (2026-12-08): the JS engine waits until the other workstreams are
done, then runs as stages split across a few workers. Design decisions are
in `script/js/DESIGN.md`. Done so far: `script/js/ast` (syntax tree, tokens,
scope/binding types, WTF-8 helpers, test). Nothing else is started.

Measure everything with test262 (`git clone --depth 1
https://github.com/tc39/test262` works in the cloud sandbox). Run each test
in a fresh realm, strict and sloppy as the flags say. Report pass rates per
directory. `node` and `bun` are in the sandbox for differential checks.

### Stages and workers

Stages 1 and 3 can start together. Stage 2 starts when stage 1's resolver
is usable (it can begin earlier against the AST alone). Stages 4a-4d start
once stage 3's object API and stage 2's call path exist, and run in
parallel. Suggested models: Opus high for stages 1-3, 5 and 4b; Sonnet or
Opus medium for the more mechanical 4a, 4c, 4d; a Fable reviewer at
medium per stage, high for stage 2 and 3.

1. **Parser** (`script/js/parser`). Lexer (regex vs divide decided by the
   parser, template rescanning, ASI, line-terminator flags), full ES2026
   grammar with cover grammars (arrow params, destructuring, async arrows),
   early errors, regex literals validated with `text/regex`, and a resolver
   pass that fills `ast.Scope` and `Ident.Ref`, marks `Captured`, `Dynamic`
   (with, sloppy direct eval), `UsesArgs`, `UsesThis`, Annex B function
   hoisting. `FuzzParse` must never panic or hang.
   Interface out: `parser.ParseScript/ParseModule(src string, opts) (*ast.Program, error)`;
   error type carries position and is always a SyntaxError.
   Target: 99%+ of test262 negative `phase: parse` tests rejected, and every
   positive test in language/ and built-ins/ parses.
2. **Compiler and interpreter core** (`script/js`: compile*.go, vm*.go).
   Bytecode stack machine with inline cache slots, registers for uncaptured
   locals, heap environments for captured ones, by-name lookup for dynamic
   scopes, closures, an explicit frame stack (JS-to-JS calls stay in one
   run loop; only native re-entry recurses in Go, on the same depth
   counter), try/catch/finally via handler tables with throws as error
   values (no panic/recover; natives return `(Value, error)`),
   generators and async functions as saved frames, classes (fields,
   private names, static blocks, super), destructuring, spread,
   for-in/of, labels, direct and indirect eval, `arguments` (mapped and
   unmapped), tail of strict/sloppy differences.
   Interfaces in: AST from stage 1, object API from stage 3.
   Target: language/ 90%+ (excluding module-code and features owned by 4x).
3. **Object model and runtime base** (`script/js`: value.go, string.go,
   object.go, shape.go, realm.go, agent.go). `Value`, UTF-16/ASCII/rope
   strings, symbols, BigInt over `math/big`, shapes and slots, property
   descriptors, the ordinary internal methods ([[Get]], [[DefineOwnProperty]]
   etc.), the exotic-object handler interface, realms and intrinsics
   registry, abstract operations (ToPrimitive, ToNumber, ToString,
   ToPropertyKey, SameValue, IsLooselyEqual, ...), Error objects, the job
   queue, and WeakRef/FinalizationRegistry on `weak.Pointer` and
   `runtime.AddCleanup` with cleanup jobs posted back to the job queue.
   Interface out: the Go API every built-in uses (`NewObject`,
   `DefineMethod`, `Get/Set/DefineOwnProperty`, `Throw(TypeError, ...)`,
   `Call/Construct`, `NewNativeFunction`).
   Target: built-ins/Object, Function, Symbol, Error, NativeErrors,
   WeakRef, FinalizationRegistry 90%+ (with stage 2).
4. Built-ins, in parallel, each in its own files under `script/js`:
   - 4a **Core library**: Array (incl. ES2023 copy methods), String
     (Unicode-aware, normalize via `unicode/norm`), Number (exact
     toString/toFixed/toPrecision), Boolean, Math, JSON, globalThis,
     URI functions, Array/String iterators.
     Target: those built-ins/ dirs 95%+.
   - 4b **Async and iteration**: Promise (all combinators,
     withResolvers, try), job queue wiring, Iterator helpers,
     async-from-sync iterator, async generators' queue,
     AsyncIterator, DisposableStack/AsyncDisposableStack, `using`.
     Target: built-ins/Promise, Iterator, *Generator*, AsyncFunction 95%+.
   - 4c **Collections and binary data**: Map, Set (with set methods),
     WeakMap, WeakSet, ArrayBuffer (resizable, transfer),
     SharedArrayBuffer, TypedArrays, DataView, Atomics (single-agent first),
     Uint8Array base64/hex.
     Target: those dirs 90%+.
   - 4d **RegExp, Date, Proxy, Reflect**: RegExp over `text/regex` (all
     Symbol.* methods, lastIndex rules, legacy statics from Annex B), Date
     (parsing, local time via `time` and the system zone), Proxy with all
     invariants, Reflect.
     Target: those dirs 95%+, annexB 90%+.
5. **Modules, embedding API, Intl glue**. Source text module records
   (link, evaluate, cycles, top-level await), dynamic import, import
   attributes and JSON modules, namespace objects, host hooks (module
   loading, rejection tracking, import.meta), the public embedding API
   (realms, eval, native classes whose instances carry Go host data for
   DOM nodes, value conversion), and Intl.* built on `intl/`.
   Target: language/module-code, import, export 95%+; intl402 80%+.
6. **Hardening**: test262 runner in `script/js/internal/test262`
   (stage 1 should start it for the parse targets), conformance sweep,
   performance pass on the hot interpreter paths, and a full Fable review.

Pick-up point: start stage 1 (parser) and stage 3 (object model) in
parallel workers, plus the test262 runner skeleton.

API sketch (2026-12-08 9:30 PM CST, branch `sketch/js-engine`):
`script/js/DESIGN.md` now holds the embedding API, package layout, limits,
stage plan and the first three branches with their review gates. It
supersedes this section where they differ (ES2026 scope, frame stack,
error-return throws).

Documentation rule (Josh, 2026-12-08): APIs must be easy to use and never broken; every package keeps a package comment, a doc comment on every exported identifier, runnable Example functions for the main uses, and a current README section. intl/duration, intl/displaynames and intl/datetime formatRange now have examples; still to add examples: the other intl packages, net/*, encoding/*, storage/kv, sys/*.

## Round 4: documents and file formats (started 2026-12-08)

Scope from Josh, in order: PDF (parse, text, rendering, encryption,
incremental updates), Markdown (CommonMark + GFM), EXIF/XMP/IPTC, DOCX and
XLSX read/write, ODF read, EPUB, RTF, QR encode/decode, a SQLite-format
writer for encoding/sqlite, full-text search. Depth rule from Josh: what
real apps need, solid on common paths; exotic corners deferred and listed
here. Reference tools in the cloud sandbox: poppler-utils (pdftotext,
pdftoppm, pdffonts), and a pip venv with pymupdf, pypdfium2, pikepdf,
reportlab, python-docx, openpyxl, odfpy, EbookLib, segno, zxing-cpp,
cmarkgfm; LibreOffice headless; pandoc. pdf.js's test PDFs come from
raw.githubusercontent.com by the names in its test_manifest.json; the
py-pdf/sample-files repository has a files.json index.

### doc/pdf

Done: reader (xref, object streams, repair, encryption R2-R6), filters
(Flate, LZW, AHx, A85, RL, predictors), page tree, content interpreter
(graphics state, text state, forms, Type 3, marked content), fonts for
text, annotation appearances, text extraction and layout.

Next: CCITT decoder; rendering (move radui-go gfx's rasterizer into a
radlib package, then colour spaces via image/icc, images, shadings,
embedded font programs: TrueType/OpenType through font/sfnt, bare CFF,
Type 1); TrueType cmap reverse lookup for CID fonts without ToUnicode;
outlines, links, form fields, attachments; an incremental-update writer.

Deferred: JBIG2 and JPX images, public-key security, Adobe's predefined
CMap files (CID mapping for CJK fonts that use them; text is decoded
through the byte encoding instead), XFA forms, pdftotext -layout mode.

Writer done 2026-12-08 (for the notes app's PDF export): NewWriter,
pages as a top-left Canvas (paths, colours with alpha, line styles,
transforms, clipping), standard-14 fonts (WinAnsi) and embedded
TrueType/CFF/CID-keyed fonts as renumbered subsets with ToUnicode
(font/sfnt SubsetRenumbered: inlined subroutines, compacted strings; a
missing character gets its own .notdef copy so it still copies), shaped
glyphs from font/shape, images (Flate with PNG prediction + SMask alpha;
JPEG passthrough with ICC), URI and internal links, outlines, Info and
XMP metadata. Pages stay open until Close (TOC, "page N of M" footers);
Canvas.Finish streams a page early. Checked with our reader, poppler
(pdftotext, pdffonts, pdftoppm), MuPDF, PDFium and pikepdf; fuzzed.
Possible later: tagged PDF / PDF/A, encryption, form fields, xref
streams and object streams (smaller files), gradients and patterns,
vertical text, a text-layout helper (line breaking with unicode/linebreak).

### doc/markdown

Done 2026-12-08: CommonMark 0.31.2 + GFM parser (port of the cmark /
commonmark.js block and inline algorithms with cmark-gfm's extensions),
source ranges on every node, HTML renderer with smart punctuation, hard
breaks and a safe mode. Spec, extension and regression tests pass; a
differential harness against commonmark.js lives outside the repo (random
inputs from markup fragments; differences left are commonmark.js quirks).

Possible later: front matter (YAML/TOML) as a node, heading IDs, math
($...$), definition lists, a CommonMark renderer (tree back to Markdown,
for editors that rewrite documents), alerts (> [!NOTE]).

### text/fts

Done 2026-12-08 (pulled ahead for the notes app): in-memory index with
fields, query parser, BM25 identical to FTS5, highlight, snippet,
WriteTo/ReadFrom. Possible later: stemming (Porter2) as an opt-in
Tokenizer, term suggestions for autocomplete, faster Add (tokenizer
allocations dominate: ~0.17 ms per 300-word document).

### Image metadata

Done 2026-12-08: image/xmp, image/iptc, image/meta (read six formats,
merged Summary, Rewrite/Strip for JPEG, PNG, WebP). Possible later: an
EXIF encoder (edit tags, not just replace the block), JPEG extended XMP
on write (packets over 64 KB are refused with ErrTooLarge), rewriting
TIFF and HEIF, maker notes.

### Pick-up for the remaining formats (parked 2026-12-08, notes-app path first)

Resumed 2026-12-08 as the second breadth stream. Done: text/fts, image
metadata, the PDF writer, doc/xlsx (reader with Excel number formatting,
writer with styles; doc/internal/opc is the shared OPC package layer),
doc/docx (reader, writer, Markdown both ways).
XLSX possible later: rich text runs and comments on read, images and
charts on write, conditional formatting. DOCX possible later: headers
and footers, comments, text boxes, equations as text, styles from a
template document on write. image/qr done (encoder, decoder; possible
later: a sampler that follows the timing patterns for lens-distorted
photos, several codes per image, Micro QR). doc/epub done (reader,
writer), doc/odf (ODT/ODS readers), doc/rtf (reader; possible later:
headers/footers, comments, text boxes, an RTF writer). Next, in order:
the SQLite-format writer for encoding/sqlite, then PDF rendering (see
doc/pdf Next). Paused 2026-12-08 7:40 AM CT at the start of the SQLite
writer: a draft of its schema side (constraints, autoindex numbering,
CREATE INDEX parsing, stored SQL) is in the project files at
radlib-wip/sqlite-wschema.go.txt, not compiled. Design: Writer over an
io.WriterAt (Create(path)), Exec for CREATE TABLE/INDEX/VIEW/TRIGGER,
Insert/InsertColumns buffering records in memory, B-trees built bottom-up
at Close (schema last, rooted at page 1), SQLite affinity rules (checked
with Python sqlite3 3.53: NUMERIC turns integral reals into integers,
float-to-text uses 15 then 17 digits), BINARY/NOCASE/RTRIM collations,
UNIQUE checked at insert, autoindexes numbered in constraint order with
duplicates (same columns and collations) skipped, cells padded to 4
bytes. Oracle: Python sqlite3 (integrity_check, typeof/quote) plus a
read-back with this package.

## Round 4: web platform (started 2026-12-07 10:23 PM CT)

Scope (Josh, via the coordinator): WebSocket client and server, Server-Sent
Events, HTML parser, CSS parser with selectors and cascade, SVG parser and
renderer, CSP, CORS/origin and SRI helpers. Depth: what browsers and real
apps need, solid conformance on the common paths, exotic corners deferred.
The HTML/CSS/SVG parsers live in radlib-go (web/, image/svg) as general
parsers; niton's engines build on them.

| Item | State |
|---|---|
| net/websocket server | DONE. `Upgrader`, server-side permessage-deflate with context takeover, server_max_window_bits via Huffman-only output. Autobahn: 1-10 all OK (301 cases), 12.x and 13.x all OK (216 cases, messages up to 4 MiB, every window size and context-takeover combination); run each group in its own container (the suite's memory grows across cases). |
| net/sse | DONE. Decoder, Client (reconnect, Last-Event-ID, retry), Writer. Checked against undici. |
| web/html | DONE. Spec as of whatwg/html main, Nov 2026 (processing instructions, customizable select, frameset-ok reset on implicit body). Not done: declarative shadow roots, `<template for>` patching, sanitizer config, document.write. |
| web/css | Syntax layer DONE: tokenizer, parser (css-syntax-3 ED Dec 2026 with nesting), byte decoding, An+B, serializer; css-parsing-tests pass. Values DONE: math functions, colors (Color 4/5, matches Chrome 158 on 8,381 inputs; known diffs rec2020 curve, a98 matrices). Deferred: calc-size(), random(), progress(), sibling-index(), device-cmyk(), @color-profile. web/css/selector DONE (Selectors 4 + nesting, Element interface, HTML adapter, specificity; Chrome querySelectorAll oracle on WPT fixture, testdata/chrome.sh; :has()/nth-of are uncached, so whole-document queries can be quadratic). web/css/media DONE (MQ4/5, Env, matches Chrome matchMedia on 250 queries). web/css/property DONE (webref-generated table + value-syntax matcher; WPT parsing 7,447/7,697; Registry.Expand shorthand expansion matches Chrome on 953/961 cases; regenerate with gen.sh WEBREF=webref/ed/css). web/css/cascade DONE (origins, layers, var(), @property, logical props, nesting, @import/@supports/@media; Chrome getComputedStyle oracle testdata/chrome.sh, 7,403 values; UserAgentSheets = HTML Standard rendering CSS split into UA/hints/quirks by testdata/htmlua.py (needs the whatwg/html source file); selector gained :heading/:heading(); known diff: Chrome reverts an important revert-layer to the UA origin). Cascade deferred: @container, @scope, @starting-style (reported by AtRules, not applied), shadow DOM scoping (:host, ::slotted), revert/revert-layer coming from var() (acts as unset), an ancestor Bloom filter for descendant selectors (StyleDocument is ~125 us per element on a 3,000-rule sheet). Oracle: google-chrome headless works in the cloud sandbox (`--headless --no-sandbox --dump-dom`). |
| image/svg | Stage 1 DONE: XML (internal DTD entities, 16 MB cap) to Element (selector.Element), cascade with SVG UA sheet and presentation attributes, render tree (Group/Path/Image, plain data, renders on any gfx.Canvas), structure (use/symbol/nested svg/switch/systemLanguage, viewBox, transform-origin), shapes, path data, gradients, patterns, clip-path, mask, opacity/blend/isolation, <image> (PNG/JPEG/GIF/WebP/SVG/svgz, data: URLs, Options.Load; SVG images load only data: URLs, like browsers), markers (path/line/polyline/polygon only, like Chrome), paint-order, context-fill/stroke (markers and use), mask color-interpolation. image/gfx is the rasterizer (moved from radui-go, which aliases it). resvg suite: 1,025/1,815 (testdata/resvg-pass.txt; RESVG_TESTS=<resvg>/crates/resvg/tests/tests; sparse-clone github.com/linebender/resvg). Chrome is the tie-breaker where we differ from resvg: /tmp/chromecmp.py-style check (Chrome screenshot of an <img> at the reference size vs ours vs resvg). Known diffs where we follow Chrome: markers on rect/circle, empty gradient with fallback paints none, rgba() percent alpha, invalid gradientTransform, rem/vw units, symbol transform ignored like resvg. Reviewer bomb findings fixed (2026-12-08): clip paths, masks and patterns are memoised per (element, bbox, viewport) so the tree is a DAG; the renderer caches their pixels per device transform and has an offscreen budget (64x canvas pixels, at least 2^24); MaxNodes default lowered to 100,000. Perf follow-up: resolving costs ~25 us per element (100k flat rects: 2.5 s parse, 2.6 s render), mostly cascade Style allocation and GC; style sharing for <use> instances and a cheaper Style would help. Reviewer round 2 fixed: nested opacity groups collapse into one layer and open layers are bounded; offscreen layers cover only the clip/mask/filter area; exact pattern tiles skip filtering (30-level mask+pattern chain: 4 s at 2000 px, linear). All remaining paint-servers diffs match Chrome. Pick-up: marker recursion cases, then filters (417 tests), text (398, font/sfnt + font/shape + sysfont). Not planned: SMIL animation. |
| web/sri | DONE: metadata parsing, strongest-algorithm matching, Verifier, Sum; Chrome 158 oracle (testdata/chrome.py). Deferred: the Integrity-Policy header (2025 addition). |
| web/csp, web/cors | PAUSED 2026-12-08 7:40 AM CST (Josh low on usage). web/cors started, nothing pushed: draft of the header and method rules (safelisted/forbidden headers, ParseRange, UnsafeRequestHeaderNames, SplitHeaderValue, token lists) saved at /mnt/project-files/wip/web-cors/headers.go, untested. Pick-up: finish web/cors (Request{Origin, Method, URL, Header, Credentials, Preflight}; NeedsPreflight, PreflightRequest, CheckPreflight(r, status, header), Check, FilterHeaders, preflight Cache capped at 2 h like Chrome, server Policy middleware with Vary: Origin and `*.example.com` patterns), checked against Chrome 158 headless with a two-port local Go server; then web/csp (CSP3). Spec sources: fetch.bs and webappsec-csp.bs from GitHub raw. After that, image/svg pick-up above. |

Deferred: WebSocket over HTTP/2 (RFC 8441) waits for net/http support.

## Docs pass and API.md conformance for v0.1 (2026-12-08)

Docs: every exported identifier has a doc comment, and every public
package has a runnable Example, except script/js/ast (doc comments wait
for the JS stage). Examples check their output wherever the result is
deterministic; ones that need a server or a desktop session (net/doh,
http3, quic, sftp, ssh, sys/keyring, sys/portal) and the darwin-only
sys/ffi and sys/objc compile only.

API.md conformance (scan of every public package with go/ast, then by
hand). Fixed: sys/dbus error messages used "d-bus:" (now "dbus:");
zipx's package doc pointed at a moved Extract; ssh gained
KnownHosts.HostKeyCallback (Check had a different signature from
ClientConfig.HostKeyCallback, so every caller wrote the glue).

Known deviations, kept (changing them would break callers):
- Options by value instead of *Options with nil for defaults: the intl
  constructors (collate, datetime, displaynames, duration, list, number,
  reltime: they mirror the JS Intl option bags, and the zero value is
  the default), ini.Parse, mimesniff.Sniff, hotkey.Register, notify.New,
  tray.New, ppmd.NewWriter/Encode, jose.Encrypt, jwt.SignAndEncrypt,
  regex.CompileOniguruma. All have useful zero values.
- Functional options: oauth2.AuthCodeOption (mirrors x/oauth2, allowed)
  and intl/message.Option.
- Get-prefixed names: keyring.GetPassword (pairs with SetPassword),
  dbus.GetProperty/GetAllProperties (D-Bus method names),
  url.Params.GetAll (URLSearchParams.getAll), rtp.GetExtension,
  desktopentry.GetLocale.
- Error types with value receivers (API.md asks for pointers):
  ocsp.ResponseError. errors.As callers use the value type, so
  switching would break them. (pdf.UnsupportedFilterError became a
  pointer before v1.0.0, issue #34.)
- Package-level mutable configuration: none left; intl/collate.DefaultLocale
  became a constant before v1.0.0 (issue #45). The exported vars are
  fixed values (paper sizes, tables, signatures, encode sets)
  documented as read-only.
- Decoder shapes differ: image/gifanim has package-level
  Decode/DecodeAll/Parse with no MaxPixels option, while apng, webp and
  avif use a Decoder struct with MaxPixels. Add gifanim.Decoder later
  (non-breaking).
- bzip2.NewWriter takes *WriterOptions since v1.0.0 (#36); snappy.Decode(dst, src)
  follows golang/snappy.
- ssh.FingerprintSHA256 returns the base64 body without "SHA256:"
  (x/crypto/ssh includes it); documented.
- cookiejar.SetCookieString is document.cookie (refuses HttpOnly); easy
  to mistake for storing a Set-Cookie line. SetCookieHeaders is that.
- net/sftp.Client works with string handles only: no file type with
  io.Reader/Writer/Seeker and no fs.FS. Worth adding (non-breaking).
- portal.OpenFile takes a bare multiple bool beside FileOptions.

Panics: 70 panic calls reviewed. All are Must* helpers, checks on
embedded data, documented programmer errors (text/buffer ranges,
fts.Add past MaxFields, html node misuse, the read-only standard CSS
property registry), or internal panic/recover inside parsers (toml,
yaml, av1, collate rules, kv transactions) that return errors at the
API boundary. No bad-input panic found by the scan.

Contexts: every network call takes a context except ssh.DialAgent and
dbus.Dial/DialSystem/DialAddr, which connect to local sockets.

## Checks before pushing

`go vet ./...`, `GOARCH=386 go vet ./...`, `go test ./...`, `go test -race` on the touched packages, gofmt.
Code goes branch, independent review, merge; only PLAN.md goes straight to main (`git pull --rebase` first).

- **cgo and -race (Josh, 2026-12-09):** "when I say no Cgo, I don't mean that you can't use cgo for testing race conditions. Just that you can't require or rely on cgo to build". No package may need cgo to build; builds and releases are `CGO_ENABLED=0`. cgo in tests is fine.
- **Never print remote URLs or the token** (`git remote -v`, `git remote get-url`, `git config remote.*`); use `git ls-remote origin` for refs. Added 2026-12-09 after a worker thread printed one.
- **-race is a merge gate (Josh, 2026-12-09):** every branch passes `go test -race` on linux/amd64 (darwin too where a session can run it) before merge, and a tag needs a clean `go test -race ./...` on main. Packages with goroutines, locks, channels or callbacks must have tests that exercise concurrent use. The Audits worker runs a -race sweep of both repos (used packages first); apps run -race in their own suites.

## Reviewer notes: fonts (2026-12-08 5:35 PM CST, branch rv/fonts)

Reviewed font/sfnt, font/shape and font/sysfont for correctness and
hostile input (radui text rendering and RadTrace text recognition use
them; sysfont reads whatever is installed). font/outlinetext untouched.
The branch is rebased on main 4b94002. Before every push: gofmt; go vet
on linux/amd64, linux/386, linux/arm64, darwin/arm64 and windows/amd64;
go test -race and GOARCH=386 on the three packages. Every commit passes
on its own (amd64 and 386). doc/pdf, font/color, font/outlinetext and
radui-go/text (through a go.work) still pass.

References: fontTools 4.69.1 and uharfbuzz 0.57.0 (HarfBuzz 15.0.0) over
the 111 faces fc-list reports here (109 files, Type 1 excluded), fc-query
for names, and HarfBuzz main 4556337's test/shape/data/in-house. The
scripts lived in the reviewer's scratch space; rebuild them from this
description when needed.
- Outlines (HarfBuzz draw funcs): all 810,846 glyphs equal (bounds within
  1e-3, area within 1e-6 relative). cmap: all 771,468 entries equal
  fontTools getBestCmap. Advances, side bearings, names, weights equal.
- Shaping 8,991 words against uharfbuzz on the installed fonts: equal
  except Noto Color Emoji (see open items).
- In-house shaping tests: 5,043 of 5,187 run cases pass (options the
  harness cannot pass, such as --unsafe-to-concat, --variations and
  --font-size, are skipped). The 144 misses: AAT kerx 56, cross-stream
  kern 36, morx 22, trak 2; Arabic PUA fallback 17; fonts sfnt refuses
  (dfont, no hhea, no glyf, CFF2-only) 6; macOS fonts not present 3;
  kern format 1, glyph ID over 16 bits, HarfBust 1 each.
- Fuzzing: new targets per table (sfnt: FuzzCmap, FuzzGlyf, FuzzLoca,
  FuzzCFF, FuzzHmtx, FuzzHhea, FuzzHead, FuzzKern, FuzzGPOSKern, FuzzName,
  FuzzOS2, FuzzPost, FuzzComposite; shape: FuzzGSUB, FuzzGPOS, FuzzGDEF,
  FuzzKernTable, FuzzCmap14, FuzzVertical), one minute each, plus the
  existing FuzzParse (5 min), FuzzShape and FuzzFont. FuzzGSUB found the
  Script panic below; the rest found nothing.
- Hostile GSUB stays bounded: a self-recursive context lookup over 60,000
  lookups and 10,000 glyphs shapes in 1 s; 2,000 MultipleSubst lookups
  stop at the buffer limit (512,000 glyphs) in 0.3 s. Limits equal
  hb-limits.hh (nesting and context 64, length and ops factors) except the
  ops ceiling, 0x1FFFFFFF here against 0x3FFFFFFF.

Fixed (severity, commit):
- High, 495a6f9: font/shape panicked on a GSUB or GPOS whose Script
  offset points at the table's last byte (layout.go selectLanguage).
- High, 431ee69: under GOARCH=386 font/shape panicked on a long loca entry
  of 0x80000000 and on an Apple kern subtable whose length wraps the end
  offset; cmap 12 and Apple kern counts of 2^31 or more read nothing on
  386 where 64-bit builds read the table.
- High, bc5ff21: sysfont.Scan opened a FIFO named *.ttf and hung forever,
  and did not follow directory links (a linked font directory, NixOS,
  linked ~/.fonts gave nothing). Now follows links, reads each real
  directory once to depth 64, opens regular files only.
- Medium, 311392a: Inter's FontMatrix (1/2048 written short) scaled every
  CFF coordinate by 0.9999974; treated as identity like FreeType.
- Medium, fe4969b: composite glyphs: USE_MY_METRICS, point-matched
  components (drawn at the origin before), unsigned point numbers,
  component cycles and truncation, nesting 64, as HarfBuzz.
- Medium, 8c29b64 and 422b661: CFF seac accented glyphs drew empty and
  dotsection failed the glyph; subsets now keep seac components.
- Medium, 5499849: ReadInfo accepted fonts Parse refuses (CFF2-only,
  missing hhea or maxp), so sysfont listed faces that could not open.
- Low, 90250ac: CFF arithmetic could put Inf or NaN points in an outline.
- Low, c0ea8d7: names in (3,0) symbol-encoded records read as empty, so
  Scan skipped Wingdings-style fonts.
- Low, 306a639 and 18b2776: cmap or cmap 14 entries past NumGlyphs are
  now missing glyphs (no font fallback before).
- Low, 21edc35: GPOS kern pair tables that overrun their subtable (and a
  class-matrix offset that wrapped on 386) now drop GPOS kerning, as
  HarfBuzz drops the table, and Kern falls back to 'kern'. No installed
  face changes.

Open:
- HarfBuzz 15 no longer neuters: any sanitizer failure drops the whole
  table (HarfBust.ttf). font/shape and sfnt read leniently instead, so
  malformed fonts can shape differently from HarfBuzz. Only the GPOS
  kern subtables in sfnt are checked as HarfBuzz checks them.
- font/shape glyph extents ignore CBDT, sbix and COLR (HarfBuzz uses them
  first), so fallback mark positions differ on Noto Color Emoji.
- sfnt cmap 12 clamps a too-large group count where HarfBuzz and FreeType
  reject the subtable. Kern sums every script's 'kern' lookups, counts the
  second glyph's XPlacement, and ignores the MS kern override bit. CFF
  arithmetic operators are run (HarfBuzz rejects them). A composite's
  point-matching index ignores phantom points. charsetLookup is linear.
- sysfont: no cache (radui's Catalog scans once). Fonts only in the Windows registry
  (per-user installs outside %LOCALAPPDATA%\Microsoft\Windows\Fonts) are
  not found, nor macOS fonts downloaded on demand (under
  /System/Library/AssetsV2). Not run on macOS or Windows here (vet only);
  TestScanLinks builds for linux and darwin.

Independent review of the branch (2026-12-08 5:45 PM CST), fixed:
- Medium, c718dbe: the u16/u24/u32 accessors of sfnt, shape and color
  checked off+n > len, which wraps for off near the int maximum; on 386 a
  cmap 14 count of 390451570 made u24 panic (on main too). Now
  off > len-n; shape also bounds the cmap 14 counts by the table length.
- Low, bb36280: Go 1.23+ reports Windows junctions, OneDrive placeholders
  and other reparse points as ModeIrregular, which Scan skipped. It now
  follows them and refuses only FIFOs, devices and sockets.
- Low, 2de4c6e and 298c564: fonts and directories open with O_NONBLOCK on
  Unix (a FIFO swapped in after the mode check no longer blocks), and
  Scan reads at most 100,000 directory entries per root (a font directory
  linked to / ends).
- 91c8eea: font/color's hostile tests failed on wall clock under -race
  (TestLayerBomb 2.5 s against 2 s); the bound is the call count, the
  clock is now a 60 s hang guard.
Not changed: the review asked that a glyph without an hmtx left side
bearing not be shifted to xMin 0. HarfBuzz (hmtx accelerator gives 0,
Glyph::get_points shifts by lsb - xMin) and FreeType (system libfreetype,
FT_LOAD_NO_SCALE) both place it at xMin 0, as sfnt does; c448ab4 adds a
test with those reference values.

## Reviewer notes: MentorSoft sys packages (2026-12-08 4:56 PM CST, updated 5:15 PM CST)

Branch `rv/mentorsoft-sys` (from main at 995dca6; not merged). An
independent review returned "merge after fixes"; those fixes are the
515a6ea, 056ca21, 9ff0c4b and 1b4ad89 rows (5:15 PM CST). Scope:
sys/serial, sys/win32, sys/portal, which MentorSoft depends on (see
"Package usage"). sys/dbus and encoding/desktopentry were read only, not
edited (a separate reviewer is merging dbus fixes). Checks run: gofmt;
go vet ./sys/... ./app/... for linux/amd64, linux/386, linux/arm64,
darwin/arm64, darwin/amd64, windows/amd64, windows/386; `go test -race` on serial,
win32, portal and their in-repo users (assoc, hotkey, notify, power,
netmon, autostart); GOARCH=386 tests of the three. Windows-only code was
checked by cross-compiled vet and the compiler's escape analysis
(`GOOS=windows go build -gcflags=-m`), not run.

**Fixed (each Linux-testable fix has a test that fails before it):**

| Sev | Commit | What |
|---|---|---|
| High | f5aa6ae | sys/win32: Proc.Call and hresultCall lacked `//go:uintptrescapes`, so every `uintptr(unsafe.Pointer(&x))` argument was a plain integer to the compiler: stack locals (RECT, MONITORINFO, WINDOWPLACEMENT, registry outputs) stayed on the stack across Find and the variadic call, and heap objects referenced only by the uintptr (CreateWindowEx's class and title, which Windows reads during the WM_NCCREATE callback into Go) could be collected. **Needs a real Windows run.** |
| High | 21b911f | sys/serial (Windows): Read/Write gave the caller's buffer to overlapped ReadFile/WriteFile; escape analysis kept it on the caller's stack, which can move while the driver still uses it. Buffers are now heap-forced; `call()` marked uintptrescapes (DCB, COMMTIMEOUTS on the stack before); an abort from ResetOutputBuffer no longer reads as os.ErrClosed (see 9ff0c4b); COMMTIMEOUTS set at Open (Writes before the first Read used the previous program's timeouts); XonChar/XoffChar set to 0x11/0x13 (SetCommState fails when they are equal); a 0-byte Write no longer loops forever. **Needs a real Windows run.** |
| Medium | 5e6a3b6 | sys/serial (Windows): Drain used FlushFileBuffers, a synchronous call with no OVERLAPPED, on the overlapped handle; with a Read pending its completion is not safe, and Close waited behind it. Now polls ClearCommError's cbOutQue (as pyserial does) and returns os.ErrClosed once Close starts. **Needs a real Windows run.** |
| Medium | 0a00705 | sys/serial: Read returned io.EOF wrapped with the port name at a hang-up (USB adapter unplugged on Linux), so `err == io.EOF` failed and io.Copy, io.ReadFull and bufio.Scanner saw an error. |
| Medium | 1d338c4 | sys/portal: a context that ended during the method call (before the Request handle came back) left the dialog open; Close is now sent to the handle predicted from the token (Inhibit too). A Response not shaped (ua{sv}) read as success; replies without values panicked (vs[0]); file://host/path URIs became local paths. |
| Low | 001037a | sys/win32: ShellExecute, RegDWORD and RegString cut strings at a NUL (`a.txt\x00.exe`); they now refuse them. sys/assoc.Open already refused NUL. Windows part **needs a real Windows run** (TestShellExecuteRefusesNUL). |
| Low | 3962e56 | sys/serial (Linux): CIBAUD (separate input speed) left by an earlier program survived Open/SetOptions. |
| Low | b179f11 | sys/serial (Unix): SetDTR, ModemStatus, Drain, SetOptions, Break etc. after Close returned "use of closed file", not os.ErrClosed. |
| Low | 20c0247 | sys/serial (Unix): a device the poller refuses would give Reads that fail at once with EAGAIN and no timeouts; Open now returns ErrUnsupported. Matters for macOS (kqueue on ttys unverified). |
| Low | 27ae673 | sys/win32: ImmCompositionString indexed an empty buffer on a 1-byte size and ignored the second call's count; BrowseForFolder initialised COM on whatever thread it was on and never balanced it. **Needs a real Windows run.** |
| Low-Med | 515a6ea | sys/serial (Windows): Drain had no limit; it now returns an error matching the new `ErrDrainStalled` once the output queue has not shrunk for 1 s (poll every 5 ms; Close ends it within one poll). An abort with the port still open, and ERROR_DEVICE_NOT_CONNECTED / ERROR_GEN_FAILURE / ERROR_BAD_COMMAND (what USB serial drivers report after removal), now match the new `ErrPortLost` (Errno wrapped too); a Close-caused abort is still os.ErrClosed. Read and Drain docs say what each platform returns when the adapter goes away. Stall rule tested on Linux (TestDrainWatch). **Needs a real Windows run.** |
| Low | 056ca21 | sys/serial (Windows): rbuf/wbuf, which exist only to force the overlapped buffers onto the heap, carry a DO NOT REMOVE comment naming the bug; runtime.KeepAlive after each wait; TestEscapeAnchors (portable, source-anchored) fails if the stores, the KeepAlive calls or call()'s uintptrescapes go. KeepAlive alone would not move a buffer off the stack. |
| Low | 9ff0c4b | sys/serial (Windows): a Write ended by ResetOutputBuffer (PURGE_TXABORT) would have matched ErrPortLost after 515a6ea; purges are counted and that Write gets an error that is neither ErrPortLost nor os.ErrClosed. **Needs a real Windows run.** |
| Low | 280be9b | sys/serial (Windows): the purge count is a seqlock (bumped before and after PurgeComm, purges serialised), closing the window in 9ff0c4b where a Write that began just before PurgeComm reported ErrPortLost; rule tested on Linux (TestPurgedDuring). **Needs a real Windows run.** |
| Low | 1b4ad89 | sys/portal: TestInhibitClose covers release() and the ctx-ends-mid-call Close in Inhibit. |
| Doc | 06ba308 | Doc comments on DLLError.Error/Unwrap, DialogError.Error, portal.ErrClosed. |

**Windows Close change 8ee33c1, reviewed statically.** Correct as far as
static reading goes: Close marks the port closed under the mutex, so no
operation can begin after it; it re-issues CancelIoEx every 20 ms until
the WaitGroup of begun operations drains, which covers an operation that
passed begin but had not reached the driver; handles (port, two events)
are closed only after every operation has ended, so no handle is used
after close or reused. A blocked Read's GetOverlappedResult returns
ERROR_OPERATION_ABORTED and Read reports os.ErrClosed. Limits: a driver
that does not cancel reads holds Close until the read timeout (500 ms
with no timeout set, else the timeout); a Drain could not be cancelled
before 5e6a3b6.

**Josh: Windows run for rv/mentorsoft-sys** (MentorSoft built against
this branch, drive connected; test binaries:
`GOOS=windows GOARCH=amd64 go test -c ./sys/win32` and `./sys/serial`,
386 too; the serial tests are Linux-only except TestEscapeAnchors and
TestDrainWatch):

1. Connect and leave live monitoring running 10 minutes: no garbled values, errors or crash.
2. Write a parameter, read it back, then save and load a parameter set.
3. With RTS set to "toggle" (RS-485 converter), repeat 1–2: replies arrive and nothing hangs.
4. Run auto-find over two ports with the drive on the second: it is found and the first port is dropped.
5. Disconnect while a read is waiting: the app responds within a second, no freeze.
6. Unplug the USB adapter mid-monitoring: an error within a few seconds, no hang or CPU spin; note the exact error text shown. Replug and reconnect.
7. Start another serial program, change its port settings, close it, then connect with MentorSoft: works first time.
8. Exercise the UI: open/resize windows, file open/save dialogs, folder picker, copy/paste, typing in fields, IME if available.
9. Run win32.test.exe -test.v (GOOS=windows go test -c ./sys/win32): all pass.
10. Leave MentorSoft idle and connected 1 hour, then use it: no crash.

ERROR_ACCESS_DENIED (5) is not mapped to ErrPortLost; add it if Josh's unplug test shows it.

**Open (not fixed):**
- sys/serial: Linux and macOS Close waits for a Drain in progress, and
  Drain has no limit there (tcdrain is not interruptible; documented in
  the Drain doc). On Windows, which error a given USB driver returns on
  removal is not verified: ErrPortLost covers the codes known from
  usbser/FTDI/Prolific reports; others (such as ERROR_ACCESS_DENIED)
  come through as the driver's error (checklist item 6). Parity
  errors read as NUL on Linux (INPCK without PARMRK) but pass the
  received byte on Windows (fErrorChar off); not documented as a
  difference yet. Ports sorts "COM10" before "COM3" (string order).
  macOS backend still never run.
- sys/win32: `ptrFrom`/`FromLParam` reinterpret a uintptr as a pointer
  (hiding it from vet's unsafeptr check); acceptable for memory Windows
  owns, as documented, but callers must not use them on Go memory that
  is not otherwise kept alive. UTF16Ptr still truncates at NUL by design
  (titles, class names). Window procedures that panic crash the process
  (syscall.NewCallback); documented nowhere.
- sys/portal: for portals older than handle_token support, a Response
  that arrives before the handle is known is still missed (comment in
  request); GlobalShortcuts drops events when its 32-entry buffer is
  full (documented).
- Notes for the sys/dbus reviewer (not edited here): Client.Call holds
  c.mu across the socket send (client.go Call), so a send blocked on a
  full socket blocks every other caller and anything in the dispatch
  path that takes c.mu; Call's final select picks at random when the
  reply and ctx.Done are both ready.

## Reviewer notes: v0.3.4 security merge (2026-12-08 4:49 PM CST)

Independent review of sec/round4-web (a2a41dc, ba875af) and
sec/round4-sys (3707323..6f60154), both merged with --no-ff onto main
at 9715c35 (after fix/websocket-oidc): a52e3e3 (web) and 8d9a6d1
(sys). Every fix's test was rerun with the fix
reverted and fails (TestQueueBounded and TestExpandDeprecated checked by
reverting at the tip; 2759b8b's test lives in 0407737). On the merge:
gofmt clean (only text/highlight/testdata/sample.go, as before), go vet
on linux/amd64, linux/386, linux/arm64, darwin/arm64, windows/amd64,
go test ./..., -race and GOARCH=386 on the touched packages and
sys/portal: pass. Under a load average of 25 (other sessions' test
runs) three wall-clock limits were missed: doc/markdown TestPathological
and encoding/yaml TestAliasBomb (untouched, nothing here in their deps)
and, under -race only, sys/dbus TestDecodeBudget's 2 s limit for a
refused message (2.1 s and 2.8 s). All pass rerun; TestDecodeBudget's
limit is tight for -race on a busy host.

Checked beyond the branch tests:
- oauth2: chains self->other->self->self and self->self->self (302 and
  307) through http.Client, with a cloning RoundTripper above
  Transport: token on the same-origin hops only, never after leaving.
  net/http, http2, net/http3 and net/httpcache all set resp.Request to
  the request they were given, so the chain stays readable.
- jwt: foldName matches Go 1.24's encoding/json foldName exactly.
  Claim sets in the shape of Google, Azure AD v1/v2, Keycloak, Cognito,
  Auth0, Okta, GitHub Actions OIDC, Kubernetes and ADFS tokens parse.
- dbus sender check: the portal calls only org.freedesktop.portal.Desktop
  (well-known, any sender accepted); Request.Close is CallNoReply;
  Response signals go through the followed-owner Match, and its
  GetNameOwner now has to come from the bus. sys/portal's fake portal on
  dbus-daemon passes. radui-go a11y uses dbus.Conn, not Client.
- MentorSoft (26e2220, radui-go v0.2.2 and with radui-go main) and
  radui-go (5ba61b4) build, vet and pass against the merge with a
  scratch replace; both cross-build for windows/amd64 and darwin/arm64.
  radui-go's Wayland and pyatspi e2e tests skip here. Notes' App.ID
  win.radon.Notes passes the new ID check.

Open (not blocking):
- sys/dbus: replies to calls to well-known names are still taken from
  any sender (documented on Call). When the name is followed (the portal
  always is), the Client knows its owner and could require it.
- sys/dbus: descriptors sent with a handled call or a good reply but not
  referenced by its values stay open until the *os.File is collected.
- sys/dbus Client.Call holds c.mu across the socket send, so a blocked
  write stalls every other caller and the reader (which takes c.mu for
  each reply and signal). Medium-low: needs a bus that stops reading.
- sys/dbus Client.Call's final select picks at random when the reply and
  ctx.Done are both ready: the reply (and its descriptors, until GC) is
  dropped and ctx.Err returned for a call that completed. Low.
- auth/jwt members() and auth/oidc checkClaimNames (39715ea, merged in
  9715c35 before this merge) are two copies of one rule; move them into
  one internal package later (not done here).

## Reviewer notes: RadTrace parsers (2026-12-08 5:05 PM CST)

Scope: `image/exif`, `image/jpegmeta`, `text/textenc` as used on data from
untrusted PDFs. Branch `rv/p2c-parsers`, not merged. Each fix has a test
that failed before it.

**Fixed**

- High, `image/jpegmeta` Decode (jpegmeta.go, Decode): `image/jpeg`
  allocates the whole image from the frame header. A 40-byte file with a
  65535 x 65535 frame killed the process with an unrecoverable
  `fatal error: out of memory` (6 GB request) on amd64 and panicked in
  `image.NewYCbCr` on 386. `Decode` now returns `ErrTooLarge` (with the Info)
  over `DefaultMaxPixels` (2^26); `DecodeMax` takes another limit. Test
  `TestDecodeTooLarge`. Commit 6a9a4ee. Callers that wanted bigger scans
  than 67 Mpx need `DecodeMax`.
- Medium, `image/exif` memory (exif.go, `maxTotal`): the 16 MB limit counted
  file bytes but BYTE values are held as int64; 16 tags pointing at one
  1 MiB region allocated 635 MiB. The limit counts held bytes now
  (`heldSize`); slices are allocated once. `TestDecodedBudget`. b3af927.
- Medium, `image/exif` CPU (exif.go, `ifd`): skipped entries (bad type, too
  large) were free, so 4000 pointer tags into a 0xFF region made Parse
  visit 4000 x 65,000 entries, 3.2 s from an 800 KB file. `maxEntries`
  (65,536 looked at in total) bounds it. `TestEntryBudget`. b3af927.
- Medium, `text/textenc` Lookup (textenc.go, Lookup): `strings.ToLower`
  folds U+212A (Kelvin sign) to k and U+0130 to i, so `"\u212Aoi8-r"` found
  KOI8-R and `"\u0130so-8859-2"` found ISO-8859-2. The standard says ASCII
  case-insensitive. `TestLookupASCIIOnly`. 6bf0314.
- Docs, README Testing rows for textenc, exif and jpegmeta claimed checks
  that are not in the repository (780,000 strings against WebKit; ICC "in
  order" was untested; "index files" were not read by any test). The rows
  now say what the tests do, and the tests exist: `testdata/indexes.json`
  is the standard's file (whatwg/encoding main, fetched 2026-12-08) and
  `index_test.go` checks it. The WebKit comparison may have been done once
  but cannot be reproduced from the repo; if its harness is committed the
  row can say so again.

**Checked, no fault found**

- exif: every offset and size check is done in uint64 or against `len(b)`,
  so 386 is safe; IFD chains cannot loop (`seen`), recursion depth is at
  most 3 (IFD0, Exif or GPS, Interop), tags 4096, value 1 MiB; the Orient
  mappings match Pillow's golden order.
- jpegmeta: segment length is at most 65,533 bytes per allocation; only the
  first EXIF, XMP and frame header are kept; ICC chunk count at most 255 so
  at most 16 MB; the precedence of the `<<`, `|` and `-` in the length is
  right. Frame flags (progressive, lossless, arithmetic) are right for all
  SOF numbers.
- textenc: tables regenerated from the standard's indexes.json by `gen.go`
  are byte-identical to `data/*.bin` and `labels.go`. Every pointer of all
  multi-byte indexes decodes and every code point encodes as the standard
  says (Big5 last-pointer set and pointer floor, Shift_JIS pointer
  exclusion, GBK 0x80, E5E5, ISO-2022-JP state changes and the "prepend"
  cases, all 1,237,576 gb18030 four-byte pointers). Each handler was read
  against the standard's step list, including where a byte is prepended
  after an error (ASCII trail bytes, gb18030 three-byte cases, UTF-16
  surrogates, ISO-2022-JP escape and trail states) and the UTF-8 boundaries.
  `golang.org/x/text` v0.44 (scratch module, not in the repo) is NOT a
  usable oracle: it differs from the standard in error replacement (it
  swallows or doubles bytes), in ISO-8859-x C1 mapping and in gb18030
  (U+1E3F, U+9FB4..), where this package follows the standard.
- Fuzz, 60 s each, no failures: exif FuzzParse, jpegmeta FuzzParse,
  textenc FuzzDecode. Added and run 40-60 s: exif FuzzOrient, jpegmeta
  FuzzDecode, textenc FuzzEncode and FuzzLookup.

**Open (not fixed)**

- `jpegmeta.Decode` reads all of r into memory (`io.ReadAll`); documented
  now, callers must bound r. `Parse` through a non-ByteReader wraps r in
  bufio and may read up to 4 KiB past the metadata.
- jpegmeta treats a second SOI (FFD8) mid-stream as a segment with a
  length and accepts a frame header with 0 components; image/jpeg rejects
  these later, so only `Parse` callers see it.
- exif `Tag.Raw` aliases the input buffer (also `Info.EXIF`, `Info.XMP`):
  keeping a tag keeps the whole segment alive, and changing the input
  changes the tag.
- textenc decoders take a global mutex per multi-byte character in
  `getIndex`: correct, but slow under many goroutines.
- Orient copies the image twice (an NRGBA copy of the source, then the
  result); it works for any size the caller already holds.

## Reviewer notes: v0.3.2 (2026-12-08, US Central time)

Reviewed v0.3.1..b2ec235 (c7dede3, 828082d, d397b26, f805248, 52fae4f,
baf8857, bd71465, 852e2b3, 4069c98; PLAN commits checked). go test ./...,
-race and GOARCH=386 on the changed packages, go vet on linux/amd64,
linux/386, linux/arm64, darwin/arm64 and windows/amd64: all pass.

Fixed and pushed:
- app/update (32e7d44): Apply's re-hash opened the staged path before
  checking it, so a FIFO in its place hung Apply and a symlink to
  /dev/zero read forever. It now Lstats first. Reverify tests are
  subtests (a missing symlink privilege no longer skips the other cases).
- doc/pdf (2aad3a9): d397b26 left streams without an object number
  uncharged; inline images from ParseContent then ReadStream decoded
  MaxStreamSize each with no total (50 x 2 MB under a 10 MB budget all
  decoded; v0.3.1 refused 46). Now charged on every read.
- README: cookiejar runs 214 of 218 http-state cases; hyphen/patterns
  only opens nb; the outlinetext row claimed "reads the same" where the
  test compares counts only.

Checked, no change needed: legacy minisign refusal wraps ErrSignature;
fts leaf cache (set operations do not mutate shared results); spell on
the real en_US dictionary gives identical suggestions to v0.3.1 for 31
misspellings of 7 to 28 letters; scorer reference tests pass at bd71465
and main; one Recognizer from 8 goroutines under -race, with deadlines,
gives the sequential readings; 852e2b3 changes no reading (main with the
prefilter off equals bd71465 on 3,584 readings).

Open: font/outlinetext 4069c98 is not result-neutral. Over 8 fonts x 56
lines (the labels A, 1, CR4, L1, 24V, #14, (GFCI) included) x em 3 and 6
x 0/90 degrees x bundled/given templates: text drawn in Liberation Sans
(the Arial stand-in) changes only for a lone "-" or "'" (read as "f" or
"1" before, nothing now); every multi-character line and all seven
labels read identically, sizes included. DejaVu Sans (Bold) and Carlito
lines change size (DejaVu up to 0.5%, Carlito 3.5%) and some readings change (Carlito loses a
bracket; FreeSans "[X1]" improves). Junk from random polygons is about
the same (runs 229/251/931 -> 233/249/927); filled squares beside labels
no longer read as "M". This matches RadTrace's hostile-page DXF diffs.
RadTrace decides whether that is acceptable for v0.3.2; if DXF must stay
byte-identical, revert 4069c98 or make it an option before tagging.
Not checked: the WO-40564 reference drawing, the installed-Arial path.

Needs Josh's Windows run: go test ./app/update/ (os.SameFile on an Lstat
result, rename of the staged file over the target, extract with
symlinks, tree hash of Windows modes; the bundle chmod case is skipped
on Windows). Apply onto a running .exe fails on Windows, as before.

## Reviewer audit for v0.1: reference checks (2026-12-08 7:50 AM CST)

Rule (API.md "Stability"): a package is stable when it was checked
against a reference; incomplete or unchecked ones are experimental.
Every package was mapped to its check from the README "Testing" table
and its tests (reference tools run from tests, RFC vectors, conformance
files, recorded goldens).

Experimental (Status section in the package doc, marked in README):
- image/svg: 1,025 of 1,815 resvg tests; no filters or text.
- script/js/ast: tree only, no parser or engine.
- auth/oauth2, auth/oidc: fake providers only (marked by their owner).
- net/stun, turn, ice, dtls, srtp, rtcp, rtp, mdns: WebRTC building
  blocks parked without SCTP or a peer connection. Six are checked
  (RFC vectors, Pion); rtp and mdns are not. They were missing from
  the README; a section lists them now.
- radui-go: platform/darwin and the macOS side of window (ran on a Mac
  once; later changes only compiled; no VoiceOver).

Stable, checked by the reviewer in this audit: net/ssh, net/sftp
(asyncssh), net/quic, net/http3 (aioquic, with loss), image/qr
(zxing-cpp, python-qrcode), image/sixel (ImageMagick: five images,
pixels equal within 1), text/regex after c70330f and 714058d (60,000
random cases equal to V8), doc/odf (pandoc corpus in its tests, fuzzed,
repeat-count bomb refused), doc/docx and doc/xlsx fixes.

Stable on existing evidence: everything in the README "Testing" table,
and these without a row there, whose tests name their reference:
auth/jose, jwt, webauthn; crypto/*; encoding/cbor; compress/bsdiff;
app/update, app/pack, archive/squashfs (reference tools run from the
tests); doc/pdf, markdown, epub; intl/*; unicode/*; net/cookiejar,
httpcache, doh, dnsmsg, hpack, qpack, altsvc, ntlm, punycode, dataurl;
image/gfx (cairo goldens), colorspace, anim (through apng, gif, webp).
Small utilities with unit tests only, where no outside reference
applies: text/intern, net/bloburl, sys/memfd, media, font/sysfont,
highlight themes and grammars data, hyphen patterns data.
README gap: closed 2026-12-08, "Testing" rows added for these and the
other packages without one (rows say only what the tests check; app/update,
doc/pdf, font/outlinetext, the WebRTC packages, oauth2/oidc, svg,
script/js/ast, sys/win32 and sys/serial are left to their owners or are
experimental).

image/svg after e18c308, verified: the <use> chain now takes 1.7 s (was
47 s), the nested mask file renders (was unbounded), patterns and clip
paths are fine. Still open there: thousands of nested groups with
opacity take a full-size layer each and exhaust memory at 2000x2000
(a 30 KB file); a mask and pattern chain that refer to each other takes
10 s. Sent to the web thread. Not a release blocker while the package
is experimental.

## Reviewer notes: milestone finished (2026-12-08 7:40 AM CST)

Finishes the review paused below; reviewed through ffdc2fd.

- image/gfx move: every exported identifier of radui-go's old gfx is in
  radlib image/gfx and in radui's alias package; nothing breaks.
- API.md: reads well and matches Josh's rules. Added "Stability and
  experimental packages" (both repos): a gap is fine for v0.1, wrong
  behaviour is not; incomplete or unverified packages carry a "# Status
  Experimental: ..." section and a README mark. image/svg is marked
  (1,001 of 1,815 resvg tests; no filters, no text).
- image/qr: 46 of our codes read by zxing-cpp, 48 python-qrcode codes
  read by ours, version-40 capacities match ISO 18004 at the limits.
  API nit: Encoder.Mask is 1 to 8 for patterns 0 to 7 while Code.Mask is
  0 to 7; easy to get wrong.
- text/regex c70330f (optimiser): 60,000 random patterns and subjects
  give the same matches and groups as V8; fuzzed. TypeScript
  highlighting is now 0.5 ms per line (was 3), a 1000 letter word 0.1 s
  (was 1.4 s).
- text/hyphen 25d6cf9: verified, the slow word now takes 6 ms.
- Design tokens (radui): extreme theme file values (1e300, negative)
  neither panic nor hang, but sizes are not clamped.

Still open, owners are on them; the reviewer verifies when they land:
image/svg render-time reference multiplication and <use> cost,
doc/xlsx ReadAll padding, doc/docx runs per paragraph (details below).

To mark experimental before v0.1 unless verified first (candidates):
net/ssh, net/quic, net/http3 (interop tests need servers that are not
in the sandbox), script/js, doc/epub and the ODF reader, anything else
whose README row names no reference.

## Reviewer notes: paused mid-review (2026-12-08 7:05 AM CST)

Josh paused all work. This review (diffs bbae55c..3c41dcc plus doc/docx,
doc/xlsx, text/hyphen) stopped after the mechanical pass.

Done: vet on six targets, tests, 15 s of each of 13 fuzz targets
(docx, xlsx, hyphen, qr, svg, gfx), all clean. Timing probes with
bomb-style input on svg, xlsx, docx, hyphen.

Found, NOT fixed yet (reviewer's on resume, or the owner's):
- image/svg: nested references multiply at render time. Thirty masks
  that each use the previous one twice (a 4 KB file) did not finish
  rasterizing in 4 minutes; Options.MaxNodes does not cover it because
  masks (and probably patterns, clip paths, markers, filters) are
  rendered per reference, not expanded into the tree. Needs a render
  work budget or memoised mask/pattern surfaces. A <use> doubling chain
  40 deep is stopped by MaxNodes but still takes 47 s at the default of
  1,000,000 nodes; the default is too high or building a node is too
  slow.
- doc/xlsx: Sheet.ReadAll pads every row to its last column, so 20 000
  rows with one cell each in column XFD (a file of about 1 MB) return
  327 million cells, several GB. One cell at XFD1048576 gives 1 048 576
  rows. FIXED (doc thread, 2026-12-08): ReadAll stops at
  MaxReadAllCells (16M) with ErrTooLarge; TestReadAllBudget.
- doc/docx: a paragraph of 500 000 runs took 33 s to read and convert
  (quadratic in runs per paragraph; 200 000 paragraphs take 1.2 s).
  FIXED: mergeRuns joined text with +=; now one Builder per stretch.
  TestManyRuns checks 8x the runs costs under 24x the time.
- text/hyphen: a 50 000 character word of hyphens takes 1 s (mildly
  quadratic); low priority, cap word length.
- text/hyphen: a 50 000 character word of hyphens took 1 s. Fixed
  (25d6cf9): 5 ms, TestLongWords.

Not started: image/qr and image/svg beyond fuzzing, the image/gfx move
(7471be8, a88c873) and radui-go's aliases (189e813) for API breaks,
API.md in both repos, design tokens and theme files (radui-go 1fe8216,
26af92f), docs check of the new packages.

## Reviewer notes: step 1 complete (2026-12-08 4:05 AM CST)

Reviewed through bbae55c except doc/docx, doc/xlsx and text/hyphen (not
read): text/spell, text/highlight and grammars, text/fts, doc/pdf writer
and sfnt subsets, archive/squashfs, app/pack AppImage/Flatpak, web/css
with selector, media, property and cascade, image/meta, xmp, iptc. Vet
on six targets, tests, 18 fuzz targets, and timing probes with hostile
input. Docs are complete in all of these (package docs, every export,
Examples).

Fixed by the reviewer:
- text/highlight: every nesting level copied every scope name, so 16 000
  open brackets in a JSON block needed over 7 GB. Tokens keep the
  innermost 128 names (maxScopes).
- text/fts: a fuzzy query word was converted to runes once per indexed
  term (a 100 KB word: 28 s on 20 000 documents).
- gofmt on media/*, desktopentry test, interop/pion.

Open for owners:
- text/highlight speed (highest value), two rounds done 2026-12-08 by
  the app-infra thread (c70330f and the commit after it): text/regex
  makes single-class loops possessive when what follows cannot start
  with that class (as Oniguruma does), skips start positions inside a
  leading loop that already failed (also after zero-width assertions and
  optional characters such as #?), guards alternation branches by their
  first character, reads ASCII class tests from tables, uses lookaheads
  for the first-character prefilter, reuses matcher state and resets
  only the captures an attempt wrote. text/highlight/grammars
  BenchmarkTypeScript: about 1.0 ms to 0.2 ms per line (5x, noisy
  machine); a 1000 letter word 0.72 s to 5 ms. Onig diff (15,105
  patterns) and vscode-textmate diffs unchanged (diff tests now skip
  files that changed since their reference was made). Still about 4x
  slower than vscode-textmate; what is left is the VM's per-instruction
  cost on the huge TypeScript lookaheads. A guard on optional groups
  (opRepCheck) was tried and gave nothing.
- text/spell: FIXED (f805248). Suggest on long non-words took 0.4 to
  5 s with the tiny test dictionary (mapRelated allocated per node and
  was exponential in the MAP letters). Now the MAP search shares one
  buffer and stops after 16,384 nodes, long candidates are charged more
  of the work budget (compound checks quadratically), and each
  sugSuggest call's budget shrinks with the square of the word length
  past 16 bytes. 40 letters: 20 ms, 100 letters: under 1 ms (empty
  result is normal); golden tests unchanged. BenchmarkSuggestLongNonWord
  and TestSuggestLongNonWord. Results for words over 16 bytes can now
  differ from libhunspell when the budget runs out, as they could
  before (its limits are timers).
- text/fts: FIXED (52fae4f). Equal query leaves are evaluated once per
  search (cache keyed by text, field, prefix, fuzz); each occurrence
  still scores separately, as FTS5 does for a repeated phrase.
  BenchmarkSearchRepeated: 500 repeats on 10,000 documents about 0.1 s.
  The remaining cost is scoring each leaf over the matching documents.
- Not checked against a real Hunspell dictionary here (none installed).

## Reviewer notes: step-1 milestone (2026-12-08 2:25 AM CST)

Reviewed through d6bb573: app/update, crypto/minisign, compress/bsdiff,
app/pack (close read), doc/markdown, doc/pdf MaxDecodeTotal, image/avif
limits. Vet on six targets and tests pass; bsdiff, minisign and markdown
fuzzed.

Fixed by the reviewer:
- app/update: the signature covers the manifest but not its URL, so a
  key that signs several programs could have one program's manifest
  served to another. Manifest.Name and Updater.Name bind them (optional).
  Keys sharing a key ID are each tried.
- compress/bsdiff: Patch refuses more than 1024 control entries in a row
  that produce no output (a small bzip2 stream can hold billions).
- doc/markdown: "* * * ... a" on one line was quadratic with a large
  constant (60 KB took 93 s) and a paragraph of reference definitions
  was copied once per definition. Both are in TestPathological.

Checked with no findings: signature before parse, downgrade refusal,
size and SHA-256 on every download and on patch output, archive
extraction, temp files and the swap; minisign parsing and the global
signature; bsdiff bounds and old-position arithmetic; app/pack (build
tool, trusted input, resource paths kept local); Markdown SafeHTML
against about 35 injection vectors; 50 000-deep nesting.

Open for owners:
- app/update: Apply trusts the staged file as Download left it.
  **Fixed 2026-12-08 3:20 PM CST (c7dede3):** Apply re-hashes the staged
  file (a tree hash for a .app) and refuses a changed one with ErrChecksum.
- app/update: legacy (non-prehashed) minisign signatures are accepted.
  **Fixed (828082d):** refused by default; `Updater.AllowLegacySignature`
  opts in.
- doc/pdf: MaxDecodeTotal counts over the Reader's life. **Fixed
  (d397b26):** it bounds one pass: each page and each stream is charged
  the most one read of it decodes, so rereads cost nothing; oversized
  streams are now charged the MaxStreamSize they decoded.
- Not reviewed yet: web/css (4d7d5c1), archive/squashfs, and the backlog
  in the security reviewer's notes below.

## Reviewer notes (round 2, stopped 2026-12-08 00:17 UTC)

Checked on everything up to this commit: build, vet (linux amd64/386/arm64,
darwin, windows, freebsd), full tests, no cgo, no external deps, a short
fuzz run of every fuzz target touched since the last pass, and
input-sized allocations in the round-2 decoders.

Close read done (high effort): net/doh, net/cookiejar, net/httpcache.
Fixed there: a caller's own 304 was stored and then served to plain
requests; truncated DiskStore files were served; a store into a full
cookie jar cost milliseconds (public suffix lookup per cookie, full sort
per store); "Domain=." rejected the cookie; "Max-Age=-" expired it; IPv6
hosts compared case-sensitively; a short framed message panicked the
NetResolver conn. ErrOnlyIfCached is now exported.

Open decisions and known gaps in those three:
- cookiejar: decided 2026-12-08 (coordinator, for Josh): an empty last
  Domain attribute makes the cookie host-only, as RFC 6265bis 5.6.3 and
  Chromium do; optional-domain0042 moved to bisChanges. __Host- now
  follows RFC 6265bis 5.7 step 21 (host-only and an explicit Path=/,
  so "Domain=" with nothing after it is allowed and a missing Path is not).
- httpcache: optional partitioning added 2026-12-08 (WithPartition,
  PartitionKey; unsafe methods invalidate within their own partition).
  A 304 now updates the stored response only when its validators select
  it (RFC 9111 4.3.4; otherwise the full response is fetched). Still no
  keying on credentials, and no per-partition clearing.
- doh (fixed 2026-12-08): http:// URLs are refused unless
  Resolver.AllowHTTP is set; non-ASCII names go out as A-labels (UTS #46
  via net/url DomainToASCII); Query returns a fresh Message each call
  (the cache keeps a private copy of the wire bytes, since parsed
  messages point into their input).

Round 3 check (2026-12-08 02:30 UTC): hostile-input probes of
encoding/{yaml,toml,ini} (deep nesting, alias bombs, merges, 200k keys,
long scalars: all bounded and linear), 40 s fuzz of sqlite, kv, icc,
font/color, yaml and toml (clean), and 1,144 brotli/zstd/xz/bzip2 streams
from the new encoders at every level decoded by the reference decoders
(Python brotli, zstandard, lzma, bz2) with no mismatch. Depth, cycle and
size limits are present in font/color, image/icc and encoding/sqlite.

Batch 5 (2026-12-08 01:20 to 02:00 AM CST, up to 816f218 plus the
reviewer's fixes): build, vet on six targets, full tests, 30 s fuzz of 24
targets in the reviewer's scope. Close read: sys/keyring (DH group,
HKDF, CBC padding, prompt signal origin, Keychain memory handling: no
findings), the cookiejar, httpcache and doh follow-ups (correct).
video/av1 and image/avif were checked for hostile input only (Decode
recovers runtime panics, no goroutines, pixel limits, fuzz), not read
line by line. Fixed: doc/pdf decoded a form or glyph stream again on
every invocation with no total (a 66 KB file decoded 77 GB; a page now
decodes at most Options.MaxStreamSize in all, and Contents joins at most
that much); the xz test failed with xz older than 5.6 (no RISC-V
filter); intl/message had no package doc or examples.

Open from batch 5, for the owning threads:
- doc/pdf: the budget is per page. Reader.Text over a file with many
  small page objects sharing one large stream still costs pages x
  MaxStreamSize; decide on a document-level bound or a decoded-stream
  cache.
- image/avif and video/av1 default to 2^28 pixels (libavif's default):
  a tiny hostile file can make image.Decode allocate gigabytes. Consider
  a lower default for the image.Decode registration.
- Runnable Examples are missing in sys/keyring, video/av1, image/avif,
  image/icc, font/color, encoding/{yaml,toml,ini,sqlite}, storage/kv,
  compress/ppmd, net/{cookiejar,httpcache,doh} and
  intl/{number,collate,list,reltime,plural}. script/js/ast has 54
  exported identifiers without a doc comment.
- video/av1.Frame has no conversion to image.Image (image/avif has its
  own); a method or helper would save every other caller the work.
- Not reviewed by this thread (the second reviewer's scope until it
  parked): net/{stun,turn,ice,dtls,srtp,mdns}, auth/*, encoding/{cbor,
  plist,desktopentry}, app/instance, the sys/* desktop packages.

Still to review:
- Not read line by line: storage/kv (the worker's crash, torn-write and
  model tests exist), image/icc colour accuracy, sevenzip writer and ppmd
  against 7-Zip (not installed in the sandbox), intl/collate,
  intl/message.
- font/shape against hb-shape over the installed fonts, as was done for
  font/sfnt.
- image/webp against a reference decoder (none in the sandbox).
- sys/portal: read for hostile input. archive/zipx and compress/bcj have
  no fuzz target.

## Round 4: real-time media, WebRTC and capture (started 2026-12-07 evening CT)

Owner: the WebRTC thread. The audio/video codec thread provides Opus/VP8;
this thread carries RTP payloads and does not encode media.

Packages, in build order (all pure Go on stdlib crypto):

| Package | What | Status |
|---|---|---|
| net/stun | STUN messages and client (RFC 8489, 5769 vectors) | done (0316377) |
| net/turn | TURN client (RFC 8656): allocations, permissions, channels; UDP/TCP/TLS | done (0316377) |
| net/mdns | mDNS responder/resolver for `.local` ICE candidates | done (bc9ae68) |
| net/ice | ICE agent (RFC 8445), trickle (RFC 8838), mDNS candidates, consent | done (8be70f7) |
| net/dtls | DTLS 1.2 (RFC 6347) client and server, use_srtp (RFC 5764), EMS, exporter | done (2daf2e6), awaiting Fable close read |
| net/srtp | SRTP/SRTCP (RFC 3711, 7714): AES-CM-HMAC-SHA1, AES-GCM | done (13caa36), awaiting Fable close read |
| net/rtp, net/rtcp | RTP/RTCP packets, Opus/VP8/H.264 payloaders, RTX, sample builder, jitter buffer, NACK, TWCC/REMB, GCC-style estimator | done (c5fe27c, c2f41ac) |
| net/sctp | SCTP over DTLS (RFC 8261) for data channels | PARKED mid-write (see pick-up) |
| net/sdp | SDP parse/serialize and JSEP offer/answer (RFC 8866, 8829) | planned |
| net/webrtc | PeerConnection API, data channels (RFC 8831/8832) | planned |
| sys/pipewire, video/capture | PipeWire screencast/camera via the portal (Linux); ScreenCaptureKit/AVFoundation via sys/ffi (macOS) | planned |

**Parked 2026-12-08 ~1:55 AM CT** by the resume plan (WebRTC is last in the
breadth order). Pick-up point:

1. net/sctp draft is not in the repo (it does not build yet). It is saved in
   the project files at `radlib-webrtc-wip/net/sctp/`: `chunk.go` (packet,
   CRC32c, INIT/DATA/SACK codecs, done) and `association.go` (handshake with
   INIT collision and signed cookie, send queue with TSN-at-enqueue, SACK
   gap blocks, RTO/Karn, cwnd/ssthresh, fast retransmit, PR-SCTP abandon +
   FORWARD-TSN, RE-CONFIG outgoing reset incl. deferred "in progress",
   SHUTDOWN). Still to do there: add the missing `rawPkts [][]byte` field,
   write `stream.go` (Stream with push/forward/recvReset/notifyLocked/
   checkLow, ordered and unordered reassembly, Read/Write/ReadSCTP/WriteSCTP,
   SetReliability{Unordered, Policy Reliable|MaxRetransmits|MaxLifetime,
   Limit}, BufferedAmount + low threshold callback, deadlines, Close = stream
   reset both ways), then hermetic tests over a lossy pipe, a Pion `sctp`
   subcommand in internal/interop/pion, fuzz parsePacket, Examples, README.
2. Then data channels (DCEP, RFC 8832) inside net/webrtc, net/sdp, the
   PeerConnection (RFC 7983 demux, tracks over SRTP with NACK/TWCC), and
   headless Chrome interop (google-chrome is in the sandbox).
3. Capture last: sys/pipewire native protocol + portal (sys/dbus passes fds
   since 4752bfe); macOS needs the Mac thread.

Deferrals (by design, not planned): ICE-TCP and `stuns:` ICE servers, DTLS
resumption/renegotiation/CBC suites/DTLS 1.3, SRTP MKI and key derivation
rate, SCTP I-DATA (RFC 8260), multi-homing and restart.
README sections for stun/turn/mdns/ice/dtls/srtp/rtp/rtcp are still owed
(package docs and Examples exist).

Interop references: Pion v4 (test-only peer in a separate module under
testdata, never imported by the library), OpenSSL `s_server -dtls1_2`,
headless Chrome (libwebrtc).

## Round 4: audio and video codecs, containers, audio I/O (started 2026-12-07 22:23 CT)

Owner: the codecs thread. Order: containers, Opus decode then encode,
AAC-LC decode, VP8 then VP9 decode, H.264 decode, audio output/capture.

| Package | What | Status |
|---|---|---|
| media | Track/Packet types, Demuxer/Muxer/Seeker | done |
| media/ogg | Ogg demux/mux (Opus, Vorbis, FLAC, Theora) | done |
| media/matroska | Matroska/WebM demux/mux, live streams, Cues | done |
| media/mp4 | MP4/ISOBMFF demux/mux, progressive and fragmented | done |
| audio/opus | Opus decoder (port of libopus 1.5.2 float, bit-exact target), then encoder | parked mid-port (see below) |
| audio/aac | AAC-LC decoder | planned |
| video/vp8, video/vp9 | VP8 (shares image/webp's intra code) and VP9 decoders | planned |
| video/h264 | H.264 decoder (Constrained Baseline, Main, High 8-bit) | planned |
| audio/device | output/capture: PulseAudio native protocol (also served by PipeWire) on Linux, CoreAudio via sys/ffi on macOS | planned |

Opus reference: libopus 1.5.2 sources from raw.githubusercontent.com
(xiph/opus, tag v1.5.2), built with gcc -O2 -ffp-contract=off, no
intrinsics (float build); harness reads length-prefixed packets and
writes float32. audio/opus/gentables.py copies the static tables.
Every float product feeding an add is wrapped in float32() so no
platform can fuse it into an FMA.

PARKED 2026-12-08 01:55 CT (coordinator order, step 3: media codecs wait
their turn after web platform and document formats). Pick-up point for
audio/opus: the work in progress is NOT committed (it does not build yet);
a copy is in the project files at wip/opus-decoder/. Ported so far:
range coder (dec+enc), tables (gentables.py), MDCT/FFT, CELT energy and
allocation, CELT band shapes/PVQ/cwrs (encode and decode paths), comb
filter, LPC, pitch search, the CELT frame decoder with PLC, the
opus_decoder.c glue (modes, redundancy, transitions, FEC, gain, soft clip)
and packet parsing. Next: port SILK decode (silk/dec_API.c and friends,
plus the resampler) behind the silkDecoder/silkDecControl types decoder.go
expects, test CELT-only streams against the libopus harness (source in
wip/opus-decoder/opusref.c.txt; rebuild libopus 1.5.2 with
-ffp-contract=off), then SILK/hybrid, multistream, docs, Examples, fuzz.

Deferred (not needed by apps or the browser): Vorbis/Theora decoding,
PCM in MP4, Matroska encryption/compression other than header
stripping, MP4 faststart rewriting.

## Round 4: desktop integration (started 2026-12-08)

Owner: the desktop integration thread. Linux goes through D-Bus (session
and system bus) and the XDG desktop portal. macOS goes through sys/objc
over sys/ffi with no callbacks into Go (Collector targets, Poll methods,
clock-jump sleep detection). Windows is far future.

| Package | What | Status |
|---|---|---|
| sys/dbus Client | method calls, signals with owner tracking, properties, exported objects, fd passing (SCM_RIGHTS) | done |
| sys/objc | Objective-C runtime helpers, Collector, NoopBlock | done (Mac-untested) |
| sys/portal | moved onto dbus.Client; GlobalShortcuts, Background, Inhibit, NetworkMonitor, PowerProfileMonitor, OpenURI with fd | done |
| sys/notify | freedesktop, portal, UNUserNotificationCenter/osascript | done |
| sys/tray | StatusNotifierItem + dbusmenu, NSStatusItem | done |
| sys/hotkey | portal GlobalShortcuts, Carbon RegisterEventHotKey | done |
| app/instance | single instance lock + IPC (flock + Unix socket) | done |
| encoding/plist | XML and binary property lists | done |
| encoding/desktopentry | Desktop Entry files, Exec quoting and expansion | done |
| sys/assoc | URL schemes and file types (desktop file, mimeapps.list, shared-mime-info; Launch Services, Apple events) | done |
| sys/autostart | XDG autostart / portal Background, launchd LaunchAgents | done |
| sys/power | battery, power saver, idle/sleep inhibit, sleep/resume events | done |
| sys/netmon | online/metered/connectivity and changes | done |
| sys/idle | user idle time and screen lock | done |
| crypto/{blake2b,scrypt,minisign}, compress/bsdiff | building blocks for app/update, checked against hashlib, OpenSSL, the minisign CLI, bsdiff/bspatch | done |
| app/update | minisign-signed manifest, bsdiff and zstd patches, atomic replace, Restart | done |
| app/pack | .app bundle, universal binaries, .icns | done (bundle run on a Mac: untested) |
| archive/squashfs | SquashFS 4.0 writer (zstd/zlib, no fragments or xattrs) | done |
| app/pack (Linux) | AppImage, Flatpak manifest, desktop entry, AppStream metainfo | done (see below) |
| net/ipp | CUPS/IPP client (test against cupsd + ipptool) | parked |
| sys/serial | serial ports: termios on Linux and macOS, Win32 comm API on Windows (merged from Mentor II Drive Software's feat/serial, reviewed 2026-12-08) | experimental: Linux tested on ptys, Windows on real hardware (RS-232, 4800 7E1; before the reviewer's Close change in 8ee33c1, which is unrun); macOS not yet run. Gaps: non-standard baud rates on Linux (termios2/BOTHER), XON/XOFF, RS-485 mode, USB details in Ports. Reviewer note: parity constants are bare None/Odd/Even while the others carry a type word (LineOn, OneStopBit); consider ParityNone etc. before it leaves experimental |
| sys/hid | hidraw + report descriptors; IOKit HID | parked |
| sys/bluez | Bluetooth LE central via BlueZ (fake BlueZ on a private system bus; needs fd passing, which sys/dbus has) | parked |
| net/dnssd | DNS-SD browse/register over net/mdns (test with avahi or python zeroconf) | parked |

**Parked 2026-12-08 (coordinator's resume plan):** the desktop basics for
the notes app are done (notify, tray, instance, assoc, update, .app
bundle). AppImage/Flatpak were added after (2026-12-08 ~2:30 AM CT).
Not yet verified: running an AppImage built with the real type 2 runtime
(`APPIMAGE_RUNTIME=/path/runtime-x86_64 go test -run AppImageRun
./app/pack`; executing a downloaded runtime was not allowed in the cloud
sandbox), building the Flatpak manifest with flatpak-builder, and a
squashfs reader (archive/squashfs is write-only; fragments would shrink
images with many small files). Pick-up order for the rest: net/ipp, sys/serial, sys/hid, sys/bluez, net/dnssd. Sandbox tools
for them: `apt-get install cups-daemon cups-ipp-utils socat avahi-daemon
avahi-utils`, pip zeroconf and pyserial. Tests that share state with a
dbus.Client handler must guard it (mutex or atomic); run
`CGO_ENABLED=1 go test -race ./sys/... ./app/...` before pushing (gcc is
in the sandbox).

Deferred (on purpose):
- sys/keyring still has its own D-Bus dispatcher; move it onto dbus.Client.
- No X11 hotkey grab fallback; hotkeys need the GlobalShortcuts portal
  (KDE, GNOME 48+) on Linux.
- macOS notification clicks and sleep notifications arrive by polling or
  not at all. sys/ffi.Stub (from the Mac thread) could give real
  delegates later.
- Linux backends are tested against fake services on private
  dbus-daemons, not against a real KDE session or xdg-desktop-portal.

Mac-untested (for the Mac thread): sys/objc, sys/notify (UN and
osascript), sys/tray (NSStatusItem), sys/hotkey (Carbon, HandleEvent),
sys/assoc (Launch Services, Receiver), sys/autostart (launchd), sys/power
(IOKit power sources and assertions), sys/idle (HIDIdleTime,
CGSession), sys/netmon (route socket), app/pack (open the bundle it
builds, check Finder shows the icon and document types), app/update
(.app swap and Restart).
## Round 4: app infrastructure (started 2026-12-08)

Owner: the app-infra thread. Order adjusted for the Markdown notes app:
auth and CBOR first, then the editor pieces the app needs (buffer,
highlighting, spellcheck, hyphenation), then protobuf/gRPC, msgpack, CRDT
and the small utilities.

| Package | What | Status |
|---|---|---|
| auth/jose | JWS/JWE/JWK (RFC 7515-7518, 7638, 7797, 8037, 9278) | done 07bd506 |
| auth/jwt | JWT sign/parse with RFC 8725 checks, nested JWT | done 3bb6cfe |
| auth/oauth2 | Code+PKCE, refresh, client credentials, device grant, loopback, revoke, introspect, RFC 8414 metadata | done 3bb6cfe |
| auth/oidc | Discovery, ID token validation, JWKS cache, UserInfo, end session | done 3bb6cfe |
| encoding/cbor | RFC 8949, deterministic encoding, diagnostic notation | done e0b54e2 |
| crypto/cose | COSE_Key, Sign1 (RFC 9052/9053) | done 03dc774 |
| auth/webauthn | Relying party: registration/login, attestation none/packed/fido-u2f/apple/android-key/tpm | done 03dc774 |
| text/buffer | Piece-table editor buffer, undo/redo groups, line index, marks | done |
| text/highlight | TextMate grammars (Oniguruma patterns via text/regex CompileOniguruma), VS Code themes, incremental Highlighter over text/buffer | done |
| text/highlight/grammars, themes | 16 bundled grammars + 6 themes for the notes app | done |
| text/spell | Hunspell .aff/.dic checking and suggestions (Hunspell 1.7 port, matches libhunspell) | done |
| text/hyphen, text/hyphen/patterns | libhyphen port (LibreOffice hyph_*.dic: 8-bit, compound levels, non-standard breaks) + TeX patterns; 77 bundled hyph-utf8 languages | done |
| encoding/protobuf, net/grpc | Descriptor-driven protobuf runtime, optional Go generator, gRPC over net/http HTTP/2 | planned |
| encoding/msgpack | MessagePack | planned |
| text/crdt | CRDT for collaborative text | planned |
| time/cron, sync/ratelimit, storage/jobqueue, sys/crash | Cron parser+scheduler, rate limiter, kv-backed job queue, crash reports | planned |

PAUSED 2026-12-08 13:05 UTC (Josh: "pause it for now"). Pick-up:
encoding/protobuf is half built and not pushed. The work in progress is
saved in the project files (wip/radlib-protobuf-wip.tar.gz, unpack at
the repo root): wire.go, codec.go (struct tags: num, kind, packed,
oneof=, name=, json=, key=/value=, noutf8; Unknown, Marshaler and
Unmarshaler escape hatches), encode.go, decode.go, all passing
python_test.go (60,000 random and damaged messages against Python's
upb, PROTO_PY + PROTO_PYDIR with all_pb2.py from testdata/all.proto via
grpc_tools.protoc). Started: schema/ (.proto lexer and descriptor model;
parser, resolution, editions features, FileDescriptorProto output vs
protoc 35.1 still to write). Then: Go generator, descriptorpb and wkt
generated from bundled google/protobuf/*.proto, dynamic messages with
JSON, net/grpc over net/http (h2c via http.Protocols). A coordinator
proposal suggests holding protobuf, gRPC, msgpack and CRDT until after
v0.1; check with Josh before resuming them.

Order for the rest (before the pause):
encoding/protobuf + net/grpc, encoding/msgpack, text/crdt, then the small
utilities. text/hyphen leftovers: GPL/LGPL-licensed hyph-utf8 languages
(cs, lv, ro, ...) are not bundled (load the files with hyphen.Open). text/spell leftovers if ever needed: morphological analysis,
stem and generate (Hunspell's analyze/stem), personal dictionary files
with Hunspell's `-p` format, Windows dictionary folders.

Deferred on purpose (not needed by typical apps, or no reference to test against):
DPoP, PAR, token exchange, signed/encrypted UserInfo, FIDO MDS3 metadata,
android-safetynet and ECDAA attestation, Ed448/X448/ES256K (no stdlib curve),
CBOR differential against cbor2 (appendix A and fuzzing cover it).

## Security reviewer notes: round 4 web and auth (2026-12-08 4:05 PM CST, branch sec/round4-web)

Scope was cut by the lead PM mid-review to packages apps use: only the
auth/oauth2 and auth/jwt fixes were finished. Branch sec/round4-web (from
main at fb9ef04; not merged, v0.3.3 is frozen). gofmt, go vet on linux
amd64/386/arm64, darwin/arm64, windows/amd64, go test -race and
GOARCH=386 on auth/...: pass.

Fixed (each with a test that fails before the fix):
- auth/oauth2 (a2a41dc): Transport added the token on every hop of an
  http.Client redirect, so a redirect to another host got it. The token
  now goes only while every hop has the original scheme, host and port
  (chain read from Request.Response); once a chain leaves the origin, a
  hop back stays tokenless. Stricter than net/http, which also allows
  subdomains for a caller-set Authorization. TestTransportRedirectHost,
  TestSameOrigin.
- auth/jwt (ba875af): encoding/json matches claim names
  case-insensitively with Unicode folding, so {"exp": past, "EXP": future}
  verified an expired token, and "Iss", "AUD", "iſs" stood in for
  registered claims in Token.Claims and the caller's struct. Parse and
  ParseUnverified now reject a name that folds to a registered claim
  without being it, and two names that fold together (private claims
  too, such as "scope"/"SCOPE"). Behaviour change: a token holding a
  private claim literally named "EXP" is now refused. TestClaimNameCase.

Read, not fixed (open):
- net/websocket (close-read of server.go, deflate.go, websocket.go; no
  fuzzing, Autobahn not rerun): CloseTimeout's drain loop
  (websocket.go:575-591) calls nextFrameMessage repeatedly without
  reading the data message it returns, so a data message that arrives
  while waiting for the peer's close is parsed as frame headers. When the
  timeout fires, readMu is unlocked while the drain goroutine may still
  touch c.reader/c.br (data race with a later reader); it should shut
  down, wait for the goroutine, then unlock. FuzzRead covers only the
  client side (unmasked frames); a server-side fuzz target (masked,
  newConn client=false, with and without takeover) is missing. Checked
  and fine: decompressed size is counted against MaxMessageSize per Read
  (flate output per Read is bounded, so a bomb stops at about the limit),
  control frame checks, RSV1 rules, UTF-8 across fragments, SameOrigin
  (Origin "null" refused), 101 header injection filtered.
- auth/oidc: Verify decodes idClaims with plain json.Unmarshal
  (oidc.go:351), so the same case-folding shadowing as jwt applies
  ("NONCE", "Aud", "EXP") and duplicate names are not rejected. The
  CheckNonce-is-separate design note still stands (no Verifier.Nonce yet).
- Not started: net/sse, web/html (fuzz not run), websocket fuzzing,
  and the older unread list below (stun, turn, mdns, ice, rtp, rtcp).

## Security reviewer notes: round 4 sys (branch sec/round4-sys, 2026-12-08 4:20 PM CST)

Branch sec/round4-sys from main at fb9ef04, not merged (v0.3.3 is frozen;
the Library Manager decides). Scope: encoding/desktopentry, sys/dbus
(client.go, dbus.go, value.go), app/pack, crypto/blake2b, crypto/scrypt,
crypto/minisign, compress/bsdiff. Close-read and probed with hostile
input; fuzzed 40 to 60 s each, clean after the fixes: desktopentry
FuzzParse and new FuzzExec, dbus FuzzValue and new FuzzRead, bsdiff
FuzzPatch, minisign FuzzParse. minisign 0.11 installed for TestCLI
(passes, encrypted keys both ways).

Fixed, each with a test that fails before:
- desktopentry (3707323): Entry was quadratic (Get per extra key, Group
  per action): 560 KB took 6.5 s. Now linear; repeated action IDs once.
- desktopentry (0d6455d): new QuoteArgs. QuoteExec passes field codes
  through, and app/pack, sys/assoc and sys/autostart used it for literal
  paths and arguments, so "/opt/50%f/app" got the opened file spliced in
  and "%20" in an autostart URL failed to launch. The three now use
  QuoteArgs + " %U". Expand removes an argument made only of deprecated
  codes (it left ""), and its doc warns that a target starting with "-"
  can still be read as an option. Each target is one argument, no shell.
- sys/dbus (d0fd391): string and array lengths of 2^31 and more panicked
  on 32-bit (int overflow before the bounds check), headers included,
  which killed the Client's reader and the process.
- sys/dbus (d23f997): replies were matched on reply serial only, and the
  session bus passes unrequested replies, so any peer could answer a
  pending call, including GetNameOwner (which decides whose signals a
  well-known Match trusts). Replies to unique names must come from that
  name or be a bus error; replies to the bus from the bus. Calls to
  well-known names can't be checked (owner unknown at reply time); Call's
  doc says so.
- sys/dbus (5c825fd): descriptors of messages handed to no one (unknown
  object/method/signature, Peer, Introspect, Properties, late or
  unrequested replies, error replies, unmatched signals) leaked: 140
  calls left 140 fds open.
- sys/dbus (7c8e40e): a 1 MB array of structs nested 32 deep (valid,
  dbus-daemon passes it) decoded to 4 M values, ~170 MB and 0.6 s; 63
  deep 340 MB. Decoders now refuse more than 2 values per byte + 256.
- sys/dbus (9eef629): the dispatch queue was unbounded; past 64 MB of
  waiting messages calls get LimitsExceeded and signals are dropped. New
  ErrNameLimitsExceeded.
- app/pack (2beb134): modes came from the umask; under 077 the AppImage
  tree was 0600/0700 owned by root in SquashFS. Now exactly 0644/0755.
- app/pack (2759b8b, test in 0407737): a runtime whose .upd_info lies
  outside the file panicked AppImage.
- app/pack (0407737): App.ID (used in file names) is now checked as a
  reverse-DNS name ("../../x" wrote outside the AppDir); App.Name also
  refuses '\' (a separator on Windows, where Bundle RemoveAlls it).
- crypto/minisign (6f60154): a secret key whose public half is not its
  seed's is refused (an unencrypted zero-checksum key had no check;
  signing under two public halves leaks the scalar). ParsePrivateKey and
  scrypt.Key docs state the cost limits.

API changes (additions only): desktopentry.QuoteArgs (with Example),
dbus.ErrNameLimitsExceeded. Behaviour changes: pack.App.check refuses
IDs that are not reverse-DNS and Names with '\'; Client.Call ignores
replies from the wrong sender; ParsePrivateKey refuses mismatched keys.

Checked, no change needed: blake2b (RFC 7693 vector, Python hashlib
keyed and unkeyed for 1 to 64-byte digests, uneven writes); scrypt
(RFC 7914 vectors including N=2^20, OpenSSL via hashlib, parameter
limits keep memory under 2 GiB and refuse r·p ≥ 2^30, 32-bit overflow
of the products ruled out); minisign pickParams matches libsodium's,
checksum compare is constant time, hostile ops/mem cap at 1 GiB and
p ≤ 16 (16x minisign's time); ParsePublicKey/ParseSignature length and
prefix checks; bsdiff parseHeader bounds, control entries checked
against newSize, oldPos overflow (probed with ±MaxInt64 offsets on amd64
and 386) cannot index out of range, empty-entry runs capped; Match rule
quoting; NameOwnerChanged only from the bus; app/pack runs nothing
(no shell-outs), Resources keys use filepath.IsLocal, Universal checks
the 4 GiB limit. The sys/dbus test-only races noted below were already
fixed on main (3372469); 30 runs of go test -race ./sys/dbus are clean.

Open:
- bsdiff: Patch costs up to 24 bytes of control stream per output byte,
  so a small patch with a large declared NewSize costs CPU in bzip2;
  callers must cap NewSize (app/update does).
- minisign: a hostile encrypted secret key can still cost 1 GiB and
  about 16x minisign's normal decrypt time; secret keys are trusted input.
- sys/dbus: a Read error (any malformed message) closes the Client; the
  bus validates messages, so only a broken bus or peer-to-peer use hits
  it. fdQueue attributes descriptors by arrival order and trusts the
  bus's UNIX_FDS count. Introspection XML uses %q for local names.
- desktopentry: Parse is bounded per line (1 MiB) but not in lines;
  callers read files whole (sys/assoc). Field codes in quoted arguments
  are expanded (the spec leaves it undefined).
- Not covered here: app/update close read, net/websocket, net/sse,
  web/html and auth/* (another reviewer), and the rest of the list below.

## Security and protocol reviewer notes (parked 2026-12-08 01:55 AM CST)

Reviewed through 875d260. The single remaining reviewer takes these over.

Close-read and fixed (with tests): net/dtls (365c7cc), net/srtp (9596dff),
auth/jose + oidc + oauth2 (e7cafb1), crypto/cose + auth/webauthn (974aeb1),
app/instance + sys/dirs.EnsurePrivate (d39f221), sys/dbus fd passing (875d260).
40 s fuzz runs clean: stun, mdns, ice, rtp, rtcp, cbor, plist, desktopentry.
encoding/cbor hostile-input probes (huge lengths, depth, chunks, big maps) clean.

encoding/plist/binary.go: both suspicions were proven and fixed by the
remaining reviewer (2026-12-08): data and string copies are charged to a
byte budget (20,000 references to one 100 KB blob used to decode to
2 GB), and dates past 292 years from 2001 (NSDate.distantFuture) now
round-trip.

Not reviewed yet: net/stun, turn, mdns, ice, rtp, rtcp beyond fuzzing;
(desktopentry Exec quoting, sys/dbus client.go, blake2b, scrypt,
minisign, bsdiff and app/pack: reviewed on sec/round4-sys, see the
section above); net/websocket server
(Upgrader, context takeover; fuzz not run), net/sse, web/html (fuzz not run);
crypto/blake2b, scrypt, minisign and compress/bsdiff (4e5c4ee); app/update
(landed d4a0dd0, needs a high-effort close read: update.go Check/verify/keys,
install.go fetch/tryPatch/stageFile/stageArchive/Apply, minisign
ParsePrivateKey, bsdiff Patch/parseHeader); app/pack (718e771);
SCTP; the API usability and docs check for all of round 4's security scope.

Test-only data races under `go test -race` (sent to the desktop thread):
sys/dbus client_test.go, sys/hotkey and sys/portal portal_test.go,
sys/keyring keyring_test.go, sys/netmon netmon_test.go.

Design notes for the workers, not fixed:
- auth/jose: PBES2 cost multiplies across recipients in JSON serialization.
- auth/oidc: the nonce check is a separate CheckNonce call that is easy to
  forget; consider a Verifier.Nonce field.
- net/dtls vs net/srtp: duplicate profile types need a conversion; a DTLS
  client must check ConnectionState.SRTPProtectionProfile != 0 itself;
  fragment reassembly can hold about 4.4 MB per connection before auth.
- auth/oauth2: Transport adds the token on cross-host redirects (fixed
  on sec/round4-web, a2a41dc).
- auth/jwt: claim names decode case-insensitively (encoding/json) (fixed
  on sec/round4-web, ba875af; auth/oidc fixed in 39715ea).
- auth/webauthn: fido-u2f does not check the AAGUID is zero.
- internal/interop/pion is a separate test-only module with external deps
  (the main go.mod is clean). Build it to a temp dir and run with RADLIB_PION;
  do not commit its go.mod changes.

## cad packages from RadTrace (2026-12-08, branch feat/cad)

RadTrace's coordinator moved its general code here: `cad/drawing`,
`cad/dxf`, `cad/cleanup` and `font/outlinetext`, all
experimental. Decisions and gaps:

- `drawing.Style`: zero Lineweight means the default weight; `Hairline`
  asks for 0.00 mm. Zero ACI means the index nearest to Color. The ACI
  palette rounds like AutoCAD's table (index 11 is 255,127,127).
- `dxf.Read` handles ASCII DXF only (binary DXF returns ErrUnsupported),
  keeps model space LINE, CIRCLE, ARC, LWPOLYLINE, ELLIPSE, SPLINE, TEXT
  and polyline-loop HATCH, and skips the rest. Limits: entities, vertices,
  line length.
- **cad/dwg: removed 2026-12-08, to be rewritten.** The DWG writer and
  its test reader were written from notes taken while reading LibreDWG's
  GPL source, so they are not clean-room and were taken out of main
  (the files remain in history before this commit; do not restore or
  consult them). To do: cad/dwg — clean-room rewrite from the public ODA
  spec by a session that has never seen LibreDWG; do not consult
  LibreDWG. RadTrace keeps its own writer meanwhile.
- `cleanup`: work bounded by `ArcOptions.MaxArcSegments` (default 128),
  `DefaultMaxUnionEdges` (4000) and 64 ends per point in `Join`.
- `outlinetext` imports `cad/drawing` for its point type. It bundles
  Liberation Sans Regular and Bold (SIL OFL 1.1, `fonts/OFL.txt`,
  approved by Josh). Without the text's font it reads 96% of words on the
  reference drawing (98% with Arial).
- Not yet: AutoCAD opening the output in an automated test, MTEXT,
  blocks and inserts in the reader.

Reviewer notes (2026-12-08 11:55 AM CST, merged to main): vet clean on
linux amd64/386, darwin/arm64 and windows/amd64; FuzzRead and
FuzzRecognize ran clean; `dxf.Read` and `dxf.Write` held up
on bomb-shaped files (huge declared counts, 8 MB lines, 300,000
entities, non-finite numbers). Fixed at merge: `cleanup.MergeCollinear`
was quadratic on NaN or infinite coordinates or tolerance
(TestMergeCollinearNonFinite). Open for the owner:

- `outlinetext.Recognize` costs 10 to 20 ms per polygon on shapes that
  are not glyphs (1,000 small squares in a row: 19 s), linear but with
  `DefaultMaxPolys` at 262,144 one hostile PDF page can hold a core for
  over an hour. Wanted before it leaves experimental: a work budget or a
  context, and a cheap reject of blobs that cannot be text before
  templates are rasterised (time is in place, bitmap.fill and dilate).
  **Fixed 2026-12-08 3:20 PM CST:** `RecognizeContext` (852e2b3) and a
  box-fill prefilter (4069c98): 1,000 squares 27 ms, read as nothing
  (was "M M M ..."); FreeSans/DejaVu readings unchanged.

### Clean-room cad/dwg writer: brief (Library Manager, 2026-12-08 3:20 PM CST)

**Source rule.** The only source is the ODA "Open Design Specification for
.dwg files" PDF that Josh supplies. The writer session must never have seen
LibreDWG (code, docs or notes), RadTrace's DWG notes or code, or any
earlier radlib-go history. It is cloned at depth 1 and must not fetch older
history or clone print2cad. The PDF stays out of git: keep it under the
session's scratchpad, never commit it or quote long passages from it, and
check `git status` before every commit. Every structure, constant, CRC,
bit code and section layout is cited in `cad/dwg/PROVENANCE.md` (spec
section and page). Facts from elsewhere (Autodesk's public DXF reference
for group-code meanings, the Go stdlib) are cited too.

**Scope v1.** Write only, R2000 (AC1015) first: it has no section
compression or encryption. Entities: the set cad/dxf writes (LINE, CIRCLE,
ARC, LWPOLYLINE with bulges, ELLIPSE, SPLINE, TEXT, solid HATCH) in model
space, with the layer, linetype and text style tables they use and the
header variables that need them. Later, in this order: R2004+ (section
compression/encryption), R2007+, then a reader. Not in v1: blocks/inserts,
MTEXT, dimensions, paper space, 3D.

**Interface** (mirrors cad/dxf so apps can switch on a flag):

    package dwg // git.radon.win/radon/radlib-go/cad/dwg
    type Version string
    const R2000 Version = "AC1015"          // more added later
    const DefaultVersion = R2000
    type Options struct {
        Version Version // zero means DefaultVersion
        // more fields only as needed, all zero-value safe
    }
    var ErrUnsupported = errors.New("dwg: unsupported") // wrapped with the entity type or version
    func Write(out io.Writer, d *drawing.Drawing, opt *Options) error
    func WriteFile(path string, d *drawing.Drawing, opt *Options) error
    func ParseVersion(name string) (Version, error) // "R2000"/"AC1015"

Write and WriteFile are safe for concurrent use with different arguments.
An entity it cannot store returns an error wrapping ErrUnsupported; it never
writes a file AutoCAD would have to repair. WriteFile writes to a temp file
and renames it, so a failure never leaves a partial file. The package is
marked Experimental until Josh's Windows check passes.

**Where.** radlib-go `cad/dwg`, on branch `feat/dwg`. Not merged to main
until the reviewer passes it.

**Test plan.**
1. Unit tests for each primitive, against worked examples in the spec where
   it gives them: the bit-stream codes (BS, BL, BD, MC, MS, handles, CRC-8
   and CRC-16 values).
2. A spec-derived test reader in the test files only (internal), written
   from the same spec. It parses the writer's output back to a
   drawing.Drawing for round-trip tests over every entity and table, and
   checks every section CRC and the file-header sentinels.
3. Fuzz: random drawings → Write → test reader → equal (within float
   rules), and no panics.
4. Limits: huge drawings (300k entities), NaN or Inf coordinates rejected
   with an error, long strings.
5. Acceptance (Josh, Windows): the same golden drawings open with no
   recovery prompt in AutoCAD or the free ODA viewer/converter. RadTrace
   runs `-format dwg` on its test PDFs.
6. Usual checks: gofmt, vet on 5 targets, Examples, package doc, README
   Testing row, PROVENANCE complete.

**Reviewer.** A second fresh session under the same source rule (never saw
LibreDWG or the old code). It checks each PROVENANCE citation against the
PDF, re-derives a sample of the bit-level structures, reviews the tests and
API, and runs the checks. Then the Library Manager merges it, RadTrace
tests it, and Josh checks it on Windows before any tag.

**Getting the PDF to the session.** A file uploaded to the RadTrace session
does not reach a new session. Josh uploads the PDF into the DWG writer
session (and again into the reviewer session) once it is started.

**Writer status (DWG writer session, 2026-12-08 4:00 PM CST, branch
feat/dwg).** R2000 writer complete: all v1 entities and tables,
cad/dwg/PROVENANCE.md with every citation, tests (spec examples, a test
reader from the spec, a verifier of every object, fuzz, limits). A
fresh-context reviewer found no field mismatches; its findings are fixed
(layer on bit follows the R2000 text, WriteFile mode, name collisions
after escaping, whole-turn arcs, more calibration variants). Waiting on
Josh's Windows check: `DWG_CALIBRATE=dir go test ./cad/dwg -run
Calibration` writes ten files and CALIBRATION.txt. The lineweight codes
and the other "Open items" in PROVENANCE.md are filled in from his
report; HATCH is cut (`fileLayout.noHatch`) if its class record is
rejected. Pick-up: read PROVENANCE.md "Open items" and
cad/dwg/calibration_test.go.

## Security reviewer notes: websocket and oidc (2026-12-08, branch fix/websocket-oidc)

Round 4 web and auth, two findings fixed (the main-based branch; the
fuller round 4 notes are on sec/round4-web, not merged).
- net/websocket CloseTimeout: the wait for the peer's close frame did not
  read the body of a data message that arrived while closing, so the body
  was parsed as frame headers; it now discards the payload. On timeout it
  now shuts the connection down and waits for the reading goroutine before
  releasing readMu (it used to unlock while the goroutine still read, a
  race with the next reader). Review follow-up: Close after a partial
  NextReader read now first discards the rest of that message (helper
  finishReaderLocked, shared with NextReader); the join after a timeout is
  bounded (250 ms) and the drain goroutine releases readMu itself, so a
  Close that does not interrupt Read, or a blocked ping handler, cannot
  hang CloseTimeout (documented on it). TestCloseWithDataMessageInFlight,
  TestCloseWithPartiallyReadMessage, TestCloseTimeoutSilentPeer (counts
  reads in flight; fails without the join), TestCloseTimeoutUninterruptibleRead.
- auth/oidc Verify: claims were decoded with plain json.Unmarshal, so
  "NONCE", "EXP" and the like shadowed the registered claims and duplicate
  names passed. Verify now rejects duplicates, names that differ only in
  case from each other, and names that differ only in case from a claim it
  reads (the rule of auth/jwt ba875af). The helper is a small private
  copy in oidc (jwt's is unexported; sharing it would need a new package
  and jwt's fix is not on main yet): fold them into one internal package
  when sec/round4-web merges. TestVerifyRejectsAmbiguousClaimNames (also
  U+017F folds of sub and iss, and a U+212A pair; no known claim contains k).

## Reviewer notes: cad/dxf, cad/drawing, cad/cleanup (2026-12-08 5:50 PM CST, branch au/cad-dxf)

Scope: DXF only (writer, reader), geometry in cad/cleanup and cad/drawing.
RadTrace uses `dxf.ParseVersion`, `dxf.WriteFile`, `dxf.Options`,
`cleanup.{ArcsFromSegments,BezierToArc,MergeCollinear,MergeArcs,Join,
PurgeCollinear,UnionRings}` and the `drawing` model. Checked with ezdxf 1.4.5
(`DXF_EZDXF=<python>` runs the audit tests) and a structural validator in
the tests (pairs, section and table order, unique handles below
`$HANDSEED`, owners resolve, legal names, every named layer, linetype and
style defined).

Findings fixed (writer):
- `Options.Version: "R2013"` was written as `$ACADVER R2013`; `ParseVersion`'s result was discarded.
- `$HANDSEED` was the constant FFFFFF; it now follows the handle count.
- Floats over 18 characters were cut to 10 decimals (1e-20 became 0, 1e300 ran to 300 digits); huge or reversed extents gave a `+Inf` view height.
- Names with `< > / \ " : ; ? * | = `` ` ``, empty, over 255 bytes or duplicate (case-insensitive); entities naming layers, linetypes or styles with no table entry. Names are cleaned, layers added, unknown linetype and style fall back to ByLayer and Standard.
- Strings: over 2049 bytes, TEXT over 255 characters, invalid UTF-8, non-BMP characters in pre-R2007 files (now surrogate-pair escapes; Read joins them).
- NaN/Inf in a linetype pattern was written as `+Inf.0` (now ErrInvalid); non-standard lineweights (ezdxf: invalid lineweight) become the nearest standard one.
- Entities with no valid form are left out (empty or one-vertex polylines, hatches with no loop, radius <= 0, zero-sweep arcs, zero-axis or zero-ratio ellipses, splines whose knots do not fit, text without height or characters). A 360 degree ARC becomes a CIRCLE; ellipse ratio > 1 swaps axes.
- TEXT with only a vertical alignment had no alignment point; `Write(nil drawing)` panicked; `WriteFile` truncated an existing file before validating (now validated first, partial files removed).

Findings fixed (reader): LAYER/LTYPE/STYLE records were O(N^2) (60k layers: 8 s) and unbounded; now deduplicated through a map and counted against MaxVertices. A kept record is limited to four groups per allowed vertex; skipped records are not kept. FuzzRead (40 s) clean.

Findings fixed (cleanup): MergeArcs with tol 0/NaN merged unrelated arcs; UnionRings with eps <= 0/NaN returned no loops with ok true; MergeCollinear missed pairs across a direction bucket edge and across the π wrap; circle and ellipse fits used absolute epsilons (lost arcs at 1e-6 scale and 1e7 offset); unused `normAngle` could loop forever.

Complexity at 100k segments (4-core shared box): MergeCollinear 0.3 s, MergeArcs 0.1 s, ArcsFromSegments 0.07 s, Join 0.4 s, PurgeCollinear 0.4 s, FitCircle 1 ms, UnionRings (1000 cells) 30 ms. No quadratic pass found under realistic input; MergeCollinear can degrade only when many lines share one bucket and offset window but have distinct directions more than tol/length apart (needs coordinates around 1e7 and tol 1e-4).

Open items:
- `Style.LineWidth` ("constant width for polylines") is not written: group 43 is always 0. Writing it would change the look of RadTrace output (it sets raw stroke widths), so it is left for a decision.
- MergeArcs quantises centre and radius to tol, so arcs straddling a cell edge are not merged (same class as the MergeCollinear bucket edge, not fixed).
- BulgeArc has no guard for equal points (documented precondition).
- Not opened in AutoCAD; only ezdxf and the Go reader.
- Behaviour an app may notice: invalid entities are now omitted rather than written; `UnionRings` returns ok false for eps <= 0; names are rewritten; ARC 360 becomes CIRCLE.

## Reviewer notes: net/httpcache Cache-Status append (2026-12-08, 9:35 PM CST, branch be/fix-httpcache-status)

- httpcache now appends its `radlib` member to the end of `Cache-Status` (RFC 9211) instead of replacing the origin's or upstream caches' members. Stored entries keep the upstream field; the cache's own member is never stored, so each served response has exactly one, last.
- A 304's `Cache-Status` replaces the stored one (RFC 9111 §3.2). Upstream values with an unclosed quote are dropped (they would swallow our member).
- Add-only API: `CutCacheStatus(h, name)` (removes the last member by name; for web/fetch §14) and `CacheStatusMember(h, name)` (read-only).
- Independent review: approve with changes; all 7 findings fixed (strict name match, single join, stronger fuzz oracle plus two-line fuzzer, exact-value table test for SWR/SIE/bypass/revalidation, accessor, doc moves, "replace" wording).
- Apps notice: `Cache-Status` now shows upstream members first; exact-match checks on `"radlib; hit"` break.
- Open: web/fetch should call `CutCacheStatus`.

## Reviewer notes: net/http3 :path and TLS state (2026-12-08, 9:35 PM CST, branch be/fix-http3-path)

- `:path` is built like Go's HTTP/2 transport: scheme and authority stripped from Opaque and absolute forms, real `//a/b` paths kept. Invalid paths (empty, not starting with `/`, `*` outside OPTIONS, CTL, SP, DEL) are rejected before sending. A raw space in `RawQuery` is now an error (HTTP/2 sends it).
- `Transport` sets `http.Response.TLS`; new `ClientConn.ConnectionState()`. Extended CONNECT (`:protocol`) returns a clear "not supported" error.
- Independent review: approve; end to end against aioquic (internal/interop h3srv.py) passed: `//a/b`, Opaque strip, query bytes, `resp.TLS` with h3 and TLS 1.3. Five follow-ups (docs, stronger and differential fuzzers, extended CONNECT error, `x:443` parity test) done.
- Open: web/fetch DESIGN and fetch.go text saying http3 leaves `resp.TLS` nil is out of date; `RemoteAddr` and reuse are still not exposed for `ConnInfo`.

## Reviewer notes: sys/win32 Proc.Call pointer escape (2026-12-08, 9:30 PM CST, branch fix/win32-call-escape)

Follow-up to the au/sys-ffi-objc audit, which marked ffi.Call //go:uintptrescapes. The same bug was in sys/win32 and sys/serial. Windows-only code: checked here by cross-compiled vet (windows amd64, 386, arm64), `go test -c` and `-gcflags=-m`; the new tests need a Windows run.

Findings and fixes:
- High: `win32.Proc.Call` (dll_windows.go:125) and `hresultCall` (imm_dwm_windows.go:100) were not marked //go:uintptrescapes, so `uintptr(unsafe.Pointer(&x))` in a call left x on the goroutine stack across Find and the variadic call; a stack growth there leaves Windows writing to the old stack. Sixteen locals were affected: GetClientRect, GetWindowRect, GetCursorPos, TrackMouseEventFor, ScreenToClient, ClientToScreen, GetMonitorInfo, GetWindowPlacement (user32), BrowseForFolder, CreateDIBSection, DwmSetWindowAttribute, DwmGetColorizationColor, RegDWORD, RegString. The compiler honours the directive on this method (as on syscall.LazyProc.Call): `-m` now shows all of them moved to the heap. MsgWaitForMultipleObjectsEx converted its handle pointer before the call; it now converts in the argument list. Test: TestCallPointerSurvivesStackGrowth (dll_windows_test.go).
- High: the sys/serial `call` helper (serial_windows.go:117) wraps LazyProc.Call without the mark, so the DCB (configure), COMMTIMEOUTS (setTimeout) and modem status word (status) stayed on the stack. Marked; `-m` shows them moved. Test: sys/serial TestCallPointerSurvivesStackGrowth (call_windows_test.go).
- Checked, fine: OVERLAPPED structures are fields of sysPort, inside the heap-allocated *Port, and Close waits for in-flight operations before closing handles. ports_windows.go calls LazyProc.Call directly (marked by the stdlib). sys/assoc uses only ShellExecute. au/sys-ffi-objc's sys/dirs calls syscall.SyscallN directly, which is safe.

Both fixes use exactly the text of f5aa6ae and the call() hunk of 21b911f on rv/mentorsoft-sys, so `git merge-tree` against that branch is clean and the merged tree vets and tests.

Open items:
- Still open on main, fixed only on rv/mentorsoft-sys (21b911f, 056ca21): the Read and Write buffers given to overlapped ReadFile/WriteFile do not escape, so a caller's stack buffer can move while the driver uses it. Left out here because the fix touches the lines that branch reworks.
- radui-go's Windows backend calls win32.Proc.Call; it gets the fix with a radlib release that has it.
- Windows run: `go test -count=1 -run TestCallPointerSurvivesStackGrowth ./sys/win32 ./sys/serial` (amd64 and `GOARCH=386`).
- No behaviour change an app would notice, apart from a few more small heap allocations per call.

## Reviewer notes: web/origin (2026-12-09, 5:55 AM CST, branch be/web-origin)

- Implements the approved web/origin sketch (95265f8): tuple and opaque origins, sites, storage keys, Relate/RelateChain, Resolver with BlobStore, FromHeader, MarshalBinary/UnmarshalBinary for IPC. Depends on net/url and net/psl only.
- Tests: all 427 WPT urltestdata cases with an origin field, PSL cases (wildcards, exceptions, private section, IDN, IPs, trailing dots, public-suffix hosts), IPC round trips, three fuzzers.
- Independent review: rework (doc gate) then approve after fixes; 8 findings fixed (package doc as the canonical origin page, godoc gaps, oversized precursor dropped so every origin marshals, IPC trust direction documented, empty-label hosts, empty-host schemeless site, about:srcdoc reason, fuzz seeds). Remaining nits: rewrap one ForSandbox comment line; MarshalBinary doc says "browser to renderer" only; quick start duplicated in doc and Example.

## Reviewer notes: compress/zstd reader window option (2026-12-09, 5:55 AM CST, branch be/fix-zstd-window)

- Add-only: ReaderOptions{MaxWindow, Dicts}, NewReaderOptions, DecodeOptions, NewSeekableReaderOptions, DefaultMaxWindow, MinMaxWindow, HTTPMaxWindow (8 MiB, RFC 9659), ErrWindowTooLarge (existing error strings unchanged, now match it). Oversized windows refused from the frame header before allocation, Single_Segment frames included.
- Independent review: approve with changes; cross-checked against libzstd 1.6.0 (python zstandard, max_window_size 8 MiB): accept/refuse identical on every frame, limit inclusive. All 9 findings fixed (package doc and godoc for the gate, error values, internal newReader instead of type assertions, second-frame test, faster fuzzer).
- Needed by net/httpencoding (sketch approved) and web/fetch.

## Reviewer notes: net/httpcache docs gate and DiskStore fixes (2026-12-09, 6:05 AM CST, branch be/docs-httpcache)

- Docs-gate pass for the whole package (package doc with when to use and quick start; RoundTrip, Store, DiskStore, MemoryStore, Meta, Transport fields), cherry-picked e06e7ee plus follow-ups.
- Code fixes: an empty DiskStore.Dir (the current directory) now enforces MaxBytes; the scan and eviction see only the store's own files (two-hex directories in either case, 64-hex entry names, .tmp-* leftovers), so other files in Dir are never counted or deleted.
- Independent docs and code review: passes after the fixes; the tests fail against the old walk.
- Open: the zero DiskStore writes into the current directory (pre-existing, now documented); symlinked entry subdirectories are written through but not counted (documented).

## Reviewer notes: sys/ffi, sys/objc, sys/assoc, sys/dirs, sys/memfd (2026-12-08, 9:10 PM CST, branch au/sys-ffi-objc)

No Mac or Windows was available: every darwin and Windows item below
was checked by cross-compiling, `go vet`, `-gcflags=-m` and
disassembly only, and **needs a Mac (or Windows) run**.

Findings and fixes (one commit each, each with a test):

- **High, sys/ffi Frame.Ptr** (ffi_darwin.go): the pointee could stay on
  the goroutine stack (escape analysis saw only a uintptr), and a stack
  copy between Ptr and the C call left C writing to freed stack. Hit
  objc/radui SendRect on amd64 and radui's UCKeyTranslate buffers. Ptr
  now forces the escape and the frame keeps the pointer alive.
- **High, sys/ffi Call**: same for `ffi.Call(fn, uintptr(unsafe.Pointer(&x)))`
  (radui cfNumber32, keyring). Now `//go:uintptrescapes`. `-m` confirms
  radui's `buf`, `n` and objc's `r` move to the heap.
- **High, sys/ffi arm64 stub**: `MOVD sym(SB), Rn` assembles through R27,
  so every Retain/Copy reply (radui IME insertText:, drag and drop)
  returned to AppKit with x27 clobbered. New asm_test.go assembles the
  arm64 files on any host and fails on R27.
- **High, sys/objc PoolPush/PoolPop**: pools are per thread but the
  goroutine could change threads in between (idle, notify, power, tray,
  assoc all do this off the main thread). PoolPush now locks the OS
  thread until PoolPop.
- **Medium, sys/objc String**: invalid UTF-8 gave a nil NSString (AppKit
  then raises and the process aborts). Now U+FFFD.
- **Medium, sys/dirs Windows User folders**: Default now uses
  SHGetKnownFolderPath (OneDrive and policy redirection).
- **Medium, sys/assoc Register**: unvalidated scheme/MIME/ID let
  newlines inject mimeapps.list keys and groups (and then break every
  later Register) and "/" in the ID write outside applications/.
- **Low-medium, sys/assoc Open**: a target starting with "-" became an
  xdg-open / open(1) option; now "./"-prefixed.
- **Low-medium, sys/memfd Create**: MFD_NOEXEC_SEAL where supported
  (vm.memfd_noexec=2 refuses memfd without it on 6.3-6.5); unlinked
  O_EXCL 0600 file fallback on ENOSYS/EPERM (kernels before 3.17,
  seccomp).
- **Low, sys/dirs**: a relative HOME made every path relative to the
  working directory; now treated as no home. Windows TempRuntimeDir was
  \tmp at the drive root; now the per-user temp folder.
- **Low, sys/ffi/objc names with NUL**: Open/Sym error, Class 0, Sel
  panics (C saw a truncated name).
- **Low, sys/assoc portal**: file: URLs were not decoded and relative
  paths went to OpenURI.
- Docs: objc main-thread rule, struct arguments straddling registers;
  ffi narrow results need masking, arm64 x8 struct returns unsupported.

Checked and fine: trampoline stack alignment and callee-saved registers
(both arches), AL=8 for variadics, stack-argument order, CGRect/NSRange/
NSPoint returns, amd64 stub stret path, stub tables (static, unmoved),
NoopBlock (global block kept alive by a package var), CString
termination, XDG empty/relative variables, user-dirs.dirs parsing,
.desktop Exec quoting (QuoteArgs/Escape), memfd syscall numbers.

Mac checks to run: `go test ./sys/ffi ./sys/objc ./sys/assoc` on arm64
and on amd64 (Rosetta), especially TestLivePtrSurvivesStackGrowth,
TestLiveCallPointerSurvivesStackGrowth, TestStringInvalidUTF8,
TestNamesWithNUL, TestPoolStaysOnItsThread and TestStubAsMethod; in
lldb, break on the stub with a Retain reply, set x27 to a marker, and
check it on return; radui IME typing and a file drag on arm64;
`assoc.Open("-aCalculator")` must not launch Calculator. Windows:
`go test ./sys/dirs` (TestKnownFolderLive) with a redirected Documents.

Open items:
- **sys/win32 Proc.Call lacks `//go:uintptrescapes`** (dll_windows.go:117):
  same stale-stack-pointer bug as ffi.Call, for every Windows caller
  passing `uintptr(unsafe.Pointer(&local))`. Outside this audit; needs
  its owner.
- radui-go platform/darwin has its own copies of String (invalid UTF-8)
  and PoolPush/PoolPop (no thread lock); its Ptr/Call uses are fixed by
  this branch.
- AddArgs splits a Point/Rect/Range across the last register and the
  stack where C would pass it whole on the stack (rare; documented).
- StubCalls can tear a record when AppKit calls a stub method on another
  thread while the main thread drains (documented single-thread use).
- dlerror after a failed dlopen may run on another thread (message only).

Review follow-up (2026-12-08, 9:35 PM CST, branch au/sys-ffi-objc-2, rebased on main):
- The stubs also clobbered x27 (arm64) and R15 (amd64) when built with
  -dynlink (-buildmode=plugin): the assembler reaches globals through the
  GOT with those registers. The stubs now save and restore them; the asm
  test assembles both ways and checks every callee-saved register
  (x18-x28, d8-d15; rbx, rbp, r12-r15).
- The stack-growth tests grow the stack inside Frame.Call through a
  test hook, and fail if the stack did not move. The pool test captures
  the pool's thread so an unlocked goroutine must wake elsewhere; it can
  still miss without the fix if the capture fails in time (commented).
- RespondsTo returns false for a selector name with NUL instead of
  panicking.
- **Upgrade note:** on Windows the runtime fallback (dirs.TempRuntimeDir,
  app/instance's default Dir) moved from \tmp\runtime-<uid> to %TMP%.
  Builds from before and after use different directories, so during an
  upgrade they would not find each other's instance (moot until
  app/instance supports Windows; documented in both packages).
- radui's own String/PoolPush/PoolPop copies are being fixed on radui
  fix/objc-copies.

## Reviewer notes: encoding and app packages (2026-12-08 9:35 PM CST, branch au/encoding-app)

Scope: encoding/plist, encoding/toml, encoding/desktopentry, app/instance,
app/pack, hash/xxhash. Branch au/encoding-app from origin/main at cc3f9ec.
Earlier notes already covered desktopentry Exec quoting (sec/round4-sys),
app/pack's close read (modes, ID check, runtime .upd_info), the plist
binary byte budget and far dates, and app/instance's lock and socket
(d39f221); those were skipped. Fuzzed one at a time: plist 45 s and 41 s
(first run found the date bug below), toml 40 s, desktopentry FuzzParse 36 s
and FuzzExec 26 s, new app/pack FuzzRuntimeBytes 36 s and new xxhash
FuzzStreaming 26 s; all clean after the fixes.

Fixed, each with a test that fails before:
- plist: Marshal of a value that contains itself (map, slice or pointer
  cycle) overflowed the stack, a fatal error no recover catches. Now an
  error; nesting is capped at maxDepth like the decoders.
- plist: XML integers were parsed with strconv base 0, so
  "<integer>010</integer>" was 8 and "1_000", "0b11", "0o7" were accepted.
  Now decimal, or 0x hex as CoreFoundation reads it.
- plist: a binary date in the year 15169 decoded, then Marshal(XML) wrote a
  five-digit year its own reader rejects. XML now refuses years outside
  0000-9999 with an error (binary keeps its range). FuzzUnmarshal skips that
  one error.
- plist: on 386 and arm the decoder's object and byte budgets (64*len,
  16*len) overflowed for inputs over 32 MB, so a valid 40 MB list failed
  with "too many objects".
- desktopentry: Entry.File was quadratic: Group.Set per extra key, AddGroup
  per action and an insertion sort. 100,000 extra keys took 54 s, 50,000
  actions 7 s (a parsed file reaches it through Entry then File).
- app/instance: a local peer that connected and sent nothing held Close,
  and with it the lock, for 30 s (the connection deadline).
- app/instance: readFrame allocated the announced size (up to 16 MiB)
  before any data arrived: 20 idle connections cost 320 MiB. Now read as
  the data comes.

Checked, no change needed: toml (vendored toml-test 1.0.0 and 1.1.0 suites
and tomllib differential pass; probes of integer limits, leading zeros,
underscores, dates, control characters, table redefinition, CRLF, BOM;
Marshal of a cyclic value stops at the depth limit with an error); xxhash
(XXH32/XXH64 219 reference vectors, XXH3 and XXH128 832 vectors for sizes
0 to 1 MB and three seeds, streaming in uneven pieces, 386); plist binary
offset table, trailer, cycle and refcount-expansion limits; two instances
starting at once (30 rounds of 8 under -race: exactly one wins, the rest
reach it); stale sockets and lock files; app/pack path handling (App.ID
checked, Resources keys local, nothing shelled out, modes fixed).

Review round (same branch): plist XML integers now accept white space
after the sign and +18446744073709551615 (CFPropertyList); a MarshalPlist
that returns a fresh pointer each call is stopped by a Marshaler depth
count (it overflowed the stack past the cycle check); the Entry.File tests
compare n and 4n timings (best of two) instead of a fixed bound, and fail
on the old code (ratios 18 and 36 against about 4).

Open:
- plist: binary null (0x00), fill, URL, UUID and set (0xC0) markers are
  refused; CoreFoundation writes them rarely. Unmarshal cannot fill Go
  arrays though Marshal writes them.
- toml: Parse and Unmarshal default to TOML 1.1, which accepts documents a
  1.0 parser rejects (SetVersion(V1_0) for strict 1.0). A cyclic Marshal
  value takes 2.4 s and returns a 4 KB error (the key path is rebuilt at
  every level).
- desktopentry: Expand returns ErrExec for %F, %U or %i inside a larger
  argument ("--url=%U"); glib expands them. Group, key and action names are
  not checked for newlines or brackets when set from Go.
- app/instance: the socket is chmod 0600 after Listen, so in a directory
  that is not private (Options.Dir, documented) there is a short window.
  The reply write shares the 30 s connection deadline, so a reply made
  after 30 s (the doc says 25 s) is dropped rather than sent empty. Peers
  are not checked with SO_PEERCRED; the private directory is the control.
  A message the sender gave up on is still delivered to the program.
- app/pack: Universal writes with os.WriteFile(0o755) (umask applies);
  ICNS sizes are uint32 without an overflow check; on 386 Universal's
  make([]byte, off) would panic for slices totalling over 2 GiB.
- desktopentry TestEntryLinear (1 s limit) failed once under -race at load
  30; it passes alone.

## Reviewer notes: fix NearestLineweight (2026-12-09, 5:42 AM CST, branch fix/p2c-nearest-lineweight)

- Bug: `drawing.NearestLineweight` returned 5 (0.05 mm, the thinnest weight) for huge widths (from about 2e16 mm the float distances tie or lose precision, and +Inf) instead of 211. Fixed in 55d065a; widths of 2.11 mm or more now give 211, NaN, -Inf and negative widths give 5.
- Tie rule (review follow-up): a width exactly halfway between two standard weights rounds up, to the thicker weight. Before, the strict `<` kept the thinner weight, but float error in `mm*100` made some ties round up (0.07 gave 9, 0.14 gave 15) and others down (0.11 gave 9, 1.13 gave 106). The width is now rounded to 1e-6 hundredths and compared with the midpoints. AutoCAD's own rounding could not be verified here (no AutoCAD); half up is the chosen rule and is documented in the godoc. The cad/dxf writer now writes `Style.Lineweight` 11 as 13 (was 9); 7 stays 9.
- Test: TestNearestLineweight covers the listed midpoint cases, every standard weight and every standard-pair midpoint, 2e16/1e300/+Inf, NaN/-Inf/negative; the cases fail without the fix.
- RadTrace impact: internal/convert/convert.go:586 passes a width in mm taken from the PDF, so a huge line width became the thinnest weight, and widths at a midpoint rounded inconsistently. RadTrace pins radlib-go v0.3.1 and needs the version bump to get this.
- Open (follow-up, new API, not added): a `LineweightDefault` (-3) constant; RadTrace writes the literal -3.

## Reviewer notes: doc/pdf audit (2026-12-08 9:10 PM CST, branch au/doc-pdf)

Weighted toward what RadTrace calls: `OpenFile` (with a password), `Page`, `Contents`, `Resolve`, `ReadStream`, `TextString`, annotations. It does not use the writer, the interpreter or fonts; those were audited for the library's sake.

Findings and fixes (one commit each, each with a test in `doc/pdf/audit_test.go`):

- Stack overflow (fatal, not recoverable): `lexer.token` recursed once per stray `)` or `>`. A flate-compressed run of 24 MB of `)` killed the process. Now a loop.
- Panic in `Open`: encryption `/Length 256` (or V 5 with R below 5) sliced a 16-byte MD5 sum to 32. Key length is clamped to 16 when R < 5.
- Predictor row length `Columns*Colors*BitsPerComponent` overflowed `int` on 386 (divide by zero, negative make) and on 64-bit sized 1 GB buffers and produced 1 GB of output from 9 bytes, past MaxStreamSize. Now 64-bit arithmetic, cut to the data length.
- Quadratic work in `Open`: `findEndstream` searched to EOF for every stream with a wrong /Length and no marker, and the repair scan searched the chunk for "trailer" after every "obj". A 2 MB file took 89 s. Both now remember their last result.
- Object streams parsed every entry on load: 20000 entries naming one array took 10 s and 2.3 GB from a 1 KB file. Members now parse on demand, share parsed objects by offset, charge parsed bytes to MaxDecodeTotal, and held decoded streams are capped at 256 MB.
- CMap: 400k 256-code bfranges took 111 s and 6 GB; the bare-code fallback scanned the whole map per missed code. Entries capped at 1M, long ranges at 2048.
- CID width tables (/W, /W2) filled a map entry per CID without bound; now 16-bit CIDs only.
- Interpreter: `/ICCBased` colour space array of length 1 indexed out of range (panic); one path could hold unlimited segments (20M `m` operators used 5.4 GB), now 2M per path.

Checked, no change needed: Prev loops (seen set, 4096 cap), self-referencing /Length, resolve depth (32), reference cycles (resolving set), form recursion (ref set, depth 32, budget), q depth (1024), LZW/RunLength/ASCII85/Hex caps, Flate caps, AES padding and RC4, writer number and string escaping (NaN and Inf clamp).

Fuzzing (45 s each, loaded machine): FuzzFilter and FuzzObject (new), FuzzOpen, FuzzContent, FuzzCMap: no crashes. FuzzOpen made only about 26 execs in its window, so it was not a useful run on this machine.

Open items:
- `save()` ignores `q` past depth 1024 without pushing, so the matching `Q` pops an earlier frame. Harmless for real files; a counter would fix it.
- Object-stream entries at different offsets can each cover most of a large stream; parsing is only bounded by the MaxDecodeTotal charge (16 GB default).
- CCITTFaxDecode and font programs are stubs (`ccitt.go`, `fontprog.go`); scanned CCITT pages cannot be decoded here. The `filter.go` comment mentions Page.Images and Reader.Image, which do not exist.
- Direct-dictionary fonts are reloaded on every `Tf`.
- Behaviour an app would notice: only a predictor with a row longer than all its data (output is now data-sized, not padded), CMaps and width tables beyond the new limits, and `Open` on files with a bogus key length now works instead of panicking.

Independent review (merge after fixes), five findings fixed 2026-12-09 on the rebased branch, regression tests in `doc/pdf/audit_test.go` (the reviewer's proofs of concept among them):
- High: past 256 MB of held object streams all were dropped with their parsed members, and the re-decode was not charged (same pass key). Two 140 MB streams resolved alternately: 80 lookups 15.6 s, now 2.4 s (two decodes). Eviction now drops the oldest stream's data only, keeping header, index and parsed members; a reload is charged in full every time (TestObjStmThrash, TestObjStmEvictionCharged).
- Medium: the end-marker hint kept one range, so reverse-order resolution re-read the file per stream (12,000 streams in 622 KB: 3.7 s, 5.2 GB read). Now the first marker at or after each 4 KB block is remembered once read, so any order costs one pass plus a block per search (0.18 s, 212 MB of which ~196 MB is the lexer's 16 KB read per object) (TestEndstreamReverse, TestEndMarkerMemo).
- Medium: array-form bfranges counted against the 2048-range cap and lost text; they are now expanded into the map (bounded by their own bytes and the 1M entry cap). Only long base-form ranges are capped (TestCMapArrayRanges).
- Medium: /W and /W2 iteration was unbounded (`0 65535 500` x 2000: 2.0 s). Each table now stops after 8 x 65536 CID writes (15 ms). Tables that set a CID more than eight times over lose the later entries (TestCIDWidthWork).
- Low: past MaxDecodeTotal, members of already-decoded object streams resolved to nil and that nil was cached. Budget refusals are no longer cached (object cache or object-stream table), and members of held streams still parse, up to the stream's size again (TestObjStmBudgetSpent).

## Reviewer notes: docs pass, used packages (2026-12-09, 5:27 AM CST)

Branch au/docs-used. Docs only, against the documentation gate (top of this file): no behaviour change, no new exported API; Example tests added. Scope narrowed by the Library Manager (RadTrace release): unicode/{bidi,linebreak,norm,segment,width} and sys/{assoc,dirs,memfd}. cad/{cleanup,drawing,dxf}, image/jpegmeta and text/textenc moved to separate au/docs-p2c-* branches (none were started here).

Done (one commit per package): unicode/bidi, unicode/linebreak, unicode/norm, unicode/segment, unicode/width. Each now has a package doc with when to use it and when not (pointing to linebreak, segment, width, font/shape, net/idna as fits), a quick start matching an Example, units (bytes vs code points vs grapheme clusters vs terminal cells), ownership and aliasing of returned slices, concurrency, zero values, invalid-UTF-8 handling and the existing conformance numbers; every exported identifier documented (the doc checker reports 0 undocumented; bidi's Class constants and Direction values were bare). New Example tests: bidi 5, linebreak 4, norm 5, segment 5, width 3, all with // Output.

Wrong docs found and fixed:
- `bidi.Result.IsMixed` said "any code point has an odd level"; the code reports any level other than 0 (an RLE before Latin text gives level 2 only, IsMixed true). Doc now says that.
- segment: checked while writing that Thai and other SA text splits into one word segment per grapheme cluster (not one per run), and WB3d joins spaces but not tabs; documented as measured.
- linebreak: invalid UTF-8 is treated like U+FFFD, which is class AL (not XX).

Behaviour bugs found: none. Noted, not bugs: an invalid `norm.Form` value (not one of the four constants) gives unspecified results (the quick check and the normalizer disagree), now documented as invalid; norm has no stream-safe limit on combining-mark runs (memory grows with the run), documented.

Review follow-up (approve with changes): segment's invalid-byte note now says combining marks still attach (GB9: "a\xff\u0301b" is "a", "\xff\u0301", "b"); bidi.LookupClass says unassigned code points take the DerivedBidiClass default (R, AL, ET or BN in some ranges, L otherwise: U+07BF AL, U+20C1 ET, U+FDD0 and U+E0000 BN, U+1EC71 AL); Result docs no longer call the zero value valid; Level gives the paragraph level for X9-removed characters at a paragraph start; width.Runes doc rewrapped.

Open items (not fixed, docs-only branch):
- `bidi.Result` zero value: `Offset(0)` panics (index out of range) while `Resolve("")` gives `Offset(0) == 0`. Documented; a fix would make the zero value behave like `Resolve("")`.
- `bidi.Resolve` treats "\r\n" as two paragraphs (CR and LF are each class B), so "a\r\nb" has three: "a\r", "\n", "b". Documented on `Paragraph`; other implementations may treat CRLF as one separator, so check before an app relies on paragraph counts.
- sys/assoc, sys/dirs and sys/memfd are not done here and no longer need to be: main already covers them through other branches (the au/sys-ffi-objc review notes above, and the sys section of api-review/radlib.md on au/api-review; its memfd row recommends a tag-free doc.go). Checks used on this branch: gofmt, go vet on the five targets, `go test -p 2` on the unicode packages and their importers.

## Reviewer notes: webauthn fail-open fixes (2026-12-09, 10:18 AM CST, branch fix/webauthn-fail-open)

From the API review (au/api-review, auth/webauthn "fix before stable").

- Zero `Session.Expires`: `checkClientData` skipped the timeout when Expires was zero, so a Session built by hand, or stored and decoded without "expires", never timed out. A zero Expires is now rejected as a timed-out ceremony (`Begin…` always sets it). The Session godoc states the new meaning of zero. This changes a zero value's meaning, so it is listed in api-breaks.txt.
- `VerifyAssertion` did not check `cred.ID` against `s.AllowCredentials` or `cred.UserID` against `s.UserID`; only `FinishLogin` did, so the low-level path failed open. Both checks now run in `VerifyAssertion`, with FinishLogin's semantics: an empty allow list (discoverable/passkey sign-in) accepts any credential; the user check runs only when both `s.UserID` and `cred.UserID` are set (usernameless sessions and credentials stored without a user ID skip it, as before). `FinishLogin` still checks the allow list before calling lookup (so an ID the session does not allow never reaches the database) and leaves the user check to VerifyAssertion; it accepts and rejects the same responses as before. Only the order of checks changed: a session-user mismatch is now reported after the client-data checks, so a response that is both expired and for another user reports the timeout. A nil `cred` passed to VerifyAssertion is now an error instead of a panic.
- New sentinels (add-only): `ErrSessionExpired` (expired or zero Expires; FinishRegistration, VerifyRegistration, FinishLogin, VerifyAssertion) and `ErrUnknownCredential` (credential not in the allow list, or lookup returned nil). The allow-list error text is now "webauthn: unknown credential: credential is not in the allowed list"; "ceremony timed out" and "unknown credential" texts are unchanged.
- Behaviour an app would notice: a Session with no Expires is rejected (apps that build or store Sessions themselves must keep Expires); VerifyAssertion now rejects credentials FinishLogin would reject.
- Tests: TestZeroExpiresRejected, TestVerifyAssertionAllowList, TestVerifyAssertionUserID (all fail on main).
- Review follow-up (same branch): `FinishLogin(nil, …)` panicked (attacker-reachable when the app passes a missing session); it now returns "webauthn: no session", as VerifyAssertion does. With a non-empty allow list a zero-length credential ID is rejected, so an empty list entry cannot match a credential stored with an empty ID. Godoc corrected: the allow list always applies; only the user check is skipped when the credential's UserID is empty. Tests: TestFinishLoginNilSession, TestAllowListEmptyID, plus a FinishLogin case in TestVerifyAssertionUserID.
- Open (security auditor): with an empty allow list, a stored credential whose UserID is empty skips FinishLogin's user-handle check (any handle is accepted). Unchanged here.
- Release note: "webauthn: a Session with no Expires is now rejected (ErrSessionExpired), and VerifyAssertion checks the session's allow list and user like FinishLogin (ErrUnknownCredential)."
- Not done here (separate add-only items from the review): `CredentialLookupContext`/`FinishLoginContext`, `ErrChallenge`, `ErrOrigin`.

## Reviewer notes: text/regex bounded by default (2026-12-09, branch fix/regex-default-limit)
- Zero-value meaning change, a deliberate v0.5.0 break listed in api-breaks.txt. Regexp.BacktrackLimit and SearchLimit: zero now means a default budget, DefaultBacktrackLimit (1<<22) and DefaultSearchLimit (1<<24), plus k steps per input code unit, where k is the compiled instruction count clamped to 64..1024 (unexported). Negative still means no limit (set both negative for the old behaviour, as the JS engine does). A positive value is used as given. FindAllStringSubmatchIndex shares one search budget across matches.
- App-visible: a match over budget returns ErrBacktrackLimit from ExecUTF16 and silently no match from the *String helpers, so don't use those as allow/deny filters on untrusted input. Worst case is about 1 s plus 4-60 s per MB of hostile input. text/highlight is unaffected.
- Measured: the tm-grammars corpus uses at most 1/640 of the budget; the largest legitimate test uses 1/2.
- Release note: "regex: a zero BacktrackLimit or SearchLimit now means a default budget that grows with input and pattern size instead of no limit; a negative value still means no limit."

## Reviewer notes: matroska strip-then-zlib refusal (2026-12-09)
- Branch fix/mkv-strip-zlib (ff51f45); reviewer and security known issue: strip-then-zlib prefix inflate amplification. When the decoding order undid a header strip before the zlib step of the same scope, the prefix (up to 256 bytes) could itself be a whole zlib stream and was inflated again for every frame: a 910-byte file with 512 empty laced frames gave 116 MiB of frames.
- No muxer writes that order (mkvmerge uses header removal or zlib alone; ffmpeg refuses combined encodings), so such a track now fails closed with a *TrackError wrapping media.ErrUnsupported, for frames and CodecPrivate; zlib undone before a strip still works.
- Docs: the package doc lists all ContentEncodings limits; ReadPacket, TrackErr, TrackError and ErrTooLarge docs updated (the ErrTooLarge message is unchanged).
- Behaviour an app would notice: tracks whose encodings undo header stripping before zlib (none known in real files) now return *TrackError.
- matroska limits now: 8 ContentEncodings per track; one zlib per scope with no strip before it; 256-byte strip prefix; 64 MiB decoded frames per block (256 MiB maximum once ReaderOptions exist); 64 MiB decoded CodecPrivate across all tracks.
- Known issue: fixed lacing with no encodings turns a 7-byte block into 256 packets (about 4.1 s per MB, also on main before this branch).
- Release note: "matroska: tracks that undo header stripping before zlib are refused (*TrackError wrapping media.ErrUnsupported)."

## Reviewer notes: matroska header-strip prefix cap (2026-12-09)
- Branch fix/mkv-strip-prefix (aa7362e), security auditor finding K1 (medium): ContentCompSettings for header stripping (ContentCompAlgo 3) had no length cap and every frame gets its own copy, so 256 empty laced frames behind a large prefix turned a tiny block into a lot of copying.
- The merged prefix (frames or CodecPrivate) is now capped at 256 bytes; over it the track fails closed with a *TrackError wrapping ErrTooLarge and a nil CodecPrivate. The cap stays unexported until ReaderOptions exist.
- Behaviour an app would notice: a file whose header-stripping prefix is over 256 bytes (none known) now returns *TrackError for that track.
- matroska limits now: 8 ContentEncodings per track, one zlib per scope, 256-byte strip prefix, 64 MiB decoded frames per block (256 MiB maximum once ReaderOptions exist), 64 MiB decoded CodecPrivate across all tracks.
- Release note: "matroska: header-stripping prefixes over 256 bytes are refused (*TrackError wrapping ErrTooLarge)."

## Reviewer notes: matroska cue cap, cue sort, CodecPrivate budget, error text (2026-12-10)
- Branch fix/matroska-cues-budget, TASKS L33 (security R3), L35 (R1 residual), the matroska item of L36 (release/sec-v050-audit.md Addendum 16).
- L33: parseCues re-sorted every cue on each Cues element. Cues are now collected unsorted and sorted once (after NewReader's header loop; after the single Cues element read by ReadPacket or Seek). New exported `DefaultMaxCues` = 2,097,152 (1<<21, 48 MiB of entries; a cue on every frame of 60 fps video for 9.7 h) counted across all Cues elements. Past it NewReader fails with `matroska: more than 2097152 cues: element too large` (ErrTooLarge); Cues met later by ReadPacket or Seek are dropped instead (Seek then scans clusters), because a ReadPacket error ends the stream. No ReaderOptions yet, so the constant is the only value (same as DefaultMaxTracks).
- Measured (linux/amd64, one-cue Cues elements): 0.45 MB 4.2 s, 0.9 MB 17.3 s, 1.8 MB 70.5 s before; 1.8 MB 92 ms after. TestManyCuesElements asserts one sort, not a wall-clock bound.
- Also in Seek: the "does this track have cues" check ran once per cue (quadratic for a track with no cues: 200,000 cues 43 s); now once per Seek (0.2 s).
- L35: CodecPrivate stored without encodings is charged to the same 64 MiB budget as decoded CodecPrivate; the track that goes over fails with a *TrackError wrapping ErrTooLarge and a nil CodecPrivate (same as the decoded case). 1024 x 1 MiB no longer retains 1 GiB.
- L36 (matroska only): wrapped errors no longer repeat "matroska:" mid-string: `matroska: more than 1024 tracks: element too large`, `matroska: track 3: CodecPrivate: all tracks together over 67108864 bytes: element too large`. errors.Is is unchanged. Message text of some errors changed.
- Behaviour an app would notice: files with more than 64 MiB of plain CodecPrivate in total lose CodecPrivate on the tracks past it (TrackErr reports ErrTooLarge); files with more than 2M cues before the first Cluster fail NewReader.
- Release note: "matroska: cues are capped at DefaultMaxCues (2,097,152) and sorted once (a crafted file with many Cues elements took minutes in NewReader); unencoded CodecPrivate counts toward the 64 MiB CodecPrivate budget; error messages carry the matroska: prefix once. Only NewReader returns the cue ErrTooLarge; Cues read later that pass the cap are dropped and Seek scans the clusters, which may be slow."

## Reviewer notes: matroska track-count cap (2026-12-10)
- Branch fix/mkv-max-tracks, TASKS L29, security R1 (medium, release/sec-v050-audit.md Addendum 14): parseTracks had no track-count cap and repeated Tracks elements added up; 8,000,000 tracks in a 64 MB file took 3.0 GiB of live heap and 19 s.
- New exported `DefaultMaxTracks` = 1024. NewReader counts every TrackEntry (including skipped ones: no number, repeated number) across all Tracks elements and fails with `more than 1024 tracks: ErrTooLarge` at entry 1025, before parsing it. No ReaderOptions yet, so the constant is the only value (same shape as the 256-byte strip-prefix cap).
- Measured (linux/amd64, minimal 7-byte TrackEntry elements): 1M tracks in 6.9 MB went from 2.0 s, 401 MiB live, 1.49 GiB allocated to 13-29 ms and 25 MiB allocated (the Tracks payload itself); 8M tracks in 56 MB fail in 0.2 s (the 64 MiB Tracks payload read dominates).
- Behaviour an app would notice: files with more than 1024 TrackEntry elements (none known) fail NewReader with ErrTooLarge.
- matroska limits now: 1024 tracks; 8 ContentEncodings per track, one zlib per scope, 256-byte strip prefix, 64 MiB decoded frames per block, 64 MiB decoded CodecPrivate across all tracks.
- Release note: "matroska: NewReader refuses files with more than DefaultMaxTracks (1024) track entries (ErrTooLarge)."

## Reviewer notes: pkcs12 files without a MAC (2026-12-09, 10:21 AM CST, branch fix/pkcs12-no-mac)
- Bug (API review c): with no MacData, Decode skipped the MAC check and decoded the file with no integrity check. It now rejects such files with ErrNoMAC. TestDecodeNoMAC (testdata/nomac.p12, made with `openssl pkcs12 -export -nomac`) failed on main.
- Add-only API: DecodeChainWith(pfxData, password, *DecodeOptions), nil meaning defaults; DecodeOptions{AllowNoMAC, MaxIterations, MaxTotalIterations, MaxBags}, zero meaning default; DefaultMaxIterations 10M (per derivation), DefaultMaxTotalIterations 2M, DefaultMaxBags 1024; sentinels ErrNoMAC, ErrTooLarge, ErrUnsupported. Decode keeps its 4-value signature.
- Limits: the MAC and every encrypted content are counted before any derivation runs, shrouded bags as they decrypt, and the bag count is capped. Going over any limit wraps ErrTooLarge. On main a 400-byte file ran 4.9 s before failing.
- Behaviour an app would notice: no-MAC files are rejected unless AllowNoMAC is set. Files over 2M total iterations (which also caps one derivation at 2M by default) or 1024 bags are rejected. Over-limit counts wrap ErrTooLarge instead of "bad iteration count" or ErrIncorrectPassword. PBMAC1 (OpenSSL 3.4+) fails with ErrUnsupported.
- Release note: "pkcs12: Decode rejects files with no MAC (ErrNoMAC); use DecodeChainWith with DecodeOptions.AllowNoMAC to accept them. Total key-derivation work (2M iterations) and the bag count (1024) are now bounded (ErrTooLarge); PBMAC1 files fail with ErrUnsupported."
- After QA, the total budget went from 20M to 2M (about 12 s of CPU per 3 KB file at 20M); the worst case is now about 1-1.5 s.
- Known issue (QA bug 2): the budget undercounts real work by up to about 4x (a PBKDF2 key longer than the hash, the 3DES derivation, PBKDF2 HMAC counted as one hash).
- Known issue (QA bug 3): a MacData with the wrong tag is treated as no MAC (rejected by default, accepted with AllowNoMAC).
- Open: other shrouded-bag failures are still ErrIncorrectPassword; PBES2 is capped at 10M by crypto/pkcs8.
## Reviewer notes: compress/zstd, compress/internal/seekable, archive/squashfs (2026-12-09, 5:25 AM CST, branch au/zstd-squashfs)

- Scope: zstd decoder (frame header, window and content-size limits, block and literal sizes, Huffman and FSE table validation, sequences, skippable and concatenated frames, checksums, dictionaries), seek table parsing and the shared seekable Reader, the SquashFS writer as app/pack AppImage uses it (WriteDir, zstd, ModTime).
- Fixed:
  - compress/zstd/zstd.go (sequence loop, repeat-offset branch), be31d00: offset code 31 made the offset value negative on 32-bit platforms and indexed the repeat array out of range (panic on 386/arm from a 19-byte frame). Now ErrCorrupt. Test: TestRejects/"offset code 31" (fails under GOARCH=386).
  - compress/zstd/dict.go (parseFormatted), 2c7c3f3: repeat offsets of 2^31 or more passed the range check on 32-bit platforms. Test: TestParseDictBadRep (GOARCH=386).
  - archive/squashfs/squashfs.go (walk), 5fa6cae: WriteDir of a symlink to a directory made the root inode a symlink; Write returned nil and unsquashfs could not read the image. The root is now followed (as mksquashfs does); a root that is not a directory is an error. Test: TestWriteDirRootSymlink.
  - archive/squashfs/squashfs.go (walk), ab7ad7f: names over 256 bytes (SQUASHFS_NAME_LEN) wrote an image unsquashfs and the kernel reject. Now an error. Test: TestLongName.
  - archive/squashfs/squashfs.go (walk), 3f480e4: symlink targets over 4096 bytes (kernel limit PAGE_SIZE; unsquashfs rejects over 64 KiB) wrote unreadable images. Now an error. Test: TestLongSymlink.
  - 6371cfd: Write/WriteDir godoc states these limits, where w is left, and that nothing is retained.
- Checked, no bug: window cap 128 MiB and single-segment FCS cap; preallocation never trusts the header past min(FCS, 64x input + 1 MiB) (Decode) or 8 MiB (NewReader); block, literal and sequence output bounded by min(window, 128 KiB); readNCount accounting cannot underflow; FSE spread with -1 symbols; Huffman weights (max 11 bits, implied last weight power of two, 4-stream split); bit-reader overread rejected at stream end; offsets bounded by window and decoded data plus dictionary; streaming trim keeps the window; content size and XXH64 checked per frame; skippable frames skipped and 1-3 trailing bytes rejected. Seek table: entry count capped (SeekableMaxFrames), sizes summed in int64 (no 386 overflow), table must end exactly at the frame data, per-frame checksums verified at frame end, ReadAt/Read/Seek serialized by a mutex. SquashFS: inode layouts against squashfs_fs.h, directory headers (256 entries, one metadata block, int16 inode deltas), basic vs extended inodes, zstd frames are single-segment so the kernel's block-size window limit holds; a symlink loop under a non-ReadLinkFS os.DirFS fails with ELOOP after 40 levels (fails closed).
- Interop (reference zstd 1.5.5, unsquashfs 4.6): our Encode and NewWriter output at levels 1-22 on six inputs (empty to 5 MiB) decoded by `zstd -d`; `zstd -1..-22` output (with and without checksum, -T4 --long=24, no content size) decoded by Decode and NewReader: 0 mismatches.
- Fuzz (60 s each, amd64): FuzzDecode, FuzzRoundTrip, FuzzParseDict, FuzzSeekable: clean. FuzzDecode runs only ~800 execs/s because inputs expanding to the 16 MiB limit dominate. No SquashFS reader exists, so there is no SquashFS parser to fuzz.
- Open, not fixed: compress/zstd/zstd.test (a compiled test binary) is committed; Decode has no output limit (callers decoding untrusted data should use NewReader with io.LimitReader); seek-table entries with uncompressed size 0 are skipped without decoding their frame. Not overlapping: origin/be/fix-zstd-window (991e4f8, ReaderOptions window limit) touches frame-header code in zstd.go; this branch changes only the sequence loop and dict.go, and `git merge-tree` merges the two cleanly.
## Reviewer notes: intl tables (2026-12-09, 5:30 AM CST, branch au/intl-tables)

Scope: intl/{datetime,locale,number,plural}, intl/internal/cldrdata, internal/rtable, internal/utf8g, weighted by radui-go use (widget/calendar.go, widget/datepicker.go, widget/root.go, apps/notes/spell.go: locale.Parse/FromEnv/Canonical/WeekInfo/IsRightToLeft, datetime.New with styles and fields in UTC, number.New/FormatInt). The au/unicode-intl audit (Node 22 conformance, plural canonicalization) is merged and was not repeated; CLDR stays at 48.2. Stopped early for the RadTrace release.

**Fixed (one commit each, test fails without the fix).**
1. intl/locale/locale.go `applyLanguageRule` and `langID`: tags with many variants (BCP 47 sets no limit) were quadratic: Canonical of 16,000 variants (128 KB) took 42 s; datetime.New on 256 KB took 90 s. Two-variant alias rules are now tried only for variants that start one (`pairFirst`), and the base name is built once. Commit aaaa5f7, TestManyVariantsLinear.
2. intl/internal/cldrdata `Store.Resolve`: locale.Lookup tried and hashed every truncation of the base name: 10.6 s for a 2 MB tag in every intl constructor. Names are first cut to the longest locale in the store. Commit 5454714, TestResolveManyVariants, TestStore (package had no tests).
3. intl/number `numberParts` grouping prepended each group: FormatBig of 160,000 digits took 50 s (840 MB allocated for 30,000). Commit f4e5c77, TestGroupingLinear.
4. intl/number `mathValue`: 0x/0o/0b strings beyond the float64 range printed every digit instead of infinity (ECMA-402 ToIntlMathematicalValue); 100,000 hex digits took 20 s. Commit da0e2b8, TestHexBeyondFloat.
5. intl/number `mathValue`: "_" separators were accepted in 0x/0o/0b strings ("0x1_0" gave 16; JavaScript gives NaN). Commit 3c316ef, TestLiteralSeparators.
6. intl/number `PluralOperand`: NaN and infinities returned "0", so French selected "one"; now "NaN"/"Infinity", which select Other as Intl.PluralRules does. Commit 515fe91, TestPluralOperand.
7. intl/plural `ParseOperands`: "e5"/"c3" parsed as 0, ".5e1" was accepted while ".5" was not, "-+1" and "1e+3" passed. Commit c903adf, TestParseOperandsMalformed.

**Checked, no bug found.** go test -race with 16 goroutines sharing Formatters and creating new ones across 10 locales (datetime Format/FormatRange, number Format/FormatRange/FormatBig/FormatString): no race. America/Chicago rendering of CST/CDT, generic, offset and style names across both 2026 transitions, pre-1970 (GMT offsets, as ICU) and LMT. NaN, ±Inf, MaxFloat64, MinInt64, 100 fraction digits, 1e-99999 strings (bounded by the existing 1e-100000 limit). internal/utf8g close-read against unicode/utf8 (identical logic, existing FuzzDecode); its callers in unicode/* always advance (n >= 1 on non-empty input). internal/rtable: index widths fit (at most 17,408 leaves and 272 mid blocks in uint16), out-of-range runes give 0.

**Open items (not fixed).**
- datetime metazone (zone.go `metazone`): compares UTC date strings, so years 10000-19699 get no metazone but 19700 and later do ("CST" at year 20000, "GMT-6" at 10000); and it tests the local year, so 1969-12-31 19:00 CST (1970 UTC) gets GMT-6 where ICU has CST. Fix: check the UTC year is 1970..9999.
- datetime `localZone`: TZ set but empty makes Go use UTC, while the name comes from /etc/localtime (CST label on UTC times). Use os.LookupEnv. On Windows, and on Linux with a copied /etc/localtime, the zone resolves to "Local" with GMT-offset names (needs CLDR windowsZones data: feature, not fixed).
- Zero-value datetime.Formatter and number.Formatter (not from New) panic on use; docs do not say so. plural.Category.String panics for values above Many.
- Not done: Fuzz targets for locale.Parse and plural.ParseOperands, direct internal/rtable tests, 60 s fuzz runs (cut by the release priority).
## Reviewer notes: image/webp, image/anim, image/exif (2026-12-09, 5:30 AM CST)

Scope: `image/webp` (RIFF/VP8X/ANIM/ANMF/ALPH container, VP8, VP8L),
`image/anim` (compositor), `image/exif` (RadTrace reads it from untrusted
PDFs). Branch `au/image-webp-exif`. Reference: Pillow 13.0.0 with libwebp
1.6.0 (no dwebp/webpinfo in the sandbox, libwebp-test-data unreachable).
Each fix has a test that failed before it. Wrapped up early for the
RadTrace release.

**Fixed**

- High (386), webp canvas area (webp.go:139, `parse`): VP8X canvases are
  up to 2^24 x 2^24; `Width*Height` wrapped in a 32-bit int (2^48 to 0), so
  Parse/DecodeConfig accepted it and DecodeImage of an animation panicked
  in `image.NewNRGBA`. Checked in int64 now (also the per-frame check).
  `TestCanvasAreaOverflow` (fails with GOARCH=386). 931717c.
- High, webp DecodeAll memory (webp.go:422): MaxPixels bounded each
  frame, but DecodeAll keeps all frames and a canvas-sized one-colour VP8L
  frame is ~40 bytes, so a few KB of ANMF chunks asked for 1 GiB per frame
  without limit. The sum of frame areas must be within MaxPixels, as in
  apng and gifanim; checked before any frame is decoded. DecodeImage and
  Parse unchanged. `TestFrameAreaTotal`. a4215b5.
- Medium, VP8 allocation before data (vp8.go:261, `decodeVP8`): the
  planes were allocated from the header size before any macroblock was
  read; a 62-byte file declaring 16383 x 16383 allocated 384 MB, then hit
  EOF. Every macroblock codes the i16/i4 flag (p=145) and chroma flag
  (p=142) in partition 0, costing over 1.6 bits (checked over every range
  value), so a partition with fewer bits than macroblocks (+16) is refused
  up front. libwebp also refuses the file; libwebp's encoder spends >= 3.4
  bits/MB on solid images (16 Pillow files up to 16383 wide still decode
  equal to Pillow). `TestVP8TinyPartition`. 0896a05.
- Low, ALPH header (webp.go:332, `decodeAlpha`): pre-processing values
  2 and 3 are refused by libwebp (whole image fails); we decoded them.
  `TestAlphaPreprocessing`. bcf9758.
- Low, ANMF frame size (webp.go:253, `parseFrame`): we refused frames
  whose ANMF width/height differed from the bitstream's; libwebp's demuxer
  (Chrome, Pillow) uses the bitstream size and only checks the canvas
  bounds. `TestFrameSizeFromBitstream`. 72968f5.
- Docs, exif: `Tag` now says Raw aliases the Parse input (the open item
  from the RadTrace notes; docs were silent, behaviour kept) and that BYTE
  values are in both Ints and Raw; README said 16 MB of decoded values, the
  limit is 64 MiB held. cbb995d.

**Checked, no fault found**

- VP8L: Huffman build (over-subscribed/incomplete codes, single-symbol
  codes, second-level table sizing), simple codes with symbols over the
  alphabet, code-length repeat bounds and max_symbol, colour cache bits
  1..11 and the lazy cache fill, backward-reference distance/length
  checks, meta-group dense mapping, transform order and sizes, predictor
  modes 14/15, colour transform sign handling, palette indices past the
  palette (transparent black), all against libwebp's source.
- VP8: partition sizes, quantiser and filter-strength tables, coefficient
  parsing, transforms, loop-filter clip tables (index ranges hold for all
  inputs), top-right edge handling. Alpha unfiltering (all three filters)
  matches libwebp's.
- anim Compositor disposal/blend: blending of five alpha pairs equals
  Pillow/libwebp.
- exif re-verified: heldSize/maxEntries limits in place; offsets in
  uint64; no other fault.
- Differential run: 5,400 mutated testdata files vs Pillow: 1,327 decoded
  by both, 4,043 refused by both; pixel diffs only on segment03 mutants
  whose dequantised coefficients exceed +-2047 (outside the range libwebp's
  SIMD transforms are exact for; libwebp's C and SSE2 paths disagree
  there too, so not a target).
- Fuzz, 60 s each, no failures: webp FuzzDecode, exif FuzzParse,
  exif FuzzOrient.

**Open (not fixed)**

- From the differential run, not yet analysed: 2 files we decode and
  libwebp refuses (alpha_filter_2/3 mutants), ~5 where we report
  truncated VP8L data and libwebp decodes (alpha_filter_1, lossy_alpha4,
  palette3 mutants), and simple-format files whose metadata chunks after
  the image have a bad size: we refuse the whole file (`readChunks`),
  libwebp ignores chunks after the image. Harness was a throwaway
  (mutate in Go, dump with Pillow, compare); rebuild from these notes.
- VP8L of a canvas-sized frame peaks at 2x MaxPixels*4 bytes (ARGB slice
  plus NRGBA); allocation from a tiny legitimate file is inherent to VP8L.
- A VP8L meta image can declare 65,536 groups; tables for used groups can
  reach a few hundred MB within the bit-count check (as libwebp).
- No encoder exists; anim has no fuzz target of its own (exercised by
  webp FuzzDecode). Compositor panics on a Frame with nil Image.
## Reviewer notes: web/html + web/css Stage 1 audit (2026-12-09, branch au/web-html-css; paused, RadTrace first)

Conformance (suites fetched fresh, never committed): web/html testdata is byte-identical to html5lib-tests (tokenizer, encoding) and WPT html/syntax/parsing/resources (tree). Tree construction: 1,967 cases, all pass with scripting on and off (3,898 runs; the test now runs unmarked cases in both modes, it ran them with scripting on only). Tokenizer 7,042 pass (4 lone-surrogate cases skipped), encoding 82 pass; scripted_*.dat (6 cases) need a JS engine. web/css: css-parsing-tests identical to upstream and passing (old-algorithm cases skipped, listed in the test); css-tokenizer-tests (romainmenke) 287/287 via new `CSS_TOKENIZER_TESTS=<tests dir>` test (2 url( whitespace cases follow the current spec, not the corpus). README rows are accurate except web/html's deep nesting claim, now corrected.

Fixed (one commit each, tests fail without the fix): tokenizer comment/DOCTYPE/PI text quadratic (8 s for 160 KB); duplicate-attribute, body/html attribute merge and Noah's Ark compare quadratic in attribute count (34 s for 100k attrs); fostered text concatenation (6.8 s); select option selection scan (12 s for 20k options); adoption agency and formatting reconstruction (11 s for 20k misnested pairs, 5 GB for `<div><b a=N></div>` x20k) via new `Parser.MaxDepth` (default 512, ignores start tags at the limit, caps the formatting list, budgets reconstruction; negative = unlimited); cascade var() bombs (119 KB sheet allocated 14.7 GB; 30-level doubling on 3,000 elements OOM): per-element copy budget plus a substitution memo on the cascade index; selector `:has(~ li ~ li)` cubic.

Behaviour an app may notice: documents nested deeper than 512 open elements lose the extra start tags (as Chrome/WebKit flatten); var() values beyond 32,768 copied values per element become invalid.

Open items: (1) `:nth-child/-of-type/-last-child` (and `of S`) recount siblings per element: quadratic on flat lists (10k siblings 0.5-3 s); needs a per-query sibling-index cache (Element may not be comparable, so key by parent via an optional interface). (2) Other :has/nth-of forms uncached, whole-document queries quadratic. (3) Not yet audited: selector specificity/namespace coverage, cascade semantics list (origins, layers, !important, revert), media range syntax, svg regression run (`go test ./image/svg/...`, RESVG_TESTS); vet/386/race runs on the pushed branch should be repeated by the next owner. (4) web/STAGE1-NOTES.md (tree builder output vs mutable DOM, cascade Element interface, computed-value gaps) not written. (5) html.Parse reads unbounded input; Render/Clone/Text recurse (safe with the depth cap, not for hand-built trees). (6) Per-element style memory is large (css.Value is 128 bytes); retained custom values scale with elements.
## Reviewer notes: fuzz-net (2026-12-09, 5:40 AM CST)

Scope: Fuzz tests for the network parsers that had none. Stopped early
because the RadTrace release took priority. Done: net/quic,
net/http3 and net/doh. Not started: net/ssh, net/sftp, net/turn,
net/httpcache, net/idna, net/psl (open below). No earlier PLAN
findings were open for these three packages.

Fixed (each commit has a test that fails without the fix):
- net/quic stream.go onReset: a RESET_STREAM final size was charged
  only to the connection window, so a peer could reset a stream at up
  to 16 MiB against its 8 MiB window. It is now FLOW_CONTROL_ERROR
  (RFC 9000 4.5, 19.4). d19bf0d, TestResetPastStreamLimit, corpus
  testdata/fuzz/FuzzFrames/851fe8125376d85e. FuzzFrames found it.
- net/quic recv.go newConnectionID: maxRetireQueue (64) was enforced
  only for an ID that arrives already retired. Frames that each raise
  Retire Prior To queued one retirement per frame with no limit (200
  from one packet). Past the bound it now closes with
  CONNECTION_ID_LIMIT_ERROR (RFC 9000 5.1.2). 10137dd,
  TestRetireQueueBounded, corpus testdata/fuzz/FuzzFrames/retire-queue.
  Found by reading the code, then proven.
- net/doh doh.go Exchange: the body was read up to 65536 bytes and
  returned. A longer body came back cut short as if it were complete,
  and one of exactly 65536 bytes was framed with length 0 by
  NetResolver's DNS-over-TCP conn, which desynchronises Go's resolver.
  Bodies over 65535 bytes are now an error, and NetResolver answers
  SERVFAIL. 7fed7fc, TestExchangeTooLong. Found by reading the code,
  then proven.

Fuzzers (all 2 workers on a shared, loaded machine; result clean unless noted):
| Fuzzer | Checks | Runs |
|---|---|---|
| quic FuzzVarint | reads stay inside the input, shortest re-encoding, round trip | 60 s, 1,091,251 execs |
| quic FuzzParams | RFC 9000 18.2 limits on accepted params; client subset round-trips through marshalClient | 60 s, 1,153,360 execs |
| quic FuzzFrames | 1-RTT and Handshake frames on an established conn with packets in flight, then buildDatagram; flow control, CID, retire/PATH_RESPONSE queues, ACK-range and reassembly bounds | found the RESET_STREAM bug at 48 s; after the fix 62 s, 90,341 execs; after the retire fix 61 s, 38,687 execs |
| quic FuzzDatagram | input protected with Initial/Handshake/1-RTT keys so that it decrypts, plus a raw form; same invariants | 60 s, 216,603 execs (before both fixes; not rerun since) |
| http3 FuzzReadFrame | readFrame agrees with a separate quic.ReadVarint parse; size limit; io.EOF only on a frame boundary | 61 s, 357,248 execs (after a harness fix) |
| http3 FuzzBody | Body.Read returns exactly the DATA payloads, skips unknown frames, stops on reserved ones, sticky error | 62 s, 278,642 execs |
| doh FuzzLookup | LookupHTTPS/LookupIP/Query via a fake server: at most 8 alias hops, service-mode records sorted, addresses come from the answers, cached answer equals the fresh one, a changed result (ECH, Params) does not change the cache | 61 s, 69,864 execs; 21 s, 4,329 execs |
| doh FuzzStreamConn | one framed reply per framed query, same ID, split writes | 61 s, 19,335 execs |

Both doh runs started after the doh fix. The coordinator's exec count sat at 0/sec for stretches.
That was minimization, not a hang: killing the worker made the count jump.

Checked, no bug: quic ACK range arithmetic, ACK delay clamp, CRYPTO
buffering (1 MiB and maxChunks), insertChunk bounds, PATH_CHALLENGE
queue, Retry and Version Negotiation header paths; http3 control and
request stream framing limits (64 KiB, 1 MiB); doh cache copies
(Query re-parses a private copy).

Open, not fixed:
- Not fuzzed yet: net/ssh, net/sftp, net/turn, net/httpcache
  (header parsing, DiskStore entries), net/idna (ToASCII/ToUnicode
  round trip and idempotence), net/psl.
- net/http3 readControl ignores the SETTINGS payload. Duplicate
  identifiers and the reserved HTTP/2 identifiers (0x02-0x05) are not
  rejected with H3_SETTINGS_ERROR (RFC 9114 7.2.4.1). This is a
  conformance gap, not a safety problem.
- net/http3 RoundTrip decodes the response HEADERS inline, so no
  fuzzer reaches the :status checks. The QPACK decoder has its own
  fuzzer.
- net/doh LookupHTTPS takes every SVCB answer whatever its owner
  name. Its doc says it follows CNAMEs within the answer. Not proven
  or changed here.
- Rerun quic FuzzDatagram for 60 s on an idle machine.
## Reviewer notes: fuzz-formats (2026-12-09, 5:30 AM CST)

Scope: fuzz targets for parsers of untrusted input that had none:
auth/jwt, auth/oidc, crypto/cose, doc/internal/opc, archive/extract,
archive/zipx. Branch au/fuzz-formats (rebased on f57c1b2). Cut short by
the RadTrace release: text/intern and media/internal/pktdur were not
started. Earlier notes (jwt ba875af, oidc 39715ea claim names) were
already fixed; not redone.

Fixed (each with a test that fails without the fix):
- auth/oidc oidc.go:323 (0476335): exp, iat and auth_time were converted
  with int64(float) and the leeway added without a range check, so an iat
  of 9.3e18 (year 292 billion) wrapped and passed the issued-in-the-future
  check (386 too). Values outside years 1 to 9999 are refused, as in
  auth/jwt. TestVerifyRejectsOutOfRangeDates, corpus FuzzVerifyClaims.
- crypto/cose cose.go:229 (4e263be): RSA exponents up to 2^32-1 were
  accepted; crypto/rsa never verifies with E over 2^31-1, and on 386
  int(e) wrapped (0xffffffff became -1). TestRSAExponentRange, corpus
  FuzzParseKey.
- crypto/cose cose.go:508 (85c68b2): Sign1.Algorithm used int(v), so the
  unsigned alg 2^64-7, and on 386 -7-2^32 and 2^32-7, read as ES256. A
  value not fitting an int now reads as 0 (refused).
  TestSign1AlgorithmNoWrap.
- encoding/cbor decode.go:621 (72695ea): decoding into map[any]any or
  map[Tag]T panicked (hash of unhashable []uint8) on a Tag key holding a
  byte string; found by crypto/cose FuzzParseSign1 through ParseSign1
  (11-byte input). The check now uses reflect.Value.Comparable.
  TestUnhashableTagKey, corpus FuzzParseSign1.
- Docs (25783bc): oidc Verify and cose ParseKey/ParseKeyPrefix now state
  their checks, ranges, units, errors and concurrency.

Fuzz runs (amd64, shared 4-core host, 2 workers; all clean after fixes):
| fuzzer | duration | execs |
|---|---|---|
| jwt FuzzParseMutated / FuzzParseClaims / FuzzParseToken | 60 s each | 585k / 369k / 611k |
| oidc FuzzDiscover / FuzzVerifyMutated / FuzzVerifyClaims (after fix) | 60 s each | 373k / 199k / 502k |
| cose FuzzParseKey / FuzzParseSign1 / FuzzSign1Mutated (after fixes) | 60 s each | 692k / 861k / 652k |
| cbor FuzzRoundTrip (after fix) | 60 s | 1.24M |
| opc FuzzWriterRoundTrip / FuzzReader | 60 s each | 538k / see below |
| extract FuzzTar / FuzzZip / FuzzFile | 60 / 60 / 30 s | 16.5k / 16.1k / see below |
| zipx FuzzOpenMutated / FuzzOpen | 30 s each | 3.2k / see below |
The execs counter stays stale for targets with large seeds (opc
FuzzReader, extract FuzzFile, zipx FuzzOpen): it reported under 50, but a
100,000-exec run of opc FuzzReader took 13 s, so they run normally.
Extract fuzzers run in t.TempDir with a sentinel file and directory next
to the destination: nothing outside changed, no symlink inside leads out
(lexically and by EvalSymlinks), MaxBytes and MaxFiles held.

Checked, no bug: jwt and oidc never accepted a changed token (strict
base64url, so no last-character malleability); Discover never enables
HMAC or none; COSE_Sign1 mutations verify only with payload and
protected header intact; opc relationship targets are always clean part
names; zipx size and CRC checks catch one-byte changes, including AES.

Open (not fixed):
- text/intern, media/internal/pktdur: not fuzzed (release cut).
- crypto/cose has no COSE_Encrypt; nothing to fuzz there.
- archive/zipx: a PPMd entry allocates the model size its 2-byte header
  asks (up to 256 MiB, as 7-Zip; pages are touched lazily). A caller
  extracting many small hostile entries pays that per entry.
- archive/extract: extract7z never closes the readers from File.Open.
- cose: alg is still read from the unprotected header when the protected
  one has none (cose-wg sign-pass-01 needs it); RFC 9052 says SHOULD be
  protected.
- jwt members() and oidc checkClaimNames are still two copies.
## Reviewer notes: race sweep, RadTrace packages (2026-12-09, 10:34 AM CST, branch au/race-sweep)

Scope: the radlib-go packages RadTrace uses (cad/cleanup, cad/drawing, cad/dxf, doc/pdf, font/outlinetext), then font/..., image/... and text/textenc. `CGO_ENABLED=1 go test -race -count=1 -p 2` on linux/amd64 (go1.24.7, shared VM). RadTrace calls these from one goroutine; the only concurrency it reaches is font/outlinetext's per-call worker pool. QA does not write fixes: races and test bugs go to the lead as bug reports.

| Package | Concurrency present | Concurrent tests before | Tests added | -race | Bug report |
|---|---|---|---|---|---|
| cad/cleanup, cad/drawing, cad/dxf | no (stateless, or documented one goroutine at a time) | n/a | none needed | pass | - |
| doc/pdf | yes: Reader mutex-guarded caches (objects, pages, fonts), object streams, glyph/encoding Once | partial (TestObjStmConcurrent) | TestReaderConcurrentCold: cold shared Reader, Text/Contents/Chars/Object/ReadStream at once | pass | - |
| font/outlinetext | yes: per-call worker pool (WaitGroup, channel); Recognizer documented safe | no | TestConcurrentRecognize, TestConcurrentNewSharedFonts, TestCancelRacesWorkers | pass; Options.Debug races | Debug writer written from several workers in one Recognize (recognize.go:1073), reported to the lead |
| font/sfnt | yes: CFF seac Standard Encoding table (Once); Font documented safe | no | TestFontConcurrent: seac and glyf fonts, LoadGlyph/Subset/Kern at once (fails with the Once removed) | pass | - |
| font/shape | yes: atomics, sync.Pool, Once | yes (TestConcurrentShape) | none needed | pass | - |
| image/icc | yes: Transform lazy 8/16-bit, grid and one-channel LUTs (Once), Image row workers; documented safe | no | TestTransformConcurrent: fresh Transform, Bytes/Words/Float/Image at once, matrix, grid and gray paths | pass | - |
| text/textenc | yes: lazy index tables (mutex + Once), reverse maps, gb18030 ranges | no | TestConcurrentEncodings: indexes reset, every encoding encoded and decoded at once (fails with the reverse-map lock removed) | pass | - |
| image/svg | no | n/a | none | FAIL: TestNestedReferenceBombs 10 s wall-clock bound (12 s under -race; 3.4 s without); not a data race | reported to the lead |
| font/color, font/sysfont, font/woff, image/* others (anim, apng, avif, colorspace, exif, gfx, gifanim, iptc, jpegmeta, meta, qr, sixel, webp, xmp) | no (qr's GF tables are built in init) | n/a | none needed | pass | - |

Also checked: new tests pass on GOARCH=386; vet on the five targets.
Open: text/textenc does not state concurrency safety for Encoding (safe) or Decoder (one goroutine) (documentation gate). font/outlinetext Options.Debug godoc says nothing about concurrency. The Debug race test is not on this branch (it fails -race until fixed); it is in the bug report.

## Reviewer notes: web/eventloop sketch (2026-12-09, 5:40 AM CST, branch be/sketch-eventloop)

- API sketch for the HTML event loop without JS: web/eventloop, one goroutine per Loop, task sources and per-document sub-queues, oldest-first policy among normal sources with input reserve, microtask checkpoint over the JS engine's queue (ScriptHost: RunJobs, EnqueueMicrotask, Poll, ClearKeptObjects, Interrupt, ClearInterrupt), timers with nesting clamp, step-major update the rendering with one Painter.Paint per frame, rAF and idle callbacks, Lifecycle (readiness, load delay, unload), VirtualClock.
- Aligned with sketch/web-dom (one dom.Agent per Loop joined by glue, no imports either way; StyleUpdater calls Document.UpdateStyle) and sketch/js-engine (the engine owns the single microtask queue; the host drives it).
- Independent review: approve with changes; all 14 findings handled. Documentation gate: package doc with glossary and quick start, every exported identifier documented, two runnable Examples.
- Open: rendering step order to recheck against the HTML spec text (spec site unreachable here); EnqueueMicrotask needs a realm but DOM microtasks have none; host-microtask panics; interrupting a self-requeuing Go microtask.

## Reviewer notes: web/wpt harness sketch (2026-12-09, 5:35 AM CST, branch be/sketch-wpt)

- API sketch for a shared WPT harness: public web/wpt (radui-go needs it for GPU reftests; test-only, Experimental), web/wpt/server (Target, Connect only for now), web/wpt/cmd/wptimport, web/wpt/internal/wptfile (writers).
- Independent review: approve with changes; all 20 findings handled. Reftest and fuzzy semantics checked against WPT master 864e30c49c13 (wptrunner check_pass, get_fuzzy, reference handling).
- Documentation gate: package docs with quick starts, every exported identifier documented (AST check), runnable Examples.
- Open: sharing the vendored subset with radui-go, module size budget (32 MiB subset cap), per-platform expectations, migrating existing WPT tests, test262 format for the JS engine, the `server` name.

## Reviewer notes: docs, cad/drawing (2026-12-09, 5:40 AM CST, branch au/docs-p2c-drawing)

Scope: documentation gate for cad/drawing (docs, examples, fuzz tests only; no code change). RadTrace (internal/convert) uses the entity types, `Style`, `Units.PerPoint`, `NearestACI`, `BaseACI`, `IsBlackOrWhite` and `NearestLineweight`; those got the closest check against cad/dxf's writer.

- Package doc: purpose, when not to use it (image/gfx, image/svg, cad/cleanup), conventions (units, y up, degrees vs radians, bulge, ACI), a quick start that matches `Example`, validity, concurrency and ownership.
- Wrong or missing docs fixed: `Style.LineWidth` claimed a polyline width (cad/dxf does not write it); `Style.Lineweight` did not say -3 and values below it mean default, nor that non-standard weights are rounded; zero `Style` colour is ACI 7, not ByLayer; `ACI` values outside the valid set mean nearest; `TrueColor` is ignored for index 7 and pre-R2004; the zero `Ellipse` (equal parameters) is left out by the writer; `BulgeArc` angle range, swap for negative bulge, and NaN/Inf for degenerate input; `Ensure*` compare names case-sensitively while DXF merges case-insensitively; layer "0" and "Standard" always exist; writer drop rules for every entity type.
- Examples: write and read back through cad/dxf, polyline bulge, Bézier chain as a Spline, Style colours, EnsureLayer, Units.PerPoint, ACIColor, BaseACI, IsBlackOrWhite, ColorOf, NearestLineweight.
- Fuzz (30 s each, -parallel 2): FuzzBulgeArc (passes through both points, sweep 4·atan|b|), FuzzNearestLineweight, FuzzColor. All clean.
- Bug found and fixed separately: `NearestLineweight` returned 5 for widths of about 1e17 hundredths of a mm or more and for +Inf (fix/p2c-nearest-lineweight, 55d065a, TestNearestLineweight).
- Open: `BulgeArc` still has no guard for zero bulge or equal points (documented). cad/dxf `Write` panics on a typed nil entity such as `(*drawing.Line)(nil)` (an untyped nil returns ErrInvalid). Not fixed here because cad/dxf is not this package.

## Reviewer notes: docs, cad/cleanup (2026-12-09, 5:36 AM CST)

Branch au/docs-p2c-cleanup (docs and fuzz tests only, no behaviour change). RadTrace (internal/convert) uses ArcsFromSegments with ArcOptions, BezierToArc, BezierPoint, FitEllipseAxis, MergeCollinear (lines only), MergeArcs (arcs and Béziers: the Béziers pass through, radius 0), Join, PurgeCollinear, UnionRings and Chain; those docs were written against the code and checked with snippets.
- Package doc: when to use it and when not (clean geometry goes straight into cad/drawing; no polygon booleans or offsetting), units (drawing units, y up, radians, tolerances as distances), ownership (inputs never modified or kept), a quick start matching the new `Example`. The old sketch used undefined variables.
- MergeCollinear: main already moved its godoc onto the function (16bb270, d208fe1) and merged fix/cleanup-merge-wrap; this branch keeps that text and only adds what it lacked (tol as distances, Kind not checked, overflowing pieces kept and listed first, output order, merged lines rebuilt with only P0/P1/Style and direction may flip, ownership).
- Every other export now states tolerances and units, zero/negative defaults (ArcOptions: zero or negative means default, not only zero), what comes back unchanged, and output direction and order (MergeArcs output runs counter-clockwise; UnionRings outer loops counter-clockwise, holes clockwise, collinear vertices removed; Join copies, reverses and snaps pieces; a negative or NaN tol joins nothing). Flatten's point counts; Bulge of a full circle is unusable.
- New: ExampleUnionRings, ExampleBezierToArc, `Example` (quick start); fuzz_test.go with FuzzMergeCollinear, FuzzMergeArcs, FuzzJoin (also PurgeCollinear; every piece in exactly one chain), FuzzArcsFromSegments (also FitCircle, FitEllipseAxis), FuzzBezierAndFlatten (also Length, Bulge, Reverse), FuzzUnionRings: 30 s each, no failure reproduced. One FuzzMergeCollinear run on the loaded box reported a failure whose saved input passes repeatedly: QA found it was the fuzz engine stalling while minimising under load, not a wrong result (run fuzzers with -fuzzminimizetime=1s). MergeCollinear was shown deterministic: 3,023 inputs x 20 runs, at GOMAXPROCS 1 and 2 and from concurrent goroutines, gave bit-identical output. FuzzMergeCollinear now also asserts that two calls give identical output and that input end points are covered. Two further runs of 20 s and 40 s were clean.
- Open: MergeArcs centre/radius rounding edge (already listed 2026-12-08); MergeCollinear and MergeArcs do not check Kind (documented as a precondition).

## Reviewer notes: markdown, gfx, colorspace (2026-12-08 5:55 PM CST, branch au/markdown-gfx)

Audit of the three packages MentorSoft uses (it calls only gfx.Color, Rect,
Point, Surface, StrokeStyle, Path, RGB, NewSurface and FromImage). radui-go
(which uses image/gfx as its rasterizer) passes `go test ./...` with
CGO_ENABLED=0 against this branch through a scratch `replace` in a throwaway
clone; that go.mod change is not committed anywhere.

**doc/markdown.**
- Conformance: CommonMark 0.31.2 655/655 (0 skipped); GFM spec 661 passed,
  0 failed, 11 skipped (the documented task-list and old-emphasis examples);
  extensions 29/29; regression 26/26.
- Fixed: `*[a](b)` repeated n times was quadratic (18 s at 80k repeats):
  closing a link with no delimiters inside walked the whole delimiter stack.
  Fixed: findNextNonspace rescanned each line's indentation once per open
  container, so a depth-d indented nested list was cubic (3500 deep: 15 s,
  now under 1 s). Regression cases: TestPathologicalEmphasisBeforeLinks and
  TestPathologicalIndentedLists (see the merge note below).
- Merged to main as fix/au-markdown-gfx-rb: main already had the nested-list
  fix (6955185, TestPathologicalIndentedLists) and its own race-aware
  TestPathological budget (1 s, 10 s under -race), so both are kept as on
  main and the 10 s bound above is not applied. The emphasis case is
  TestPathologicalEmphasisBeforeLinks (2 s times raceTimeScale; 66.7 s
  before the fix, 0.44 s after).
- Scaling measured at 20k/40k/80k for about 40 shapes (brackets, emphasis,
  block quotes, lists, backticks, 80k reference definitions and uses, images,
  tables, autolinks, footnotes, HTML): all linear after the two fixes.
- HTML renderer: no finding. Attribute values, titles, language class and
  footnote ids are escaped or percent-encoded; destinations are normalized
  (so `java&#10;script:` and control characters cannot form a scheme).
  Default output passes raw HTML and `javascript:` links through, as
  CommonMark requires, with GFM's tag filter; this is documented in the
  package comment. With Options.SafeHTML raw HTML is dropped and
  javascript:, vbscript:, file: and non-image data: URLs become an empty
  href/src (checked with case, entity, whitespace, reference-definition and
  autolink variants). Apps showing untrusted text must set SafeHTML.

**image/gfx.**
- Fixed (medium): the rasterizer clamped each coordinate to +-2^30
  independently, which changes the slope of any edge with an endpoint beyond
  that; a wedge with its far vertex at (1e10, 5e9) lost an edge. Edges are
  now clipped by interpolation (halved differences, finite up to MaxFloat64).
- Fixed: NewSurface/NewSurfaceFrom accepted sizes whose byte count wraps int
  (32768x32768 on 386 made a zero-length buffer); they now panic "surface
  too large". Allocation for large non-wrapping sizes is still the caller's
  to bound.
- Fixed: DrawMask panicked for offsets near the int limits (x+m.X wrapped on
  386, and at MaxInt on 64-bit); the box is now computed in 64 bits.
- Fixed: strokes with very many round joins or caps (the 2^18 dash limit
  with a 1000 px round cap took 770 MB) coarsen the circles once they total
  over 2^23 points (165 MB). circlePoly's int(+Inf) for half-widths over 1e16
  tolerances gave 8 points on amd64 and 512 on arm64; clamped in float.
- Checked, no finding: NaN/Inf and huge coordinates (the existing fuzz test
  plus 40 s FuzzDraw, clean); degenerate curves; negative or zero width (zero
  means 1, negative draws nothing); zero-total, negative, NaN and tiny dash
  patterns (solid, no loop); dash counts past 2^18 (solid); coverage
  accumulation is float32, so there is no integer overflow on 386 (386 test
  run clean); clip and layer boxes are intersected with the surface before
  allocation; gradients with no stops, equal offsets, NaN offsets, Inf
  radii, zero-length axes and unknown spreads.

**image/colorspace.**
- Checked against CSS Color 4: sRGB transfer thresholds (0.04045 and
  0.0031308), XYZ and Bradford matrices, D50 white, Lab epsilon and kappa,
  OKLab reference values for red, green, blue; 8-bit round trips for every
  grey and a 52^3 grid of colours through all spaces and String/Parse;
  rounding at 0 and 255 (half rounds up); NaN channels give 0 in NRGBA.
- Fixed: normHue returned exactly 360 for tiny negative angles (HSV, HSL,
  HWB hue of RGB{1, 0, 1e-17}) and -0 for -360.
- Fixed: OKLab used Ottosson's rounded matrix, putting white 1e-7 out of
  gamut, so oklab(1 0 0) printed as oklch(1 0 344.0546). Now the CSS Color 4
  matrices; InGamut allows 1e-9. OKLab/OKLCH values move by about 1e-8.
- Fixed: Parse("oklch(0.5 1e300 20)") and similar returned NaN channels, and
  String printed unparseable `oklch(NaN NaN 0)`. a, b and chroma are bounded
  at 1e6 and String falls back to Hex for non-finite colours.

**Open items.**
- Memory for legitimately huge surfaces (NewSurface(100000, 100000)) is not
  capped; Go cannot recover from the out-of-memory.
- The dash limit counts dashes, not their cost; a wide round-cap stroke at
  the limit still takes about 165 MB and 0.4 s.
- gfx Stroke culls nothing outside the clip: long dashed paths mostly off
  surface are still tessellated.
- Colorspace hues of achromatic colours (OKLCH of grey) are numerical noise
  rather than "powerless"; unchanged.

## Reviewer notes: sys-desktop (2026-12-09, 5:40 AM CST)

Branch au/sys-desktop. Scope: sys/dbus (open items from "Reviewer notes:
v0.3.4 security merge"), sys/portal, sys/notify, sys/tray, sys/fswatch,
weighted by radui-go's use (window/desktop_linux.go: portal settings,
Watch, file dialogs; Notes: fswatch.AddRecursive, notify.Send, tray.New,
portal.OpenURI; a11y uses dbus.Conn only). Stopped early for the
Print2CAD release; the open list below is what was not finished.

Fixed, each with a test that fails before:
- sys/dbus Client.Call held c.mu across the socket write, so a bus that
  stopped reading stalled the reader (replies and signals for everyone).
  The pending reply is registered from a hook once the serial is known;
  unfollow no longer sends under c.mu (lock order). TestCallWriteDoesNotStallReader.
- sys/dbus Call's final select dropped a reply that arrived as ctx ended
  (random pick); Client.await takes it once the reader has. TestAwaitKeepsTakenReply.
- sys/dbus replies to well-known names were taken from any sender. When
  a subscription follows the name, the reply must come from its owner at
  send time, its owner now, or the bus (portal and notify are covered).
  Call's doc updated. TestReplySpoof/test.Followed.
- sys/dbus descriptors sent with a good reply or a handled call but not
  referenced by any h value stayed open until GC (40 fds per 20 messages);
  closed after decoding. Method's doc updated. TestUnreferencedFilesClosed.
- sys/dbus TestDecodeBudget's 2 s wall-clock limit (missed under -race
  at load 4: 2.1 s) now counts values decoded against the budget; a
  loosened budget still fails it.
- sys/portal request, Version/PowerSaver, Inhibit, NetworkStatus and
  CanReach panicked (index out of range) on a reply with no values;
  now an error. TestEmptyReplies.
- sys/notify Notify and GetCapabilities replies with no value panicked
  New, Send and Capabilities. TestEmptyReplies.
- sys/notify a Timeout under 1 ms was sent as 0 ("never expire"); now
  rounded up (doc gives the unit). TestShortTimeout.
- sys/notify absolute icon paths were pasted raw into "file://" URIs
  ("%", "#", "?" changed the file); built with net/url. TestIconPathEscaped.
- sys/tray dbusmenu GetGroupProperties with one ID repeated 130,000 times
  (1 MB call from any session peer) took 106 s and 105 GB of allocation
  on the handler goroutine; IDs deduplicated, item PNGs encoded once.
  TestGroupPropertiesBounded.

Behaviour an app may notice: replies to followed well-known names from
other connections are ignored (the call waits for the real one or its
ctx); unreferenced descriptors are closed; portal/notify return an error
instead of panicking on empty replies (on main this is main's call1 in
portal.go and inhibit.go, which replaced this branch's version at the
merge); sub-millisecond notification
timeouts expire after 1 ms.

Checked, no bug found: the v0.3.4 "test-only data races" (sys/portal
portal_test.go clean in three -race runs, sys/dbus client_test.go in
every -race run here); portal Response/SettingChanged handlers check signatures and
lengths; Portal.Close, Notifier.Close, Tray.Close and Watcher.Close are
idempotent; inotify Close (the fd stays non-blocking, Fd() does not
switch it); vet on linux/amd64, 386, arm64, darwin/arm64, windows/amd64,
freebsd/amd64 for the five packages. radui-go window, apps/notes and a11y vet
against the branch through a scratch go.work (CGO_ENABLED=0).

Not run: fuzzing (no new decoder; FuzzRead and FuzzValue unchanged and
the stop came first).

Open, not fixed (found or suspected, no fix or test yet):
- fswatch AddRecursive on a symlink to a directory (filepath.WalkDir does
  not follow the root) or on a file watches nothing and returns nil;
  Remove of a recursive root has the same blind spot. Notes' folder may
  be a symlink.
- fswatch inotify: after a watched directory is renamed and re-added,
  in.path keeps the old name mapped to the same wd, so Remove(old name)
  removes the new name's watch. Recursive Remove walks the disk, so
  watches of subdirectories moved out of the tree stay after Remove.
- fswatch AddRecursive that fails part way (watch limit, a subdirectory
  removed between listing and adding) returns the error but leaves the
  watches it added; under a recursive root, a new directory's existing
  entries are emitted before the directory's own Create.
- fswatch underRecursive never matches under the root "/" (or "C:\").
- fswatch kqueue (Mac-untested): a removed watched directory's own
  descriptor stays open until Close (sync returns early when the root is
  gone without unwatching what it owned).
- sys/notify freedesktop: a NotificationClosed or ActionInvoked that the
  server sends before Send records the ID is lost and the ID mapping
  stays (servers that close at once under do-not-disturb).
- sys/portal Open subscribes with context.Background(): a bus that never
  answers AddMatch hangs Open (Dial has a 2 s deadline only for Hello).

## Reviewer notes: net/httpencoding sketch (2026-12-08, 9:55 PM CST, branch be/sketch-httpencoding)

- API sketch for a Content-Encoding decoding RoundTripper (gzip, deflate, br, zstd), public package net/httpencoding that web/fetch's planned internal/decode becomes. Layering: httpencoding wraps httpcache wraps network, so the cache stores the encoded body.
- Independent review: approve with changes; all 14 findings handled (Close/Read race design, context-carried Stats, lenient trailing bytes with a 64 KiB drain cap, empty input, wire-vs-codec errors, chain window cap, FDICT check, Raw replaced by a devtools tee, TransferSize from Cache-Status, overflow-safe ratio, HEAD and AcceptEncoding docs).
- Verified against WPT fetch/content-encoding (commit 23075b0), Chromium net/filter, Firefox nsHTTPCompressConv/HttpBaseChannel and the Fetch Standard (evidence in net/httpencoding/DESIGN.md section 10). Library Manager signed off three changes: unknown codings pass through raw by default (`RejectUnknown` replaces `PassUnknown` as the opt-in to fail); gzip decodes only the first member and ignores the rest; the expansion-ratio check starts after 64 MiB (`ExpansionGrace`), so WPT's 27 MB br/zstd bodies pass. Trailing bytes: ignored after gzip, deflate and br, strict after zstd.
- web/fetch DESIGN follow-ups: unknown codings return the body undecoded (not a network error); first gzip member only; ratio after 64 MiB; chains over 24 MiB of windows fail.
- Depended on be/fix-zstd-window (add-only zstd reader window option); that is on main now as 4c912e3 (compress/zstd ReaderOptions.MaxWindow, zstd.HTTPMaxWindow 8 MiB), so nothing is waiting on it. Implementation continues on be/httpencoding (add6564), which merges through lm/merge-batch-4 as an unimplemented sketch; be/sketch-httpencoding closes (identical .go files). Updated 2026-12-09.

## Package policy (lead PM decisions, 2026-12-08 4:05 PM CST)

## yaml alias budget (2026-12-08, branch fix/yaml-alias-budget)

- encoding/yaml bounded alias expansion with 10M node visits of any kind;
  the 1 KB 9^10 bomb built ~10M nodes (~3 s, flaky under load). Now only
  visits made through aliases and merge keys are charged (a merge charges
  the merged mapping's subtree size); ordinary visits are not.
  Budget = min(5M, max(1.7M, 25 x the document's own node count)).
  Review fixes: the first constants (100k floor) rejected a 666-key
  defaults block merged into 100 services; the floor is now sized so
  2,000 keys x 200 entries (1.6M visits, ~370 MB) is accepted, and
  measured worst-case allocation of any <100 KB input into any is ~510 MB
  (TestAliasBudgetMemory, TotalAlloc). The budget is per document, not per
  stream (documented; callers limit input size). Cyclic Node trees passed
  to Node.Decode are rejected (countNodes depth limit).
  TestAliasBomb asserts the work bound (decoder.spent); rejection ~0.4 s.

## Reviewer notes: script/js/ast audit (2026-12-08, 5:50 PM CST)

Branch au/js-ast. script/js/ast is types only (no lexer, parser or
walker), so test262 cannot run yet. Instead every parent/child edge of the
19,862 test262 language positive tests (parsed with acorn into ESTree) was
mapped to an ast field. Full write-up and the engine recommendations:
script/js/ast/DESIGN-REVIEW.md (the input to the API sketch).

Fixed (all add-only API; nothing uses the package yet, so no app sees a
change):
- Func.Rest: rest parameters could not be represented (Spread is not a
  Pattern). TestRestParameter.
- ParenExpr implements Pattern: (fn) = function () {} must leave the name
  "" (test262 fn-name-lhs-cover.js), and parsers had to drop the
  parentheses. TestParenthesisedTarget.
- ImportSpec.Namespace and ExportDecl.HasStarName: export names "*" and ""
  are legal (checked in node and bun) and collided with the "*" and ""
  sentinels. ExportSpec.Local is documented as always a name.
  TestModuleNameAmbiguity.
- WithStmt.Scope: ScopeWith had no owning node. TestScopeOwners.
- Docs: canonical WTF-8 and the concatenation hazard, Program.Source is
  WTF-8, Pos limits a source to MaxInt32 bytes. FuzzWTF8 (45 s, clean).

Open (for the parser stage, details in DESIGN-REVIEW.md): BigIntLit's
base-10 digits force math/big SetString, which is quadratic in Go 1.24
(4M hex digits take 47 s); ast.Walk; line table and binding positions;
Binding.Index written into a shared tree; import attributes as a map;
private-name resolution; nil-safe Scope.Lookup; Directive quoting.
ID_Start/ID_Continue must come from text/regex's Unicode 18 tables (0 of
53,941 test262 identifier code points missing), not Go's unicode package
(9,768 missing).

Revision after the strict review (2026-12-08, 9:30 PM CST; doc only plus
the Scope.Lookup nil fix, TestLookupNilScope): DESIGN-REVIEW.md now
specifies an explicit frame stack (natives return errors, no panics),
iterative left-spine walks, inverted-table WeakMap, cleanup-credited
memory accounting that terminates the agent, the BigInt size cap, the
WebIDL embedding needs, realm-independent bytecode (Binding.Index to be
deleted), test262 runner details, and records the lead PM decisions of
cc3f9ec (ES2026 with using; no Temporal or intl402 yet, with an Intl
hook; a JS wrapper slot on web/dom nodes). ES2025 wording is now ES2026.

## Reviewer notes: GPU and display-list API sketch (2026-12-08 9:13 PM CST, branch sketch/displaylist)

Sketch only, for independent review before code (Browser readiness, build
order step 1). Nothing is wired in; nothing imports the new code.
- `image/gfx/displaylist/DESIGN.md` and `displaylist.go`: display-list
  types (Store resources with generations, immutable Pictures with
  invalidation chunks, a compositing Layer tree with animatable
  properties, Transactions with a validated binary encoding, hit regions
  in the paint stream), the CPU oracle replay contract and the golden
  tolerance. Every function panics ("API sketch").
- `sys/ffi/dynlink` and `sys/ffi/internal/dl` (the Linux backend, in sys/ffi): prototype of a Linux backend for sys/ffi
  ("fake cgo": dynamic imports plus runtime/cgo's thread and TLS hooks in
  Go assembly, calls through runtime.cgocall), linux/amd64, `!cgo`. Its
  tests dlopen libvulkan.so.1 and call
  vkEnumerateInstanceExtensionProperties, then create an instance and a
  lavapipe device. Findings are in radui-go gfx/gpu/DESIGN.md.
- Machine note: I installed `mesa-vulkan-drivers` (lavapipe) here for the
  test; without it the Vulkan test stops after the loader calls (skip).
- Open items: Josh's answers to the open questions in both DESIGN.md
  files; arm64 fake cgo is not prototyped.

## Package policy (lead PM decisions, updated 2026-12-08 5:50 PM CST)

- **No removals.** Josh, 2026-12-08: "Don't get rid of unused things, this
  is supposed to be a library." Every package is kept and maintained. The
  former keep and freeze lists are one list now; nothing is frozen. Used
  packages (MentorSoft, RadTrace, radui) get attention first, then the rest
  at normal priority: audits, fuzzing and coverage include the formerly
  frozen packages. PR #8 (ntlm, md4, bloburl removal) was closed without
  merging; branch remove/v0.4.0-legacy is kept for the record. The tiered
  v0.4.0 removal proposal (38260d1) is withdrawn.
- **Browser project is an app need.** Josh, 2026-12-08: "We plan on a
  browser project so we need quite a few things on the library and ui
  front." Browser work may add packages and features; see "Browser
  readiness". Many formerly frozen packages are browser parts (WebRTC,
  av1/avif, matroska/mp4/ogg, webauthn/cose/cbor, script/js/ast, ocsp,
  http3/quic/qpack/hpack/altsvc/doh/httpcache, image/svg, web/*).
- **GPU renderer: reopened** for the browser (was deferred 2026-12-08 4:45
  PM CST). Josh: "GPU rendering all the way baby." See "Browser readiness".
- **What goes into the library (Josh, 2026-12-08 5:55 PM CST):** "For
  projects they should only add to the library what is useful. For the
  libraries themselves? They should be a wealth of tools."
  - App projects (MentorSoft, RadTrace, the browser, others) send PRs only
    for what they actually use; the Library Manager reviews them for that.
  - The library team may add new packages and features on its own
    initiative, to make radlib-go and radui-go a broad toolkit. Same rules
    as everything else: Go only, no cgo, stdlib plus radlib/radui; a short
    API sketch reviewed before the bulk of a new package; branch,
    independent review, merge; conformance tests where a standard exists.
  - Priority order still holds: work the apps need (browser Stage 1, fixes
    for used packages) comes before general toolkit growth.

## Browser readiness (2026-12-08 6:05 PM CST)

The browser is niton. Lead PM relayed Josh's direction on 2026-12-08: "We plan on a browser project so we need quite a few things on the library and ui front."

### Josh's decisions (2026-12-08, quoted)

1. **JavaScript:** "Write our own obviously." Own engine in Go, on `script/js/ast` once it passes its audit. Order: API sketch, parser and AST hardening, bytecode/interpreter, DOM bindings. Strictest review: test262 conformance, fuzzing, memory and CPU limits.
2. **Scope:** "Start simpler." Stage 1 only: HTML5 parser, DOM, CSS syntax, selectors and cascade, block and inline layout, text, forms, images. Flex, grid and video wait for Josh.
3. **Platforms:** "Cross platform, focus on MacOS/linux first, windows as a second class citizen." macOS and Linux first-class and tested on every change; Windows must build and work, polish later.
4. **Rendering:** "GPU rendering all the way baby." GPU is the product renderer: Metal on macOS, Vulkan on Linux (or one abstraction if the sketch argues for it); Windows later. The display list is the interface. A CPU path exists only as a headless test oracle. The GPU API sketch goes to an independent reviewer before code.

### Lead PM decisions for Josh (2026-12-08 9:10 PM CST)

5. **JS first-release scope:** ES2026, including explicit resource management (`using`). Stage 3 features (decorators, import defer, source phase imports) are out. Temporal and Intl (intl402) are out of the first release too, following "start simpler". Keep a clean hook so intl402 can later sit on radlib's unicode/intl packages.
6. **DOM wrapper slot:** yes. The DOM node types in radlib `web/dom` carry a JS wrapper slot (one wrapper per node, expandos kept, no realm-side map), as the js-ast strict review recommends.

7. **Vulkan loading on Linux (lead PM, 2026-12-08 9:21 PM CST; on Josh's morning list as an override option):** accept the purego-style "fake cgo" shim, on four conditions:
   1. It lives only inside sys/ffi, behind the same interface the darwin side uses. Nothing above sys/ffi knows how symbols are loaded.
   2. A `cgo` build variant: with CGO_ENABLED=1, real cgo replaces the shim. This is the escape hatch if a Go release breaks the runtime internals.
   3. Pin and test against the Go versions in go.mod, with a test that fails loudly on an unsupported Go version instead of crashing at run time.
   4. Dynamic glibc linkage is acceptable for GPU binaries, since libvulkan is dynamic anyway. Non-GPU radlib packages stay static and CGO-free, and this is documented.

8. **GPU working defaults (lead PM, 2026-12-08 9:26 PM CST; override options on Josh's morning list):**
   - The opt-in cgo variant of the shim is an accepted exception.
   - GPU binaries have no -race and are glibc only in v1; both are documented in the sys/ffi and renderer docs.
   - Minimums are Vulkan 1.3 (Mesa 22+) and macOS 13.
   - Testing is lavapipe in CI, plus Josh's scripted checks on real hardware at each milestone. Josh to say which hardware he has.
   - v1 text uses a grayscale coverage atlas with no hinting.

### Where things live (lead PM decision, 2026-12-08 6:10 PM CST)

niton has no session or PM yet. Under Josh's "wealth of tools" policy every reusable engine piece goes in the libraries; niton keeps only the browser app.
- **radlib-go:** origin, fetch/CORS/CSP, cookies and cache, web/html, web/dom, web/css (syntax, selectors, cascade), web/layout (block and inline first), display-list types and the CPU test oracle, the JS engine, the event loop, binding glue, sandbox, IPC.
- **radui-go:** the GPU renderer (Metal, Vulkan) that consumes the display list, the shell widgets, and an HTML/document view widget built on web/layout, so other apps can use the engine too.
- **niton (later):** browser shell, tabs, process model, profile and storage, settings, app wiring.
- The GPU de-risk comes first: pure-Go loading of libvulkan on Linux, and whether sys/ffi can be extended to linux/amd64 and linux/arm64.

### Build order (Stage 1)

Each new package: API sketch, independent review, then code; branch, review, merge.
1. **Now (no package decisions needed):** audits of `script/js/ast` and `web/html`/`web/css` (running); API sketches for the GPU renderer and display list, `web/fetch` with the origin type, and the JS engine (after the ast audit).
2. **Networking base:** origin type (S), Content-Encoding RoundTripper (S), `web/fetch` with CORS and mixed content (L), `web/csp` (M).
3. **Rendering base:** display list (M) with the CPU oracle; GPU renderer, Metal and Vulkan (XL).
4. **Engine (radlib-go):** web/dom with events and invalidation (L-XL), web/layout block and inline (L), then floats and positioning (L), forms (M); then the radui HTML/document view widget (M).
5. **JS track in parallel:** parser and AST hardening, then bytecode/interpreter, then DOM bindings.
6. **Images and shell:** ICO/BMP (S), incremental decode (M), address-bar completion and console widgets (S-M), rich clipboard (M).
7. **Later:** the six unreviewed WebRTC packages join the audit queue after Stage 1 packages; process split and sandbox (L-XL).


Draft for the niton browser. Read-only survey of radlib-go (main at 4d56e31) and radui-go (main at 3e89cc7), from package docs, README Testing rows, PLAN.md and the exported APIs. I ran the tests of the packages cited as evidence (see Notes). Status: **have** = usable now with conformance evidence; **partial**; **missing**. Sizes: S < 1k lines, M 1-5k, L 5-20k, XL > 20k. Stage 1 = static HTML/CSS/images browser; Stage 2 = flex, grid, tables and the rest of CSS layout; Stage 3 = media and WebRTC.

Overall: parsing, networking primitives, text shaping and 2D raster are in good shape and conformance-tested. The browser's own core is missing: no DOM with events or mutation tracking, no CSS layout engine, no Fetch layer, no JS engine, no process model. radui is a native-widget toolkit with a CPU framebuffer, not a page renderer.

### Gap tables (survey of radlib-go main 4d56e31 and radui-go main 3e89cc7)

#### Networking

| Item | Status | Where / evidence | Gap and size |
|---|---|---|---|
| WHATWG URL | have | `net/url` (parser, serializer, setters, `Params`, `Origin()`), `net/idna` (UTS #46), `net/punycode`. WPT `urltestdata`, setters, `toascii`; IdnaTestV2 (README Testing rows). Tests pass | None for the parser. Origin is only a serialized string (see Security) |
| HTTP/1.1, HTTP/2 | partial | Go `net/http` gives both (bundled h2, ALPN, per-host idle pool, `MaxConnsPerHost`, Happy Eyeballs, proxies). `net/hpack` exists but net/http does not use it | Needed on top: per-origin connection limits and coalescing rules, pool partitioned by top-level site, HSTS store, PAC/WPAD, auth prompts (`net/ntlm` covers NTLM only; Basic/Digest/Negotiate UI missing). Priorities: net/http does not expose h2 priority or the RFC 9218 `Priority` header, so real priorities need an own h2 client (L). M without priorities |
| HTTP/3, QUIC | partial | `net/quic` (RFC 9000/9001/9002 client on crypto/tls QUIC), `net/http3` (client; `Transport` is an `http.RoundTripper`, one conn per endpoint; `AltSvcTransport`), `net/qpack`, `net/altsvc`. Tested against aioquic incl. 15% loss (README). Tests pass | Clients only; QPACK static table only; push rejected. I found no 0-RTT, migration or datagram code. No in-process server, so hermetic coverage is low (README). Not tested against browsers' servers. M for 0-RTT, migration, QPACK dynamic table, datagrams |
| TLS | partial | Go `crypto/tls` (TLS 1.3, client ECH, tickets). `net/doh` returns ECH keys from HTTPS records | Browser layer: certificate-error model and interstitials, HSTS/preload, CT and revocation policy (none in Go), client-cert UI, pinning. S-M |
| Cookies | have | `net/cookiejar` (RFC 6265bis: SameSite, `__Host-`/`__Secure-`, CHIPS, eviction, save/load; `Context` for same-site, top-level nav, API access, third-party blocking) with `net/psl` (embedded list; used by the jar). http-state suite, 214 of 218 cases (README). Tests pass | Wiring only: caller must derive `Context` from an origin model that does not exist yet. Saved file is not encrypted. S |
| HTTP cache | partial | `net/httpcache` (RFC 9111 RoundTripper: validation, Vary, SWR, stale-if-error, Fetch cache modes, site partitioning, memory and disk stores with `MaxBytes` and LRU eviction). Unit tests only; README says no other cache was compared | No conformance suite, no cross-process locking for the disk store, no back/forward cache. M |
| CORS and Fetch semantics | missing | `web/cors` is a paused, untested draft held outside the repo (PLAN "Round 4: web platform"). Only origin check in tree: `net/websocket.SameOrigin`. Nothing for request modes, credentials mode, redirect modes, referrer policy | A `web/fetch` layer: Request/Response, modes (cors, no-cors, same-origin, navigate), credentials, redirects and tainting, preflight and its cache, Referrer-Policy, `Sec-Fetch-*`, ORB, COOP/COEP/CORP, streaming bodies, abort. L (web/cors alone is M). Depends on origin model, cookiejar, httpcache |
| WebSocket | have | `net/websocket` client and server, permessage-deflate. Autobahn sections 1-10, 12, 13 all OK (README, PLAN); client checked against uWebSockets. Tests pass. `net/sse` also have (undici cross-check) | WebSocket over h2/h3 (RFC 8441/9220) not done. The browser API object (events, bufferedAmount) comes with JS bindings |
| Compression | partial | gzip and deflate: Go stdlib. `compress/brotli`, `compress/zstd` both ways (702 reference streams; python brotli and zstandard decode our output). Tests pass | Nothing decodes `Content-Encoding` automatically: net/http handles gzip only and no RoundTripper in the tree handles `br` or `zstd`. Shared-dictionary brotli (`dcb`) unsupported (zstd `dcz` is). Needs a decoding RoundTripper, `Accept-Encoding` policy, bomb limits. S |
| MIME sniffing | have | `net/mimesniff` (WHATWG MIME Sniffing; MIME type parser). WPT MIME type tests. Tests pass | Wiring into navigation (`X-Content-Type-Options`, render-or-download). S |
| data: URLs | have | `net/dataurl`: WPT `data-urls.json` and `base64.json` in full. Tests pass. `net/bloburl` (blob: store; unit tests only) | `blob:` needs File API objects on top. S |
| DoH | have | `net/doh` (RFC 8484, TTL cache, A/AAAA/HTTPS records, `*net.Resolver` adapter) over `net/dnsmsg`. In-process server tests; live test only with `DOH_TEST_URL` | No automatic upgrade/fallback policy ("secure DNS" modes), no DoQ. S |

#### Parsing

| Item | Status | Where / evidence | Gap and size |
|---|---|---|---|
| HTML5 tokenizer and tree builder | have | `web/html`: all 7,042 html5lib tokenizer cases (4 lone-surrogate cases skipped), 82 encoding cases, all 1,967 WPT-maintained tree-construction cases (fragments, scripting on and off); `scripted_*.dat` skipped (need JS). Tests pass | Not implemented: declarative shadow roots, `<template for>`, sanitizer, `document.write`. Parse errors not reported. Parser reads a whole `io.Reader`; no incremental parse with script blocking. S-M |
| CSS syntax, selectors, cascade, media, properties | have | `web/css` (css-parsing-tests), `web/css/selector` (Selectors 4, Chrome oracle), `web/css/media` (250 queries vs Chrome), `web/css/property` (about 770 properties; WPT parsing 7,447/7,697; shorthand expansion 953/961 vs Chrome), `web/css/cascade` (origins, layers, var(), @property, logical props, nesting, HTML UA sheet; `getComputedStyle` oracle 7,403 values). Tests pass | Cascade defers `@container`, `@scope`, `@starting-style`, shadow DOM scoping, animation and transition (hooks only), an ancestor Bloom filter (StyleDocument about 125 us per element on a 3,000-rule sheet); `:has()` uncached. Used values that need layout are left to the `ComputeFunc` hook. No CSSOM objects. M |
| DOM | partial (parse tree only) | `web/html.Node` is a plain linked tree with `AppendChild`, `InsertBefore`, `RemoveChild`, `Clone`, `Attrib`, `SetAttrib`, `Text`. `image/svg.Element` is a read-only XML tree (accessors, no mutators). `selector.Element` is a read-only navigation interface (Parent, FirstChild, siblings, LocalName, Namespace, EachAttr, IsEmpty) with adapters for html.Node and svg.Element | No events (EventTarget, capture/bubble), no mutation notification or style invalidation, no live collections, MutationObserver, Range/Selection, shadow roots, custom elements, form-control state, `getElementById` index, document/window objects. Needs a DOM package that wraps or replaces `html.Node`. L-XL |

#### Layout

| Item | Status | Where / evidence | Gap and size |
|---|---|---|---|
| Block and inline | missing | No box tree, formatting contexts, margin collapsing or line boxes in either repo. Reusable: cascade for styles; radui `text.LayoutRich` (styled spans, wrapping, bidi, alignment, hit testing) for text inside a line | Box generation, anonymous boxes, BFC/IFC, inline-block, atomic inlines in line breaking, `white-space`, `vertical-align`, writing modes, replaced elements, overflow, hit testing. L. Depends on DOM, cascade, text |
| Floats, positioning | missing | None | Floats and clear, relative/absolute/fixed/sticky, stacking contexts. L. Depends on block and inline |
| Flex, grid, tables (Stage 2) | missing | `radui/widget` has `Flex` and `Grid`, but with its own constraints model for native widgets, not CSS semantics | Flex L, grid L, tables L. Do not reuse the widget versions |
| Text shaping | have | `font/shape` (HarfBuzz port: GSUB/GPOS, Arabic, Indic, Khmer, Myanmar, USE, Hangul, Thai): HarfBuzz's own suite, 5,252 of 5,288 cases identical; 1.3M random strings fuzzed. `font/sfnt` (glyf and CFF, 121 fonts vs fontTools/FreeType), `font/woff`, `font/color` (COLR v0/v1, CPAL, CBDT, sbix; 27 of 29 HarfBuzz paint traces identical) | README gaps: no variable fonts (default instance only), no CFF2, no AAT (`morx`, `kerx`), no `SVG ` glyphs, no Arabic PUA remap, no unsafe-to-break. `radui/text` exposes no OpenType feature controls (`font-feature-settings`, `font-variant-*`) or letter-spacing that I could find. Variable fonts L; CFF2 M; feature plumbing S |
| Bidi, line breaking, segmentation | have | `unicode/bidi` (BidiTest 770,241; BidiCharacterTest 91,707), `unicode/linebreak` (19,346), `unicode/segment` (grapheme 853, word 1,944, sentence 512), `unicode/norm`: Unicode 18 files, zero failures. Tests pass | Thai, Lao, Khmer, Myanmar break only at spaces and punctuation (no dictionary breaker). CSS `line-break`, `word-break`, `overflow-wrap` tailoring not done. M for a dictionary breaker |
| Font matching, fallback, system fonts | partial | `font/sysfont` (scans dirs; match by family, weight, slant; follows fontconfig and desktop settings on Linux since #347, branch v2-347-fontconfig-settings), radui `text.ScanFonts` catalog, `SystemFonts`, per-grapheme fallback over a font list, emoji font added | No CSS font matching (`font-stretch`, oblique angle, `unicode-range`), no `@font-face` loader (WOFF/WOFF2 decode exists), no coverage query to pick a fallback for a code point, generic families only sans and monospace. M |
| Hyphenation | have | `text/hyphen` (libhyphen port; 77 bundled languages): identical to libhyphen on 96,000 words per dictionary plus 20,000 random strings; TeX patterns checked against a direct Liang implementation. Tests pass | Not used by radui `text` (no import found). Needs a CSS `hyphens` hook in line breaking. S |

#### Painting and compositing

| Item | Status | Where / evidence | Gap and size |
|---|---|---|---|
| 2D rasterizer | have | `image/gfx`: premultiplied BGRA `Surface`; paths, analytic AA, strokes/dashes, linear/radial/conic gradients, patterns, AA path clips, layers with group opacity and all W3C blend modes, masks, blur, shadows, CSS filters, backdrop filter. Goldens from cairo (blend modes, gradients); fuzzed. Tests pass | CPU only and single-threaded (no goroutines in the package). No measured page-workload performance. `DrawImage` is bilinear only (no mipmaps, no `image-rendering`). M |
| radui `gfx.Canvas` and current rendering | have | `radui/gfx` aliases radlib `image/gfx`. `window` hands out a `*gfx.Surface` in device pixels (shm on Wayland, IOSurface on macOS); `widget.Root` lays out, keeps damage (up to 8 rects, buffer-age aware), repaints, presents with `PresentDamage` | Immediate-mode drawing through `Canvas`; all CPU, into a window-sized buffer |
| GPU code | missing | None in either repo. radui PLAN lists "GPU renderer: Vulkan on Linux, no cgo, then Metal" as unstarted; `Canvas` is the intended seam | Vulkan and Metal backends, shaders, glyph atlas, path tessellation. XL. Josh: GPU is the product renderer (see decisions). `sys/ffi` is darwin-only, so Vulkan on Linux without cgo needs a pure-Go way to load libvulkan: the main risk for the GPU sketch |
| Display-list interface | missing | No recording canvas or retained paint layers. Closest: `image/svg` render tree (plain data) and `gfx/pdfcanvas` (a `Canvas` that records into a PDF page) | A recording `Canvas`, replay, and a tile or layer cache; needed to split main-thread paint from raster and to send frames between processes. M. Depends on layout paint order |
| Images | partial | PNG, JPEG, GIF: stdlib. Animated GIF `image/gifanim` (equal to Pillow; Firefox quirks). APNG `image/apng` (equal to Pillow). `image/anim` (compositor). WebP incl. animation `image/webp` (pixel-equal to libwebp 1.6.0 on 347 files). AVIF incl. sequences `image/avif` (equal to libavif on 179 files) over `video/av1` (bit-exact with dav1d). SVG `image/svg` (experimental) | **No ICO or BMP decoder** (not in stdlib either). No JPEG XL, HEIC. Stdlib JPEG cannot decode arithmetic or 12-bit files. Only webp and avif register with `image.Decode`; animation uses separate APIs. No incremental decode for progressive display (decoders take a whole reader). SVG: no filters, no text, no SMIL; resvg 1,025 of 1,815; 100k elements take 2.5 s to parse. ICO+BMP S; incremental decode M; SVG filters+text M-L |
| Colour management | have | `image/icc` (LittleCMS 2 port; 22,326 transforms within 2e-4 of LittleCMS), `image/colorspace` (CSS Color 4 spaces, gamut mapping), CSS colour functions in `web/css` (8,381 inputs vs Chrome 158). Tests pass (icc was not run here) | No ICC v5, no named-colour profiles. `Surface` is sRGB 8-bit: no wide-gamut or HDR output, no display-profile lookup. Known diffs vs Chrome: rec2020 curve, a98 matrices. M |
| Scrolling and layers in radui | partial | `widget.ScrollView`, shared scroll state (overlay bars, wheel and touchpad glide), scroll-blit (copies the last frame's visible pixels, repaints the new strip), `widget.Layer` (menus, tooltips, dialogs; modal and overlay layers; popup windows). Tests pass | UI-toolkit layers, not compositor layers: no per-element cached surfaces, no transform/opacity layers, no async scrolling, scroll-blit is skipped at fractional offsets and under layers, no scroll anchoring or snap, no touch (README). A browser needs its own paint-layer tree. L |

#### Scripting

| Item | Status | Where / evidence | Gap and size |
|---|---|---|---|
| `script/js/ast` | partial | Syntax tree, tokens, scope and binding types, WTF-8 helpers; one test file (`wtf8_test.go`). Marked experimental. `script/js/DESIGN.md` is the design | Only the AST: no lexer, parser, compiler, VM, objects or built-ins. Nothing exercises the AST types beyond the WTF-8 tests |
| JS engine plan (PLAN.md "JavaScript engine (script/js), deferred to the end", "Stages and workers") | missing | Josh wants it last. Six stages, measured with test262 (fresh realm per test, strict and sloppy, pass rate per directory). 1 Parser (`script/js/parser`; ES2025 grammar, early errors, regex literals validated with `text/regex`, scope resolver; 99%+ of negative parse tests rejected, all positive tests parse). 2 Compiler and interpreter (bytecode stack machine, inline caches, generators and async as suspendable frames, classes, eval; language/ 90%+). 3 Object model (Value, UTF-16/ASCII/rope strings, shapes, realms, job queue, WeakRef on `weak.Pointer`; 90%+). 4 Built-ins in parallel: 4a Array, String, Number, Math, JSON (95%); 4b Promise, iterators, `using` (95%); 4c Map/Set, ArrayBuffer, TypedArrays, Atomics (90%); 4d RegExp on `text/regex`, Date, Proxy, Reflect (95%). 5 Modules, embedding API (Go host data on native classes for DOM nodes), Intl on `intl/` (module tests 95%, intl402 80%). 6 Hardening: test262 runner, sweep, performance, review. Stages 1 and 3 start together; 2 after the resolver works; 4a-4d after 2 and 3 | XL; the plan gives no line estimate and no performance target (an interpreter without a JIT will be slow on real sites). Inputs that exist: `text/regex` (ECMAScript, checked against V8 and JSC), `intl/*`, `unicode/norm` |
| DOM bindings, event loop | missing | Nothing; the plan's stage 5 only specifies host data on native classes | WebIDL bindings (generated L, or hand-written), HTML event loop (task queues, microtasks, timers, `requestAnimationFrame`, rendering opportunities, workers, `MessageChannel`), `window`, `document`, `location`, `history`, XHR/fetch objects, storage. XL. Depends on DOM, Fetch, engine |

#### Media (Stage 3, mark only)

| Item | Status | Where / evidence | Gap and size |
|---|---|---|---|
| Video codecs | partial | `video/av1` decoder only (bit-exact vs dav1d, no large-scale tile) | VP8, VP9, H.264, HEVC decoders do not exist (planned, not started). L each. No A/V sync or MSE |
| Containers | have | `media/mp4` (progressive, fragmented, CMAF), `media/matroska` (WebM, live), `media/ogg`: packets equal to ffprobe's | MP4 faststart rewrite and Matroska encryption not done. The shared `media` package has only an example test |
| Audio codecs | missing | No `audio/` directory. Opus decoder is a WIP outside the repo that does not build (SILK decode missing); AAC, Vorbis, FLAC, MP3, `audio/device` not started | Opus L, AAC L, Vorbis M, FLAC M, MP3 M, audio output M. Web Audio XL |
| WebRTC | partial (experimental) | `net/stun`, `turn`, `ice`, `dtls`, `srtp`, `rtp`, `rtcp`, `mdns`; all marked Experimental in their docs. Interop: Pion (turn, ice, dtls, srtp, rtcp), OpenSSL (dtls), RFC vectors (stun, srtp). `rtp` and `mdns` not checked against another implementation | `net/sctp` (draft does not build), `net/sdp`, `net/webrtc` (PeerConnection, data channels) not in the tree; no capture. M, M, L |

#### Shell UI in radui

| Item | Status | Where / evidence | Gap and size |
|---|---|---|---|
| Tabs | have | `widget.TabBar` (title, icon, close button, middle-click close, unsaved dot, shrink then scroll) and `widget.Tabs` (page switcher). Used by apps/notes. Tests pass | No drag-reorder or tear-off, no pinned or audible indicators. S-M |
| Address bar | partial | `widget.TextField` (one line: selection, undo, word moves, IME, clipboard, drop), `SearchField` (debounced `OnSearch`, clear button) | No completion: no suggestion popup or inline autocomplete in `widget`. Build on `Layer` plus a `List`. Security indicator and URL elision are app code. S-M |
| Rich text input and editing | partial | `widget.TextArea` (wrapping, per-paragraph layout cache, scroll, IME, spellcheck via `widget/spellcheck`), `RichText` (spans, links, selectable), `DocView`. The editing core `widget/editor.go` is an internal type, not a widget. `text/buffer` (radlib) is a piece-tree buffer with undo and multi-cursor | No `contenteditable`-style editing, and selection across layout boxes needs the layout engine's hit testing. L |
| IME | partial | Wayland text-input-v3 (preedit, commit, delete surrounding; nothing sent for password fields); macOS NSTextInputClient through `ffi.Stub` (hand-checked 2026-12-08: typing, dead keys, Character Viewer); Windows IMM32 (experimental, not inline). `window.IMEEvent`, `TextInputSpec`, widget `TextInputClient`. e2e tests with a fake input method need weston or sway (skipped here) | Web content needs a bridge from DOM focus to `TextInputSpec` (caret rect from layout, surrounding text, hints). macOS caret rect is a precomputed reply. S once layout exists |
| Context menus, popups | have | `MenuBar`/`MenuItem` (submenus, shortcuts), `EditMenu()` on text widgets, `widget.Layer`, `window.NewPopup` (xdg_popup on Wayland, borderless child windows on macOS), dropdowns, tooltips, `Dialog`, `Toast`; `window.PlacePopup` flips and slides | Menus are not native on macOS; macOS popups dismiss only on app focus loss; Weston ignores flip and slide. Web `<select>`, `title` tooltips and `<dialog>` need mapping. S |
| Downloads UI | missing | Parts: `ProgressBar`, `List`, `Table`, `Toast`, `Window.ShowFileDialog` (portal on Linux, AppKit on macOS), `sys/notify`, `sys/assoc` | Download panel, resumable manager, open-safely prompts. M (app code) |
| Devtools-lite | partial | `widget.Tree[N]` (virtualised, lazy), `Table`, `TextArea`, `SplitView`, `syntax` highlighting; a DOM tree viewer is straightforward | No console widget (log plus input line), no inspector overlay, no network panel. Needs DOM and a REPL. M |
| Accessibility | partial | `a11y` (roles, names, states, actions, values, text lines) with an AT-SPI adapter over D-Bus, checked with pyatspi against the real at-spi2 registry. `a11y/nsax_darwin.go` NSAccessibility adapter | Only Linux is verified. The macOS adapter is experimental and has not run with VoiceOver. No Windows UIA. Web content needs the a11y tree generated from layout (ARIA, text ranges, live regions). L |
| HiDPI and fractional scaling | have | Wayland `fractional-scale-v1` and viewporter, `ScaleEvent` (fractional, such as 1.5), device-pixel framebuffers, `Painter` scaling, glyph cache at quarter-pixel positions | Fractional scroll offsets disable scroll-blit. CSS pixel snapping rules for layout unwritten. S |
| Clipboard, drag and drop | partial | `Window.Clipboard()` and `SetClipboard(string)`, primary selection; DnD with MIME-typed payloads both ways on Wayland and macOS (`StartDrag(map[string][]byte)`, `DropEvent`) | Clipboard is text only: no HTML, image or custom types. No OLE drag and drop on Windows. M |
| Multiple windows | partial | `App.NewWindow` can be called repeatedly; `widget.Run(app, roots...)` drives one `Root` per window; popups are separate windows | No test or example opens two top-level windows that I could find. Dialogs are drawn inside the window (README). S-M |

#### Forms

| Item | Status | Where / evidence | Gap and size |
|---|---|---|---|
| Widgets for HTML controls | partial | text/search/password: `TextField`, `SearchField`, `NewPasswordField`; textarea: `TextArea`; checkbox: `Checkbox`; radio: `Radio`, `RadioGroup`; select: `Dropdown`; range: `Slider`; number: `SpinBox`; date: `DatePicker`, `Calendar`; color: `ColorButton`, `ColorPicker`; button: `Button`; progress: `ProgressBar`; details: `Expander`; file: `Window.ShowFileDialog` | Missing: `<meter>`, `<datalist>`, multi-select listbox (`List` may serve), time/month/week/datetime-local pickers, a file-input widget. Bigger gap: pages style controls with CSS (`appearance: none`, borders, `accent-color`, `::placeholder`), while these widgets take their look from design tokens. Plan: native widgets as replaced elements for `appearance: auto`, web-rendered controls for styled ones. Form state, constraint validation and submission need the DOM. M for adapters, L for web-rendered controls |

#### Security

| Item | Status | Where / evidence | Gap and size |
|---|---|---|---|
| Origin model | partial | `url.URL.Origin()` returns a serialization. `net/psl` gives registrable domains; `cookiejar.Context` takes same-site flags; `websocket.SameOrigin` compares Origin and Host | No `Origin` type (tuple or opaque), no same-origin or same-site comparison, no origins for blob, about:blank, srcdoc or sandboxed frames, no site-isolation key, no COOP/COEP/CORP. S for the type, M for the headers. Fetch depends on it |
| CSP | missing | `web/csp` is not in the tree; PLAN lists it as paused (CSP3, spec source webappsec-csp.bs) | CSP3 parser and matcher (sources, nonces, hashes, `strict-dynamic`, reporting); Trusted Types separately. M. Depends on Fetch hooks and HTML parser integration |
| SRI | have | `web/sri` (parse, strongest-algorithm check, streaming `Verifier`, `Sum`); spec examples and 12 values checked against Chrome 158; fuzzed. Tests pass | Integrity-Policy header deferred. S |
| Mixed content | missing | No code | Blockable classification, upgrade-insecure-requests, secure-context determination. S-M, inside Fetch. Depends on origin model |
| Sandboxing, process isolation | missing | Nothing. Helpers: `sys/dbus` (fd passing), `sys/memfd` (shared memory, Linux), `app/instance` (single-instance messaging, not general IPC), `sys/ffi` (libc calls without cgo; no seccomp, Landlock or macOS sandbox bindings exist) | Realistic model: browser process (UI, network, storage) plus renderer processes (parse, layout, JS) over Unix-socket IPC with fd passing and shared-memory frames or display lists. Needs an IPC schema (protobuf/gRPC are on hold in PLAN), a sandbox helper over `sys/ffi`, a broker for file and network access, site-per-process routing, crash handling. L-XL. Depends on the display list |
| Safe browsing | missing (low priority) | None | Hash-prefix list check and download warnings. M |

#### Notes

- Stubs and thin packages: `script/js` is `ast` plus DESIGN.md only. The shared `media` package has only an example test. `net/bloburl`, `net/altsvc`, `net/punycode` are unit-tested only, with no outside implementation compared. `image/svg` is experimental (no text, no filters), so SVG text in pages will not render.
- Not in the tree, contrary to what a browser plan might assume: `web/cors`, `web/csp`, `audio/*`, `video/vp8`, `video/vp9`, `video/h264`, `net/sctp`, `net/sdp`, `net/webrtc`, ICO and BMP decoders. PLAN says each is a draft held outside the repo or planned.
- Tests I ran, all passing: `web/html`, `web/css/{cascade,media,property,selector}`, `web/sri`, `net/{url,cookiejar,mimesniff,dataurl,psl,httpcache,websocket,http3,quic,doh,idna}`, `compress/{brotli,zstd}`, `unicode/{bidi,linebreak,norm,segment,width}`, `image/{gfx,svg}`, `font/sysfont`, `text/hyphen`; radui `text`, `gfx`, `a11y`, `widget`, `window`, `widget/pdfexport`. Many cited suites (html5lib, WPT, Autobahn, aioquic, resvg, Chrome oracles) need outside corpora or tools, so their numbers come from the README and package docs, not from my run. radui e2e tests (IME, popups, clipboard, damage) need headless Weston or sway, absent here, so they did not run.
- `web/css` `TestLinearBlocks` failed once when run in parallel with the other packages (several parses took 4-6 s against a 3 s wall-clock limit) and passed alone in 6 s. It is a timing test that is flaky under load.
- radui doc drift: the `window` package comment says only Wayland and macOS exist and other platforms get `ErrUnsupported`, but the repo has an experimental Windows backend (`win32_windows.go`, `desktop_windows.go`). The README's macOS known-gaps line "Accessibility is not done yet" is stale, since `a11y/nsax_darwin.go` exists (unreviewed, never run on a Mac).
- `radui/text` has no font fallback by script or language and no OpenType feature controls. Both matter for CJK and `font-variant-*`. `text/hyphen` is not used by radui.
- `html.Node` is mutable but silent: nothing tells the cascade, layout or a11y about a change, and the tree is not goroutine-safe. Plan a DOM package that owns mutation, invalidation and events early, because the cascade, selector `Context` hooks (`:hover`, `:focus`) and the JS bindings all hang off it.
- Suggested order: origin model, then Fetch (with cors, cookies, cache, compression, MIME sniffing, CSP hooks), DOM, layout, display list and paint, scripting, process split. Stage 1 can render static pages without JS. Tabs, address bar and form-control adapters can proceed in parallel because radui already supplies the widgets.
- The JS engine sits on the critical path for real sites and the PLAN defers it to the end. I rate it XL because the plan gives no line estimate.

## Toolkit roadmap (Library Manager, 2026-12-08 6:00 PM CST)

Josh: "the libraries themselves ... should be a wealth of tools." These are
candidates, picked by the Library Manager; browser Stage 1 work comes first
and these fill the remaining threads. Every one gets an API sketch reviewed
first, then branch, independent review, merge, conformance tests where a
standard exists and fuzzing where input is untrusted. Sizes: S under 1k
lines, M 1-5k, L 5-20k. Nothing here duplicates a package that exists;
browser parts live in "Browser readiness".

**Terminal (RadTerm fold-in candidate)**
- term/vt: VT100/xterm escape parser and screen model (scrollback, SGR, OSC 8, mouse modes). L.
- sys/pty: pseudo-terminals on Linux and macOS, ConPTY on Windows. M.
- term/terminfo: read compiled terminfo entries and expand capabilities. S.
- radui widget/terminal: terminal view on term/vt with selection and IME. M.

**Networking (gurl fold-in candidate)**
- net/socks: SOCKS4a/5 client dialer and server, with auth. S.
- net/netrc: .netrc parsing and lookup. S.
- net/ftp: FTP/FTPS client (passive, EPSV, MLSD, resume). M.
- net/imap: IMAP4rev2 client with IDLE. M.
- net/mqtt: MQTT 5 client. M.
- net/webdav: WebDAV client and server handler. M.
- net/ntp: SNTP client. S.

**Encoding and data**
- encoding/protobuf: protobuf wire format, reflection-based marshal from struct tags, no codegen. M.
- encoding/msgpack: MessagePack. S.
- encoding/jsonc: JSON with comments and trailing commas (JSON5 subset). S.
- encoding/jsonpointer and encoding/jsonpatch: RFC 6901, 6902 and 7396 merge patch. S.
- encoding/jsonschema: JSON Schema 2020-12 validator (official test suite). M.
- encoding/vcard and encoding/ical: RFC 6350 and RFC 5545 with recurrence expansion (radlink fold-in). M.
- encoding/bencode: S.
- doc/email: RFC 5322 and MIME parse and build (multipart, encoded words, attachments). M.

**Text**
- text/fuzzy: fuzzy matching and ranking for pickers (radlux fold-in). S. Core done (experimental); left: extended syntax, `WithinDistance`.
- text/diff: Myers and patience diff, unified patches, apply. M.
- text/calc: expression evaluator with units and big decimals (radlux fold-in). M.
- text/glob: gitignore and doublestar path matching. S.
- text/semver: semantic versions and ranges. S.
- text/translit: Unicode to ASCII transliteration and slugs (CLDR transforms subset). M.

**Images**
- image/tiff: TIFF read and write (strips, tiles, LZW, Deflate, PackBits, CCITT G3/G4, which suits scanned drawings). M.
- image/bmp and image/ico: BMP and ICO/CUR read and write. S.
- image/jxl: JPEG XL decoder. L.
- image/resize: high-quality resampling (Lanczos, Mitchell), gamma-correct. M.
- image/quantize: palette quantization and dithering. S.
- image/blurhash: S.

**Crypto**
- crypto/argon2 and crypto/bcrypt: password hashing (RFC 9106). S.
- crypto/otp: HOTP and TOTP (RFC 4226, 6238). S.
- crypto/age: age file encryption (X25519, scrypt recipients). M.

**Storage and data structures**
- storage/btree: in-memory B-tree with ordered iteration. S.
- storage/lru: size-bounded LRU and ARC caches. S.
  - Before lru leaves Experimental: compare hit ratios with hashicorp/golang-lru's ARC and libCacheSim's S3-FIFO on recorded traces (REVIEW-1 nit, 2026-12-17).
- storage/bloom: Bloom and cuckoo filters. S.
- storage/wal: append-only log with checksums and recovery. M.

**Math and geometry**
- math/geom: 2D vectors, Bezier ops, polygon booleans and offsetting (useful to cad/cleanup). M.
- math/spatial: R-tree and k-d tree indexes. M.
- math/decimal: arbitrary-precision decimal arithmetic. M.
- math/stats: descriptive stats, histograms, quantile sketches. S.

**System**
- sys/sandbox: Landlock and seccomp on Linux, sandbox profiles on macOS (also a browser need). M.
- sys/proc: process list and info, cross-platform. S.
- sys/usb and sys/hid: USB and HID device enumeration and I/O without cgo. M.

**radui widgets**
- widget/tree: tree view with lazy children and keyboard navigation. M.
- widget/chart: line, bar and scatter charts on gfx.Canvas. M.
- widget/codeedit: code editor on TextArea and text/highlight (gutter, folding, multi-cursor). M.
- widget/terminal: see Terminal.

## Package usage (2026-12-08 4:05 PM CST, from `go list -deps` on linux, windows, darwin)

Effort goes to used packages first (lead PM, 2026-12-08). Recompute with
`go list -deps ./...` in each app when they change.

- **MentorSoft (39):** doc/markdown, encoding/desktopentry, font/{color,sfnt,shape,sysfont},
  image/{colorspace,gfx}, intl/{datetime,locale,number,plural}, sys/{assoc,dbus,dirs,ffi,memfd,objc,portal,serial,win32},
  unicode/{bidi,linebreak,norm,segment,width}; radui-go a11y, gfx, platform/{darwin,wayland,wayland/xkb,wayland/xkb/compose},
  text, widget, window.
- **RadTrace (16):** cad/{cleanup,drawing,dxf}, doc/pdf, font/{outlinetext,sfnt,shape,sysfont},
  image/{exif,jpegmeta}, text/textenc, unicode/{bidi,norm,segment}.
- **radui-go notes app / toolkit only:** app/{instance,pack}, archive/squashfs, compress/zstd, encoding/{plist,toml},
  hash/xxhash, image/{anim,webp}, sys/{fswatch,notify,tray}, text/{buffer,fts,highlight(+grammars,themes),regex,spell};
  radui-go gfx/pdfcanvas, widget/{icon,pdfexport,spellcheck,syntax}.
- **Library-internal only** (imported by other radlib packages, not reached from any app): archive/{extract,sevenzip,zipx},
  auth/{jose,oauth2}, compress/{bcj,brotli,bsdiff,bzip2,deflate64,lz4,lzma,ppmd,xz}, crypto/{blake2b,chacha20poly1305,cose,md4,minisign,pkcs8,scrypt},
  doc/docx, encoding/cbor, image/{iptc,xmp}, intl/list, media, net/{altsvc,dataurl,dnsmsg,hpack,idna,mdns,mimesniff,psl,punycode,qpack,quic,stun,turn,url},
  text/hyphen, video/av1, web/{css,css/cascade,css/media,css/property,css/selector,html}.
- **Unused (57):** app/update, auth/{jwt,oidc,webauthn}, compress/snappy, crypto/{ocsp,pkcs12}, doc/{epub,odf,rtf,xlsx},
  encoding/{ini,sqlite,yaml}, font/woff, image/{apng,avif,gifanim,icc,meta,qr,sixel,svg}, intl/{collate,displaynames,duration,message,reltime},
  media/{matroska,mp4,ogg}, net/{bloburl,cookiejar,doh,dtls,http3,httpcache,ice,ntlm,rtcp,rtp,sftp,srtp,sse,ssh,websocket},
  script/js/ast, storage/kv, sys/{autostart,hotkey,idle,keyring,netmon,power}, text/{intern,hyphen/patterns}, web/sri.

## Audit: unicode and intl (2026-12-08 4:55 PM CST, branch au/unicode-intl)

Scope: unicode/{bidi,linebreak,norm,segment,width} and intl/{datetime,locale,number,plural}, the packages MentorSoft uses for text and locale. Not merged: Library Manager reviews the branch.

**Data versions and conformance (after this branch).**

| Package | Data | Conformance run by the tests | Result |
|---|---|---|---|
| unicode/bidi | Unicode 18.0.0 (was 17) | BidiTest 770,241 cases; BidiCharacterTest 91,707 | 0 failures |
| unicode/linebreak | Unicode 18.0.0 | LineBreakTest 19,346 | 0 failures |
| unicode/norm | Unicode 18.0.0 | NormalizationTest 403,420 checks | 0 failures |
| unicode/segment | Unicode 18.0.0 | GraphemeBreakTest 853, WordBreakTest 1,944, SentenceBreakTest 512 | 0 failures |
| unicode/width | Unicode 18.0.0 | No official file exists for widths. New test: Rune against all 357,226 EastAsianWidth.txt code points (Wide/Fullwidth are 2 except 7 Mn marks; the rest at most 1) | 0 failures |
| intl/plural | CLDR 48.2 | All 15,041 CLDR samples select their own category; 18,063 Node 22 (ICU 78.3) cases, 81 `und` skipped | 0 mismatches |
| intl/locale | CLDR 48.2 | 14,929 Node tags (7 known data differences and 5 minimize quirks not compared; 22 minimize results accepted as equivalent) | 0 mismatches |
| intl/number | CLDR 48.2 | 68,412 formats (60 skipped), 51,792 ranges (54 skipped) against Node 22 | 0 failures |
| intl/datetime | CLDR 48.2 | 29,823 + 8,687 + 3,198 resolvedOptions, 96,353 range cases; 7 and 3 known differences not compared | 0 failures |

The intl packages are checked against Node 22 (ICU 78.3), not against CLDR's own test data, except plural's samples. README Testing rows overstated: they gave golden-file line counts (14,442 locale tags, 18,144 plural, 68,472 number, 51,846 ranges) where the tests compare fewer, did not count datetime ranges, said "Unicode 17", and had no unicode/width row. Fixed; the tests now log how many cases they skip.

**Newer releases.** Unicode 18.0.0 is out (data files dated 2026-02 to 2026-08, in the unicodetools mirror that internal/ucd/fetch.sh uses; unicode.org itself is blocked from this machine, 403 at the proxy). CLDR 49.0.0 is out (cldr-json tag 49.0.0; no 49.x or 50 tag exists yet). No Node, Bun or other ICU newer than 78.3 / CLDR 48.0 exists here (Node 26.14 and 27 alpha both ship ICU 78.3).

**Update made: Unicode 18.0.0 for the five unicode packages.** `internal/ucd/fetch.sh DIR 18.0.0`, then each package's own gen.go (checked first: regenerating the five unicode packages with 17.0.0 reproduced their committed tables byte for byte; the same exact reproduction held later for text/regex, net/idna and font/shape). Test files replaced with the 18.0.0 ones. The new data alone failed 9 LineBreakTest and 10 GraphemeBreakTest cases; both are rule changes, taken from the unicodetools Segmenter-18.0.0.txt (diff against 17.0.0 shows only these three rule lines):
- UAX #29 GB9c: was `Consonant [Extend Linker]* Linker [Extend Linker]* x Consonant`, is now `Linker Extend* x Consonant` (no leading consonant; Linker no longer counts as an Extend between). segment.go:94.
- UAX #14 LB12a: `[^SP BA HY HH] x GL` is now `[^SP HY HH] x GL` (BA breaks before GL no longer suppressed). linebreak.go:172.
- UAX #9: no rule change in the test data; bidi tests pass with the new tables.

What changed in the data for these packages: 13,007 newly assigned code points (mostly Lo: 12,334, including the new range 3D000..3FC3F, 18E00..19191 and 12550..12686; also 323 Nl, 93 So, 83 Ll, 63 Lm, 45 Sm, 31 Mn). East Asian Width: the new characters only, no existing character changed. Line_Break: 24 existing characters changed: U+00AD BA->HH, U+2012 and U+2013 HH->BA, U+00B7 and U+0387 now IS, U+FE51 ID->CL, U+1F7DB and U+1F7F1..1F7FF ID->AL, U+1FAF9..1FAFA ID->EB. Bidi_Class: U+1B3A, U+1B3C, U+1B42 (Balinese vowel signs) NSM->L; BidiBrackets gains U+2E62/U+2E63 (parenthesis with middle ring). Grapheme/Word/Sentence_Break: new characters only; Indic_Conjunct_Break is the input to the GB9c change. Normalization: new compositions are in the tables (961 composites, unchanged count; 18,500 bytes of decompositions, was 18,265).

Also regenerated at 18.0.0: text/regex, net/idna (IdnaTestV2 18: 6,396 lines, 0 failures) and font/shape, so all of radlib is on one Unicode version. fetch.sh now needs a version and reads a pinned unicodetools commit (final-18.0-20260916, e1521a0); every gen.go takes -version. The width.go doc comment's go-runewidth/glibc comparison was measured at Unicode 17 and is marked so.

**CLDR not updated.** CLDR 49.0.0 is fetchable and the plural generator reproduces the committed 48.2 data exactly, but the intl tests compare with Node 22 (ICU 78.3, CLDR 48), which cannot be regenerated on a newer ICU here. Trial in a scratch copy: plural data from CLDR 49 changes cardinal fr, gl, vi (+tg new) and ordinal af, bg, es (+tg new); TestAgainstICU then fails for af/bg/es ordinals (for example es ordinal 1 is `other` in 48, `one` in 49), as expected, with nothing to check the 49 values against but the CLDR samples. A full update needs the other generators (locale, number, datetime, ...) run on 49, new goldens from a newer ICU (Node with ICU 79 or later), and a decision on the other intl packages that share the data (list, reltime, collate, displaynames, duration, message). Not done: tables not hand-edited. The CLDR 49 likelySubtags also changed (about 9 entries changed, many added).

**Bugs found and fixed (all with tests).**
1. unicode/segment/segment.go:330 (v0.3.2), `lowerFollows`: SB8 lookahead ran at every position after an ATerm, so `"a." + ")"*N + "a"` was quadratic (N = 20,000: 1 s; 80,000: 18 s; same with spaces). Now cached until the deciding code point (segment.go:335). Test TestSentenceLinear.
2. unicode/bidi/resolve.go:177 `Result.LineLevels` (with bidi.go:643 `make([]uint8, end-start)`): `LineLevels(Len(), Len())` on a multi-paragraph text, `LineLevels(2, 1)`, `LineLevels(99, 100)` panicked with makeslice, `LineLevels(-1, 2)` with slice bounds. Empty or out-of-range lines now return empty results. Test TestLineRanges. `Level(i)` and `Offset(i)` still panic out of range (plain indexing).
3. intl/plural/plural.go:398 `lookup`: `Cardinal("EN")`, `Cardinal("En-US")`, and deprecated codes (`iw`, `ji`, `mo`, `sh`) fell back to root, so every number was `other`; Intl.PluralRules resolves them to en, he, yi, ro, sr. Tags matching nothing as written are now canonicalized with intl/locale and retried. intl/number and intl/datetime already handle these. Test TestLocaleForms. (`in` -> id and `jw` -> jv were `other` in both because those languages have no rules.)

**Checked, no bug found.** Invalid UTF-8 (each bad byte is one code point of class ON/Other, norm copies it through as a non-composing starter, width counts 1), empty input in every package, and linear time over 70 adversarial inputs at 20k and 80k code points for linebreak, graphemes, words, sentences, NFC/NFD/NFKC/IsNormal, width and bidi (isolates, FSI nesting, embeddings, brackets, long paragraph lists; bidi.Resolve of 800k one-character paragraphs takes about 1 s, dominated by one allocation set per paragraph). 300,000 random strings built from tricky code points held these properties: segments tile the input, break offsets increase and end at len, normalization is idempotent, `IsNormal` agrees with `String`, NFC(NFD(x)) = NFC(x) and the other equivalences, Append and Bytes agree with String, VisualRuns cover each byte of the first paragraph once. The existing fuzz targets ran 12 s each (number x2, datetime x3, bidi, linebreak, segment, norm) with no finding. Bidi paragraph APIs: per-paragraph Auto direction, forced direction, empty text and a trailing separator behave as documented.

**Notes for later.** intl/locale resolves some deprecated and case-varied tags only via Canonical; plural was the one place that skipped it. width.Cluster gives a lone regional indicator width 1 (documented: a flag takes 2). norm.Form.Bytes and IsNormal copy the whole input to a string first (speed only).

### Release-note draft: Unicode 18.0.0 (2026-12-08)

All Unicode tables (unicode/*, text/regex, net/idna, font/shape) move from 17.0.0 to 18.0.0. 13,007 code points are newly assigned; they get their properties, nothing else about them is special.

**Line breaking changes for existing text (apps may see different line breaks).** 24 assigned code points change Line_Break class:
- U+00AD SOFT HYPHEN: BA to HH.
- U+2012 FIGURE DASH and U+2013 EN DASH: HH to BA.
- U+00B7 MIDDLE DOT and U+0387 GREEK ANO TELEIA: now IS (were AI and AL).
- U+FE51 SMALL IDEOGRAPHIC COMMA: ID to CL.
- U+1F7DB and U+1F7F1..U+1F7FF: ID to AL. U+1FAF9..U+1FAFA: ID to EB.
Rule LB12a changed too: a break before GL is now suppressed after BA (it was only after SP, HY and HH), so text with a BA character (for example a tab-like space or en-quad class) before a no-break space or similar GL character no longer breaks there. Text using these characters can wrap at different places than with v0.3.x.

**Grapheme clusters.** Rule GB9c is now `Linker x Extend* x Consonant`: Indic conjuncts join without needing a consonant before the virama. A virama (or Balinese adeg adeg, Vedic jihvamuliya/upadhmaniya, Zanabazar cluster-initial ra and similar linkers) followed by a consonant is now one cluster, so grapheme counts, cursor movement and width.String change for such text (for example `a` + U+094D + U+0924 was 2 clusters, is 1). Linker characters between a consonant and the next are no longer treated as extenders.

**Bidi_Class.** U+1B3A, U+1B3C and U+1B42 (Balinese vowel signs) change from NSM to L; text containing them next to right-to-left runs can resolve to different levels. New bracket pair U+2E62/U+2E63. UAX #9 itself has no rule change.

**Other.** East Asian Width changes only for new characters (no existing character changes width). Normalization gains the compositions of new characters; existing text is unaffected. IDNA: new characters are mapped or valid per IdnaMappingTable 18. Not changed: CLDR stays at 48.2 (CLDR 49 needs ICU 79 references first, see above).

**regex, shape and bidi data.**
- text/regex, existing characters: U+0B83 gains Knda, Mlym, Taml and Telu in Script_Extensions, so `\p{scx=Kannada}` now matches it. U+1CF5 and U+1CF6 lose Deva. Changes_When_Uppercased, Changes_When_Titlecased and Changes_When_Casemapped are newly set for U+0277, U+027C, U+AB4B and U+AB4C. Diacritic is newly set for U+0656, U+06E2 and U+08D3. Everything else is new characters.
- font/shape: only newly assigned characters change; 31 new Mn marks and 12,334 Lo characters now shape as assigned instead of Cn.
- bidi: a new Bidi_Mirroring_Glyph pair, U+221D to U+1DB10 (and U+1DB10 back). It affects `bidi.Mirror` and shaping. The other new mirror pairs (U+2E62/U+2E63, U+1DB03/U+1DB04 and more) are for new characters.
- Regenerating with the pinned 17.0.0 files reproduced the committed tables exactly for all eight packages: the five unicode packages, and text/regex, net/idna and font/shape.

## JS engine performance goal (Josh, 2026-12-08 10:50 PM CST)

Goal: with the JIT off, script/js runs within 3x of Node.js on four standard benchmarks (candidates: Richards, DeltaBlue, Splay, a RegExp or string-heavy suite such as one from Octane or SunSpider; pick the four when the engine can run them). It is secondary to spec conformance: test262 pass rate comes first, and no speed trick may trade away correctness. Open: Josh can change the 3x figure or the benchmark set. Measure Node with `--jitless` for a fair baseline. Record results in script/js/DESIGN.md.

## app/build: pure-Go build orchestrator (built 2026-12-08 11:15 PM CST, branch be/app-build, awaiting review)

Josh (2026-12-08 10:55 PM CST): "just orchestrate the build, sort of replace a makefile with it". Built as `app/build` (experimental), about 2,400 lines including doc comments, plus 900 of tests:
- A project's `build.go` (`//go:build ignore`) calls `build.New(nil)`, describes steps, then `b.Main()`; run with `go run build.go [flags] [step...]`. Flags: `-Dname=value` (typed options `b.String/Bool/Int`, returned at once), `-j N`, `-n` dry run, `-f` ignore cache, `-v` print commands, `-l` list.
- Step graph with `DependOn`, parallel execution with cancellation on failure, cycle detection, line-prefixed output while steps overlap. `Task` interface: `*Step`, `*Exe`, or any user type embedding `*Step`.
- Cache: steps that declare `Inputs` (globs with `**`) or `Key` are skipped while the hash of their key strings, input files and dependency outputs matches and their `Outputs` exist (`.build-cache/keys`). go steps rely on the go tool's own cache.
- Steps: `Exe` (target matrix, `CGO_ENABLED=0`, `-trimpath` by default, outputs `dist/bin/OS-ARCH/name`), `Test`, `Vet` (per target), `Generate`, `Fmt` (go/format, check or write), `Cmd`, `Group`; `AppImage` (runtime from RuntimeDir or downloaded once), `Flatpak`, `MacApp` (universal when several darwin targets) via app/pack; `Archive` (tar.gz, zip for Windows, SOURCE_DATE_EPOCH); `Checksums` (SHA256SUMS), `Sign` (minisign `.minisig`), `Publish` (Forgejo/Gitea release create + asset replace).
- Verified: unit tests for graph/cache/options; real go builds, archives and packaging on a scratch module; signatures verify with crypto/minisign. Publish only against a fake server written from the Gitea/Forgejo API docs (hence experimental).
- Dogfood: radui-go branch be/build-go adds a root build.go replacing apps/notes/pack (`check`, `package`, `publish`); `package` builds all of Notes' formats in 32 s cold, 1 s when cached. Found and fixed one API trap (`b.Exe(...).Describe(...)` returned *Step). Josh (2026-12-08 11:12 PM CST) wants the main dogfood to be the new git.radon.win/radon/notepad repo; its build.go follows once its app code exists. Merge radlib be/app-build before radui be/build-go (it pins the branch commit).
- Not built (later, if wanted): `-watch` mode on sys/fswatch, a CI workflow generator (Forgejo/GitHub Actions running `go run build.go check`), GitHub release upload, a zip step for .app bundles (for app/update), per-target `-Dtarget` filtering.

- v2 (2026-12-08 11:58 PM CST, Josh approved the coordinator's list after dogfooding; branch be/app-build-v2; MERGED to main bf24f81 on 2026-12-09 12:05 AM CST after review, branch deleted; reviewer added a release guard (dc7a46c: `release` fails for a git-describe version of an untagged or modified tree unless -Dversion is given or Release.Tag does not contain the version) and `AppSpec.AppImage`; radui-go 83ccec6 and notepad 209c5d1 merged and pin dc7a46c; not tagged, belongs in v0.5.0 because it breaks the v0.4.0 app/build API; open: neither build.go sets RuntimeSHA256, `release` never run against the real server): `Builder.App(&AppSpec{...})` sets up check, build (dist/EXE), binaries, icons (drawn from `Icon func(int) image.Image`), macapp, appimage, flatpak, archives, checksums, package, and with `Release` sign + release; a build.go is ~10 lines plus metadata. `Exe` returns `*Step` (`Step.Binary`, `Step.Targets`); `Exe` type and `Task` interface removed. `Builder.Version` (-Dversion, else git describe, built-in option) and `Builder.SourceDate` (SOURCE_DATE_EPOCH, else last commit) fill package versions, release dates, archive and AppImage file times. Quiet output by default: logs kept and shown only on failure, a line per finished step with time, live lines for running steps on a terminal (not Windows), summary with the slowest steps; `-v` streams; `Run.Printf` for step results. Ported: notepad branch be/build-v2, radui-go branch be/build-v2 (moves apps/notes/internal/brand to apps/notes/brand). Merge radlib first, then re-pin those two to main.
- Not built: watch mode, plugins, a standalone command (Josh/coordinator: `go run build.go` is the point); zipping the .app for release upload.

## GPU: permanent loader plan (2026-12-09, revised 6:10 AM CST after review)

**For Josh, in ten lines.**
1. The Linux shim works but rests on runtime internals Go does not promise. These are the overridden `_cgo_*` hooks and the `g.stack.hi` offset. The shim also cannot share a binary with purego.
2. Permanent fix: **E, a guest loader.** Our static, CGO-free Go binary runs the system's own ld.so on threads we create. Only glibc's own threads ever run C.
3. E uses no cgo and no runtime linknames. A throwaway spike ran lavapipe this way on Go 1.24 and 1.27 (no Vulkan WSI).
4. Price: each call crosses threads (2-20 µs), so the renderer must batch calls. Refusing batching rules out both E and D3.
5. **End state: D3.** E runs inside a separate GPU process; the app process holds no driver code.
6. D3 keeps the signal, setuid, stack and two-glibc hazards out of the app and gives crash isolation. A shared-memfd futex costs about the same across processes.
7. In-process E stays as a configuration for tests and CI only. The call ABI is the same, so switching is configuration.
8. Effort is 4-6 person-months, with medium-high risk. NixOS, Guix, musl, arm64, Flatpak, Snap and NVIDIA must each be tested.
9. Upstream Go (#81450, "cgo without a C toolchain") is active. We take part but do not wait. Talking to the GPU kernel drivers directly (B) costs several person-years and leaves NVIDIA out.
10. Shim removal: about Aug 2027 at the earliest and Dec 2027 at the latest, if GPU work resumes 2027-01-11. You decide six things (end of this section).

Naming: options A-E; milestones M0-M5.
- A: our own ELF loader (A1 is a full ld.so, A2 is our own libc).
- B: the kernel directly. C: upstream Go.
- D: hybrids; D3 is the GPU process.
- E: the guest loader. "E in-process" is the test configuration; D3 is E in a separate process.

Studied: radlib-go `sketch/displaylist` (ffdbf1a) `sys/ffi/dynlink` and `sys/ffi/internal/dl` (the Linux backend, in sys/ffi), and radui-go `gfx/gpu/DESIGN.md`. Nothing was pushed. Document only, while GPU work is paused.

### What the shim depends on (checked in the Go 1.24.7 and 1.27.5 sources)
- **Kept for purego,** marked "Do not remove or change the type signature. See go.dev/issue/67401": `runtime.iscgo`, `set_crosscall2`, `cgocall`, `_cgo_setenv`, `_cgo_unsetenv`. Go 1.27 adds `cgocallback` and `load_g`.
- **Promised by nothing:** overriding `_cgo_init`, `_cgo_thread_start`, `_cgo_notify_runtime_init_done` and `_cgo_pthread_key_created` with assembly DATA; the hard-coded `g->stack.hi` offset and the `ThreadStart` layout.
- **Conflicts with purego:** two fake-cgo shims in one binary fail to link ("duplicated definition of symbol _cgo_init", github.com/dvoyni/cog/issues/1073).
- **-race needs cgo on Linux** in every version ("-race requires cgo" on 1.24.7 and 1.27.5). GPU race runs therefore use the cgo variant under every option, unless pure-Go race (golang/go#76786, reopened in 2026) lands.
- **`//go:cgo_import_dynamic`:** the compiler accepts it outside cgo, but the Go team calls user use unsupported (#61220) and "only used by cgo" (#39257).

### A. Our own ELF loader: rejected
- **A1, load glibc ourselves:** this is writing ld.so. Measured here on glibc 2.39 and Mesa 25.2:
  - `libc.so.6` imports 17 `GLIBC_PRIVATE` symbols from ld.so (`_rtld_global`, `_dl_allocate_tls`, ...), and their layout changes between glibc releases.
  - libc has 46 IRELATIVE (IFUNC) relocations and initial-exec TLS (`TPOFF64`).
  - radv uses TLSDESC; libLLVM and libstdc++ use general-dynamic TLS.
  - Lavapipe needs 31 libraries and binds 264 versioned GLIBC symbols.
  - Estimate: 15-30k lines, 12-24 person-months, very high risk, and a chase on every glibc release.
  - github.com/pfalcon/foreign-dlopen came to the same conclusion: libc "will call into ld.so, which will crash".
- **A2, our own libc for the drivers:** more than 24 person-months, and never covers NVIDIA.
- The middle path, "use the system ld.so as the interpreter", is E below, applied at run time instead of at process start.

### B. The kernel directly (DRM render nodes, no libvulkan): rejected as the loader
Estimates from memory, unverified:
- **What each vendor needs:**
  - BO/GEM allocation, VA mapping, the command-submission ioctl and syncobj;
  - PM4 (AMD) or 3D state (Intel), both per hardware generation;
  - our own SPIR-V-to-ISA compiler for each generation (GFX9 to GFX12; Gen9 to Xe2). For scale, Mesa's ACO compiler is about 50-80k lines of C++.
  - Display through dma-buf.
- **NVIDIA:** no usable proprietary ioctl interface. The open kernel modules with GSP are the only door, and NVK/NAK took a funded team about two years.
- **Size:** AMD first at 12-24 person-months, Intel another 12-18, NVIDIA not credible. Lavapipe cannot serve as CI. Very high risk.
- **Keep from B:** the display-side pieces (dma-buf, syncobj, modifiers) are pure Go and needed by E anyway.

### C. Upstream Go
| Issue | Status (github.com, Dec 2026) | Meaning |
|---|---|---|
| #18296 dlopen/dlsym without cgo | Open, Unplanned, since 2016 | Ian Lance Taylor: a loader in std is "not feasible" |
| #81450 proposal: cgo without a C toolchain (matloob, 2026-09-10) | Active. CLs 818821, 818824. Pure-Go runtime/cgo TSAN/MSAN hooks landed 11-23 and 12-07 | runtime/cgo in Go and assembly. dlopen wrappers come "in a separate document". Linux static and musl behaviour is not stated |
| #67401 linkname lockdown | Closed (Go 1.23) | The source of the "hall of shame" exceptions |
| #61220, #39257 | Closed | `cgo_import_dynamic` is unsupported in user code |
| #76786 pure-Go race detector | Reopened in 2026 | Would give -race without cgo |

- **Timeline (my estimate):** a GOEXPERIMENT in Go 1.29 (Aug 2027) at the earliest, on by default in 1.30 (Feb 2028). Using it means raising our go.mod minimum from 1.24, and it is still "cgo, without a C compiler".
- **Our part (about 0.25 person-months):**
  - a comment on #81450 with our case;
  - a monthly gotip test against our Vulkan path;
  - a reply to the dlopen design document when it appears.

### E. The guest loader (the mechanism)
**How it starts.**
- **Map ld.so from its file.** Go opens the system ld.so (see interpreter discovery below) and maps every PT_LOAD *from the fd* with its final protections (`MAP_PRIVATE|MAP_FIXED` at file offsets, as the kernel does). It zero-fills only the bss tail as anonymous memory. No page is ever writable and then made executable.
- **The helper ELF has no code.** Go writes it into a sealed memfd (radlib sys/memfd) and maps it read-only. It holds only `PT_INTERP`, `PT_DYNAMIC` with `DT_NEEDED libc`, and GOT slots for `__libc_start_main`, `dlopen` and `dlsym`.
- **The entry point is in our binary.** `AT_ENTRY` points into our own text, at a Go-assembly C-ABI loop that never touches g. So the only new executable mappings are file-backed ones that ld.so itself makes.
- **The stack.** Go copies `/proc/self/auxv`, overrides PHDR, PHENT, PHNUM, ENTRY and BASE, and builds argc/argv/envp on an **8 MiB stack**. That stack is mmap'd with a PROT_NONE guard page below it.
- **The raw thread.** A Go-assembly `clone(CLONE_VM|FS|FILES|SIGHAND|THREAD|SYSVSEM)` runs with every signal blocked, and the child jumps to ld.so's entry. ld.so sets FS for that thread only and initialises glibc.

**Threads.**
- **The dispatcher.** The guest main thread is only a dispatcher. It calls glibc `pthread_create` to start the worker *lanes* (8 MiB glibc stacks with guards), then just routes requests.
- **The lanes** run all calls, so a blocking wait (`vkWaitForFences`, `vkWaitSemaphores`) on one lane never stalls another.
- **Driver threads** are created by glibc from lane threads. The Go runtime never sees any of these threads.

**The queue (the call ABI).**
- **Memory.** All memory that C sees lives in memfd arenas. **No Go-heap pointer ever crosses the ABI:** arguments carry arena offsets, and the guest adds its own mapping base.
  - Strings and structs are copied in and results copied out.
  - The same arena and queue therefore work in-process or with a GPU process (D3) that maps the memfd. Switching is configuration.
- **Lanes:**
  - Fixed lanes: lane 0 for record and submit, lane 1 for transfer and upload, lane 2 for waits, plus spares.
  - Each lane has a single-producer request ring and a completion ring, and a futex word for each. These are non-private futexes on the shared memfd, so they work across processes.
  - One goroutine owns a lane at a time. Requests in a lane run FIFO; across lanes, order exists only through explicit fence and wait entries.
- **Batch record.**
  - A batch is a header (id, count, flags) followed by entries. Each entry carries a function index from a resolved symbol table that the guest checks, then int, float and stack arguments, a result slot and a check mode.
  - Argument kinds:
    - `IMM`, an immediate value;
    - `PTR(off)`, the address of an arena offset;
    - `LOAD(off)`, the 8 bytes read at that offset when the entry runs;
    - `RES(j)`, the result of an earlier entry j in the same batch.
  - **Forward references to handles:** `vkCreate*` writes the handle to an arena slot, and later entries in the same batch name it with `LOAD(slot)`. A handle can be created and used in one round trip.
- **Error mid-batch:**
  - An entry whose check mode is VkResult stops the batch on any negative result. The completion records the batch id, the number executed, the failing index and its code; later entries never run, so a handle that was never created is never used.
  - Positive codes (`VK_TIMEOUT`, `VK_NOT_READY`, `VK_SUBOPTIMAL_KHR`) are recorded, not treated as errors.
  - `VK_ERROR_DEVICE_LOST` puts the lane into a failed state: later batches fail fast until reset.
  - Every wait has a timeout. A lane stuck in the driver is marked hung and reported; it is never joined.
- **Callbacks:**
  - In v1 only the debug messenger may call back, from any thread, driver threads included. The assembly stub copies the message into a callback ring and returns `VK_FALSE` at once: asynchronous, with no re-entry.
  - Synchronous callbacks are a later extension, under one rule: the lane that made the callback serves nested batches on its own ring while it waits, at depth 1 only. Calling into the waiting lane from anywhere else is an error.
  - **Allocator callbacks are forbidden.** `pAllocator` is always NULL, and a test of the binding layer enforces it.
- **Cost:**
  - The spike measured 2-20 µs per round trip (futex ping-pong on a loaded 4-vCPU VM, varying with load), or 1.8-4 µs with spinning; the shim takes 0.3 µs.
  - A batched frame is 1-3 round trips.

**Signals.**
- **Invariant:** every non-Go thread keeps every signal blocked. The dispatcher is cloned with all signals blocked, lanes inherit that mask through glibc `pthread_create`, and driver threads inherit it from lanes. Process-directed signals therefore always land on Go threads.
- **Checks after each driver load** (instance, device, swap of ICD):
  - Every task in `/proc/self/task/*/status` that is not a Go M must show `SigBlk` with every blockable signal set. Lanes and the dispatcher are named `rad-*` with `PR_SET_NAME`; a task whose name is not the program's is treated as foreign.
  - `SigCgt`, and `rt_sigaction` queries for SIGSEGV, SIGBUS, SIGURG and SIGPROF, must be unchanged.
  - Any failure is loud.
- **Required tests:**
  - **abort()** from a lane and from a driver thread. glibc unblocks SIGABRT, so Go's handler runs on a foreign thread. The process must die with SIGABRT or a clear fatal message, never hang or corrupt memory. A candidate mitigation is a zeroed helper TLS word, so that Go reads g == nil.
  - **os/exec** while lanes are busy. Go forks through `CLONE_VFORK`, so check that children inherit no render-node fd.
  - **pprof CPU profiling** while rendering: no SIGPROF reaches a foreign thread.
  - **Ctrl-C,** both with `signal.Notify` (a clean device teardown through the lanes) and without it (plain exit).
- **Correction to the spike report:** 200 SIGUSR1s were sent but only 1-9 were received, because standard signals coalesce while pending. The spike shows that signals reach Go threads without a crash. It does not show a count. Counting tests use real-time signals or a pipe.
- **Synchronous faults in guest code** take the kernel's default action, because the signal is blocked: the process dies with SIGSEGV and no Go traceback (spike: exit 139).

**Hardening tests.** E must run under systemd `MemoryDenyWriteExecute=yes`, under `PR_SET_MDWE` (Linux 6.3+), with SELinux enforcing and `execmem` denied, and with `vm.memfd_noexec=2`. The helper memfd is never mapped executable. Lavapipe's LLVM JIT may fail under MDWE in any process; that is the driver's limitation, so lavapipe is an expected failure there and radv and anv must pass.

**Interpreter discovery.** The right ld.so is the one built with the glibc that libvulkan and the ICDs resolve to:
- **Search order:**
  1. an override variable;
  2. NixOS `/run/opengl-driver/lib`;
  3. Guix `~/.guix-profile/lib` and `/run/current-system/profile/lib`;
  4. `/etc/ld.so.cache`, parsed in pure Go;
  5. the standard multiarch directories.
- **Pairing:** resolve libvulkan's `DT_NEEDED` and `DT_RUNPATH` to its `libc.so.6`, then take `ld-linux-*.so.*` from the same directory. On NixOS `/lib64/ld-linux-x86-64.so.2` is a stub, and the real one lives beside libc in /nix/store.
- **Check before use:** the `GLIBC_PRIVATE` interface between that ld.so and that libc must match.
- **musl:** `/lib/ld-musl-$ARCH.so.1`, which is libc itself.
- **arm64:** `ld-linux-aarch64.so.1`; the clone and loop are separate assembly.
- **Environment tests:**
  - Flatpak: the runtime's own glibc, and ICDs from `org.freedesktop.Platform.GL.default`.
  - Snap: the base snap's glibc, and Mesa from the graphics interface under `$SNAP`.
  - **NVIDIA fork tests:** loading with `/dev/nvidia*` missing (the driver forks nvidia-modprobe), os/exec with a live device, and the driver's own fork.

**Assessment of E.**
- **Size:** 5-7k lines, 4-6 person-months.
- **Risk: medium-high.** abort and signals; interpreter discovery; NVIDIA; arm64 and musl unproven; no traceback on a driver crash; `syscall.Setuid` does not reach guest threads.
- **Two glibcs never meet:** under CGO_ENABLED=1 we use the host's `dlopen` through the cgo variant, never a guest, because two `brk` heaps would collide.
- **Static binaries:** yes (verified).
- **musl:** likely.
- **-race:** cgo variant.
- **Go releases:** E survives them alone, since it uses no runtime symbols. It relies on behaviour tested on every RC: the runtime ignores threads it did not create and never uses `brk`.
- **Philosophy:** good. Pure Go and Go assembly, our own code. The system ld.so, glibc and drivers are outside programs under every option.

### Presentation (no Vulkan WSI under any option)
- **Wayland:**
  - Render into exportable images with a modifier from the compositor's `linux-dmabuf` feedback (`VK_EXT_image_drm_format_modifier`), else LINEAR. Export them as dma-bufs and attach them through `zwp_linux_dmabuf_v1`.
  - Sync goes through `wp_linux_drm_syncobj_v1` (explicit sync) where offered. Otherwise export a sync_file and import it into the dma-buf (`DMA_BUF_IOCTL_IMPORT_SYNC_FILE`, Linux 6.0+).
  - Our Wayland client is pure Go, so no `wl_display*` is ever handed to C.
- **X11:** DRI3 `PixmapFromBuffers` plus Present, in pure Go.
- **CPU fallback:** read back into a `wl_shm` or MIT-SHM memfd buffer. It is used when dma-buf or modifiers are missing, and in CI.
- **Lavapipe in CI:**
  - The prototype found that lavapipe has `external_memory_fd` and `external_memory_dma_buf`, but not `image_drm_format_modifier` or `external_semaphore_fd`. DESIGN.md already says lavapipe "cannot test" the dma-buf path.
  - Whether lavapipe can export a LINEAR dma-buf image is **unverified**: M1 must check it with `vkGetPhysicalDeviceImageFormatProperties2`.
  - Until then, CI tests the shm fallback against a headless compositor. The dma-buf and syncobj path is tested on Josh's hardware.

### D. Hybrids
- **D1, C plus the shim until then:** keeps every shim cost for two or more years. Rejected.
- **D2, B for AMD plus a Vulkan fallback:** the fallback still needs a loader. Rejected.
- **D3, a GPU process running E (re-rated: recommended end state).**
  - The app is static, CGO-free and race-capable, and holds no driver code. The helper is the same binary started in GPU mode.
  - The queue is the same: a non-private futex on a shared memfd costs about the same between processes as between threads.
  - The display list's validated binary encoding goes into the arena. The helper's dma-bufs and sync fds go back over SCM_RIGHTS, and the app attaches them to its own Wayland surface.
  - D3 removes the signal, setuid, stack and two-glibc hazards from the app process; inside the helper they remain, but confined. It gives crash isolation: a driver crash restarts the helper, not the app. It is also the browser's sandbox step (build order item 7).
  - Extra cost on top of E: 2-3k lines and 1.5 person-months (process supervision, restart, protocol versioning).
  - Risk: medium. Static: app yes. -race: app yes.
- **Rejected as well:** real cgo everywhere, CPU-only rendering for good ("GPU rendering all the way"), and WebGPU, Dawn or Zink (still C libraries to load).

### macOS (Metal through objc)
- **Today:** sys/ffi darwin uses `//go:cgo_import_dynamic` of libSystem (which the Go team calls unsupported in user code) and a linkname to `syscall.syscall6`. That linkname is a hall-of-shame entry kept for wazero ("See go.dev/issue/67401"), without the "do not remove" wording the purego entries carry.
  - The surface is two items, with no TLS or thread hooks.
  - No supported way exists to call a C function pointer on darwin without cgo.
  - Darwin binaries are always dynamic, so E has nothing to fix there.
- **Recommendation: an explicit, documented exception** for those two items, tested on every Go RC. The migration target is #81450's dlopen wrappers once they ship. If syscall6 disappears, the fallback is the cgo variant.
- **Callbacks on foreign threads:**
  - Metal invokes `addCompletedHandler` blocks, `MTLSharedEvent` listeners and display links on its own dispatch threads.
  - v1 uses none of them: frame pacing comes from `nextDrawable` blocking on the render thread, and completion from `MTLCommandBuffer` status or `MTLSharedEvent.signaledValue` polling with a timeout.
  - When a callback is unavoidable, use a global block whose invoke function is an assembly stub. The stub does an atomic store and a libSystem `write(2)` to a pipe that a goroutine reads. No Go code ever runs on a Metal thread.
  - This is the same ring idea as on Linux, and it extends sys/ffi's existing Stub.

### Comparison
| | Size | Risk | Static | musl | -race | Survives Go releases alone | Philosophy |
|---|---|---|---|---|---|---|---|
| Shim (today) | 0.8k lines | high | no | no | cgo variant | no | poor |
| A1 own ld.so | 15-30k, 12-24 PM | very high | yes | n/a | cgo variant | chases glibc | good in principle |
| B kernel direct | 25k+, 24-40+ PM, no NVIDIA | very high | yes | yes | yes | yes | best, infeasible |
| C upstream | ~0.25 PM ours | may never land | unclear | unclear | likely | yes | "cgo without C": Josh rules |
| E in-process | 5-7k, 4-6 PM | medium-high | yes | likely | cgo variant | yes (tested behaviour) | good |
| **D3 = E in a GPU process** | **+2-3k, +1.5 PM** | **medium** | **app yes** | **likely** | **app yes** | **yes** | **good** |

### Recommendation
- **Build E,** with the process-agnostic arena and queue ABI. The end state is **D3**; in-process E is kept for tests and CI only.
- **Keep the shim** under the PM's six conditions until the removal criteria are met.
- **Run C in parallel.** Give darwin an explicit exception.

**Decided by Josh, 2026-12-09 ~5:42 AM CST ("Yes to all", via the lead PM):** (1) a guest system ld.so/glibc fits the philosophy; (2) batching accepted; (3) an official Go "cgo without a C toolchain" counts as no cgo; (4) macOS: explicit exception for Apple system frameworks; (5) dma-buf presentation with a CPU fallback, no Vulkan WSI; (6) end state out-of-process D3, in-process E for tests and CI only. No GPU work until the pause lifts.

**Decisions for Josh (as asked):**
1. Is running the system ld.so and glibc as a guest on our own threads within the philosophy?
2. Batching: refusing it rules out both E and D3, leaving the shim or cgo for good, or B.
3. Does a future official "cgo without a C toolchain" count as "no cgo"?
4. macOS: the explicit exception, or wait for C?
5. Presentation: no WSI, dma-buf with a CPU fallback.
6. End state: out-of-process D3 (recommended) or in-process E.

### Milestones (dates assume GPU work resumes 2027-01-11; one person, plus Josh's hardware runs)
- **M0 (2027-01-11 to 01-15):**
  - Work: shim hygiene (version gate, cgo variant, RC tests); the #81450 comment; HAL batching note.
  - Exit: shim suite green on Go 1.24-1.28rc.
- **M1 (to 2027-02-26), E core on amd64:**
  - Work: fd-mapped ld.so; memfd helper; 8 MiB guarded dispatcher stack; lanes; NixOS, Guix and ld.so.cache discovery; the lavapipe dma-buf check.
  - Exit:
    - The binary is static, with zero `go:linkname`, both enforced by tests.
    - An offscreen triangle on lavapipe matches the CPU oracle.
    - The SigBlk and SigCgt checks pass.
    - The abort, os/exec, pprof and Ctrl-C tests pass.
    - Everything passes on Go 1.24-1.28.
- **M2 (to 2027-04-09), queue and presentation:**
  - Work: batches with `LOAD`/`RES`, stop-on-error, lane failure states, async debug callbacks; dma-buf, syncobj, DRI3 and shm presentation.
  - Exit: a display-list frame in 3 or fewer round trips and under 0.3 ms of loader overhead on lavapipe. The shm path is tested in CI against a headless compositor.
- **M3 (to 2027-05-21), platforms and hardening:**
  - Work: arm64, musl, NixOS, Guix, Flatpak, Snap; MDWE, PR_SET_MDWE, SELinux execmem and memfd_noexec.
  - Exit: the full suite passes on each of these (lavapipe is an expected failure under MDWE).
- **M4 (to 2027-06-25), hardware and D3:**
  - Work: Josh's runs on radv, anv and NVIDIA, including the fork tests, plus the D3 helper with restart.
  - Exit: every vendor he has passes. A killed helper is restarted with the app still alive.
- **M5 (2027-07), switch:**
  - Work: D3 becomes the default in a radlib release; the shim moves behind `-tags ffi_fakecgo`.
  - Exit: the criteria below.

### Shim removal criteria (earliest 2027-08-31, latest 2027-12-31, 8-12 months)
1. By 2027-07-31, D3 is the default in a tagged radlib release, and by 2027-08-31 a month has passed with no regression from radui, niton or the apps. If that slips, the latest is 2027-11-30.
2. By 2027-06-25: the M1-M3 suites pass on glibc amd64 and arm64, musl, NixOS, Guix, Flatpak and Snap, and M4 passes on every vendor Josh has.
3. Go 1.29rc1 and rc2 (expected June-July 2027) pass, with zero `go:linkname` in E.
4. M2's frame budget is met, and no HAL path is left unbatched.
5. The cgo variant (for -race) and E pass the same HAL tests, so no feature exists only in the shim.
6. The docs are updated: static, musl, no traceback, setuid, hardening.
7. Then delete `fakecgo_*` and every `_cgo_*` symbol, and strike the "accepted exception" text in Browser readiness items 7 and 8: on 2027-08-31, or by 2027-12-31 at the latest.

### Verified and not verified
- **Verified here:**
  - the E spike on Go 1.24.7 and 1.27.5 with lavapipe. Built before the scope changed to document-only; it is in the scratchpad only. It mapped segments anonymously, which the revised design forbids;
  - "-race requires cgo";
  - the runtime linkname comments and the compiler's rule for `cgo_import_dynamic`;
  - the ELF counts above.
- **Verified on the web:** github.com issues #18296, #81450, #39257 and #76786; cog#1073; foreign-dlopen.
- **Unreachable:** go.googlesource.com, tip.golang.org, openwall.com.
- **Unverified:**
  - CL 839325;
  - lavapipe's LINEAR dma-buf export;
  - the abort behaviour on foreign threads;
  - NixOS, Guix, Flatpak, Snap, arm64, musl and NVIDIA;
  - every B estimate;
  - the Go 1.29 RC dates.

## Release notes pending

Add a line here when a merge changes what a caller sees; the next release's notes are assembled from it. Empty
after v1.0.0: the lines for changes after v0.5.1 moved to `release/v1.0.0-notes.md` (2026-12-12), and the older
lines had already shipped in `release/v0.5.0-notes.md` and `release/v0.5.1-notes.md`. Changes that merge after the
v1.0.0 tag go here for v1.1.0.

For v1.1.0 (folded into the draft `release/v1.1.0-notes.md` on 2026-12-13; API.md asks for visible behaviour changes
and tightened default limits to be noted here):

- encoding/toml (#160): `Decoder.Decode` refuses input over 32 MiB (`DefaultMaxBytes`, error wraps `ErrTooLarge`);
  it had no limit. `SetMaxBytes(-1)` for none. Parse and Unmarshal stay unlimited.
- compress/xz (#174): `NewSeekableReader` refuses more than 1,048,576 blocks or streams (`DefaultMaxBlocks`, error
  wraps `ErrTooLarge`); it had no limit. `NewSeekableReaderOptions` with `MaxBlocks` higher or negative for more.
- auth/jose (#159): `JWS.Verify` refuses a JSON JWS with more than 16 signatures (`DefaultMaxSignatures`, error
  wraps `ErrTooLarge`). `VerifyOptions.MaxSignatures` raises it; negative means no limit.
- net/ssh (#151): `Channel.Close` is local and wakes a blocked Read, Stderr read or Wait at once with
  `net.ErrClosed`; after it Read returns `net.ErrClosed` (buffered data included) and Wait returns -1 and
  `net.ErrClosed` unless an exit status already arrived. Call Wait before Close to get the status.
- net/sse (#157): `Client.Stream` gives up after more than `MaxTooLargeRetries` (default 3) connections in a row that
  end with `ErrTooLarge` and make no progress (no new event ID and, for a stream without IDs, no event delivered); it
  reconnected forever before. A stream without IDs that delivers events never gives up. Negative means no limit.
- net/httpcache (#150): after `Transport.Close`, `RoundTrip` returns `ErrClosed`.
- app/build (#185): `Archive` sets file modes by role (0755 for the binary and executable files, 0644 otherwise), not
  from disk.
- compress/lzma (#186, 32-bit only): level 9 uses a 32 MiB dictionary; DictSize over 32 MiB is an error.
- font/sfnt (#89): Parse and ReadInfo accept CFF2 fonts; Subset and doc/pdf LoadFont/AddFont refuse them with
  `ErrUnsupported`.
- sys/keyring, sys/notify (#196): no change by default; `CallTimeout` is opt-in.
- doc/markdown (#205): a short GFM table row whose padding would take the document over 65,536 padded cells
  (`DefaultMaxPaddedCells`) ends its table and becomes a paragraph; padding had no limit. `Options.MaxPaddedCells`
  raises it; negative means no limit.

## image/gfx: clip-invariant rasterization (2026-12-10, TASKS L9)

Goal: drawing a shape with clip C gives, inside C, exactly the pixels the
unclipped drawing gives, so radui partial repaints match full ones at
any scale. Branch fix/gfx-clip-raster.

Causes found (each pinned by a seed in TestClipInvariance):
- fillPolys, ClipPath and DrawShadow rasterized over shape ∩ clip, so
  edges left of the clip were pinned to the clip's first column, edges
  crossing its right side were split there, edges were measured from
  its corner, and each row's float32 coverage sum started at its left
  edge. All exact in real arithmetic; a pixel on a rounding boundary
  moved one level.
- Box blurs (DrawShadow, BlurMask) normalised after every pass, so the
  float32 running sums of the 2nd and 3rd passes depended on where the
  mask started, which DrawShadow trimmed to the clip plus the blur's
  reach. This was the "rotated shadows still one level off".
- Inside a blend-mode layer the radui prototype's s.bounds() is the
  layer box, which follows the clip.

Fix: rasterizer.reset(frame, vis). The frame (origin, left pin, right
cut, row sums) is the shape's bounds within the surface (DrawShadow:
the surface shifted by the offset and grown by the blur's reach), never
the clip or a layer; only vis's rows are stored and only vis's columns
are coverage-resolved and painted. Box blurs keep whole-number sums in
float64 (exact below 2^53; the largest is 255*483^3, about 2.9e10) and
divide once. Gaussian-kernel blurs (σ < 2) were already invariant.

Cost: a partial repaint rasterizes a shape across its width on the
surface instead of its width in the clip (bounded by the surface width,
and by surface width + 2 × blur reach for shadows), with only the
clip's rows. BenchmarkClipFillSmall (40×40 clip of a 1150 px wide
shape on 1200×800): 13 µs → 36 µs; BenchmarkClipShadowSmall 0.51 →
0.77 ms; full repaints unchanged within noise. radui's stripCanvas
column workaround (about +20% on full repaints) can be removed once
radui pins a radlib with this fix.

Follow-up (fix/gfx-shadow-unbounded): DrawShadow returned before
compositing when the clip was out of the shadow's reach, so under an
unbounded blend mode the clip was not cleared, though unclipped (or with
the shadow in reach) it was. It and DrawMask's too-far-out return now
compose an empty shape (Surface.composeNothing). TestClipInvariance runs
each seed again with extras (unbounded modes, SaveLayer, DrawMask) and
adds fractional, empty and off-surface clips; TestUnboundedClipOutOfReach
pins the case.

Not covered: Blur, SaveFilterLayer and BackdropFilter filter the pixels
within the clip or layer, so their results near the clip edge depend on
the clip by design; 4-channel box blurs (filters) still use float32
running sums.
