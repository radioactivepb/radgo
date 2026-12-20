# Issue map: radlib-go and radui-go to radgo

This table lists the open issues moved from radon/radlib-go and radon/radui-go into radon/radgo.
Generated 2026-12-20 01:13 CST by `scripts/migrate-issues.go` in dry-run mode. New numbers are predicted (dry run). radgo had 0 issues when this was generated.

| Old repo | Old # | Title | New radgo # |
|---|---|---|---|
| radlib-go | 15 | cad/dwg: R2000 lineweight codes are unverified placeholders | #1 (predicted, dry run) |
| radlib-go | 51 | cad/dwg: calibration with dwg-calibration-49b4c25.zip | #2 (predicted, dry run) |
| radlib-go | 128 | Coordination: RadTerm team PRs for radlib-go / radui-go gaps | #3 (predicted, dry run) |
| radlib-go | 181 | Idea: Option and Result types | #4 (predicted, dry run) |
| radlib-go | 297 | Idea: crypto/ocsp Response.CheckFresh helper | #5 (predicted, dry run) |
| radlib-go | 340 | sys/tray, sys/notify: Windows backends | #6 (predicted, dry run) |
| radlib-go | 345 | audio: decoders (WAV, FLAC, Vorbis, Opus) and sys/audio playback | #7 (predicted, dry run) |
| radlib-go | 348 | image/svg: filters and text | #8 (predicted, dry run) |
| radlib-go | 349 | doc: deeper DOCX, XLSX, ODF and PDF support | #9 (predicted, dry run) |
| radlib-go | 350 | unicode/linebreak: word breaking for Thai, Lao, Khmer and Myanmar | #10 (predicted, dry run) |
| radlib-go | 351 | cad/dwg: read and write AutoCAD 2004 and later DWG | #11 (predicted, dry run) |
| radlib-go | 471 | sys: native Windows backends for keyring, fswatch, autostart, idle, power, hotkey and netmon | #12 (predicted, dry run) |
| radlib-go | 487 | LSP client for code editors | #13 (predicted, dry run) |
| radlib-go | 489 | sys/service: run and install background services | #14 (predicted, dry run) |
| radlib-go | 490 | Line editing and progress output for command-line tools | #15 (predicted, dry run) |
| radlib-go | 491 | app/cli: subcommands and shell completion on top of flag | #16 (predicted, dry run) |
| radlib-go | 492 | net/webdav: WebDAV client with CalDAV and CardDAV | #17 (predicted, dry run) |
| radlib-go | 493 | net/smtp client for mail submission and a MIME message builder | #18 (predicted, dry run) |
| radlib-go | 501 | app/install: per-user install, shortcuts and uninstall | #19 (predicted, dry run) |
| radlib-go | 506 | audio: resample, mix and tempo change (playback speed) | #20 (predicted, dry run) |
| radlib-go | 508 | sys/elevate: run a helper with administrator rights | #21 (predicted, dry run) |
| radlib-go | 518 | sys/nowplaying: media keys and Now Playing on Windows and macOS | #22 (predicted, dry run) |
| radlib-go | 519 | sys/screenshot: capture the screen, a window or an area | #23 (predicted, dry run) |
| radlib-go | 520 | storage/filesync: folder sync engine with pluggable remotes | #24 (predicted, dry run) |
| radlib-go | 539 | math/geom stage 2: offsets, polygon booleans, Minkowski sums, Validate | #25 (predicted, dry run) |
| radlib-go | 563 | fswatch on Windows: a transient sharing violation while a directory is renamed is reported as a watcher error | #26 (predicted, dry run) |
| radlib-go | 564 | fswatch kqueue (macOS): a directory renamed or moved below a recursive root keeps its old watches; REMOVE events arrive under the old name (#523 on macOS) | #27 (predicted, dry run) |
| radlib-go | 570 | image/tiff: per-chunk fixed cost is not bounded (2^20 tiny Deflate tiles: 8.7 s / 31 GiB; JPEG strips 5 s / 14 GiB) | #28 (predicted, dry run) |
| radlib-go | 576 | archive/sevenzip: TestWriter7Zip fails against the runner 7z on macOS (mtime) and Windows (symlinks) | #29 (predicted, dry run) |
| radlib-go | 577 | doc/pdf: TestWriterPoppler fails on Windows runners (pdftotext encoding, pdffonts missing) | #30 (predicted, dry run) |
| radlib-go | 578 | net/dtls: TestOpenSSLServer times out on Windows runners (OpenSSL 4.1) | #31 (predicted, dry run) |
| radlib-go | 579 | net/mdns, net/ice: mDNS round trip fails on macOS runners | #32 (predicted, dry run) |
| radui-go | 20 | window: HiDPI keys on real KDE at 125%/150% and on Windows and macOS | #33 (predicted, dry run) |
| radui-go | 40 | Coordination: RadTerm team PRs for radui-go gaps | #34 (predicted, dry run) |
| radui-go | 116 | Idea: multiple cursors in widget.CodeEditor | #35 (predicted, dry run) |
| radui-go | 185 | windows: parity with Linux and macOS (accessibility, drag and drop, native popups) | #36 (predicted, dry run) |
| radui-go | 190 | gfx: GPU renderer (Vulkan, then Metal and Direct3D) | #37 (predicted, dry run) |
| radui-go | 191 | widget: dialogs as separate native windows | #38 (predicted, dry run) |
| radui-go | 214 | De-duplicate Windows DnD (dnd_win.go) and rich clipboard (clipcodec.go) helpers after 2.1 merge | #39 (predicted, dry run) |
| radui-go | 245 | widget: charts for dashboards | #40 (predicted, dry run) |
| radui-go | 247 | widget: rich text editing (composer-level) | #41 (predicted, dry run) |
| radui-go | 250 | widget: docking panels | #42 (predicted, dry run) |
| radui-go | 281 | widget/terminal: TerminalView and a read-only ANSI output view | #43 (predicted, dry run) |
| radui-go | 283 | widget: emoji picker | #44 (predicted, dry run) |
| radui-go | 306 | widget: after a touch pan the widget the finger went down on stays hovered (the emulated PointerLeave is dropped) | #45 (predicted, dry run) |
| radui-go | 322 | text: no Windows fallback fonts for CJK and other scripts, so CJK text draws as boxes on Windows | #46 (predicted, dry run) |
| radui-go | 324 | Windows 386: the window test binary exits with failure after every test passed (Windows arm64, x86 emulation) | #47 (predicted, dry run) |
| radui-go | 326 | Notes (macOS): the process keeps running after Quit from the menu-bar icon | #48 (predicted, dry run) |
| radui-go | 332 | widget: CodeEditor async completion eats a character when text is deleted between the ask and the answer | #49 (predicted, dry run) |
| radui-go | 333 | widget/print: macOS printing (NSPrintOperation / PDFKit) and a window main-thread hop | #50 (predicted, dry run) |
