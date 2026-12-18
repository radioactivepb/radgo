# fable2 pass-2 notes (reviewer). Read first after restart.
- worktrees (mine, remove at end): /root/work/wt-r2-lib (radlib 2b543638), /root/work/wt-r2-ui (radui b093a4ae). wt-f2-* belong to the fixer: don't touch.
- env: export GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOTOOLCHAIN=go1.26.12 GOTMPDIR=/root/work/gotmp
- findings start at F-5. Outputs at end: REPORT-2.md, findings/FABLE-2.json, repro-tests/<repo>/<pkg>/zz_fable2_test.go
## progress log
- race radlib (net/quic http3 sse ssh sftp ftp dtls ice turn mdns httpcache web/fetch sys/dbus fswatch storage/kv websocket tray notify mpris portal text/intern app/*): all ok. radui race log: /root/work/race-ui.log
- text/intern read: only doc nit (Quick start says atom.NewTable). no bug.
- harness in /root/work/h2 (go.mod replace -> wt-r2-lib). sqlite diff vs python: /root/work/h2/sq (gen.py, sq_test.go), cases /root/work/sqcases
- F-5 CONFIRMED radlib encoding/sqlite low: table-level PRIMARY KEY(x DESC) on INTEGER col IS a rowid alias in SQLite; sqlparse.go:336+342 treats desc as non-alias -> column reads NULL. (s00017)
- F-6 CONFIRMED radlib encoding/sqlite low: db with header but no schema yet has text-encoding 0 (sqlite writes that after PRAGMA auto_vacuum/journal_mode=WAL w/o tables); db.go:179 "unknown text encoding 0". 0-byte file also refused (db.go:146).
- sqlite suspected only: DEFAULT X'00' / "dq" / 1e999 read nil for pre-ALTER rows (doc lists literals; blob not listed); NotNull false for implicit NOT NULL pk (WITHOUT ROWID/STRICT); invalid UTF-16 differs from sqlite (fine)
- radui a11y: read atspi text/editable; model test of span() partition 300k seeds clean. win32_windows.go+uithread+winapp read fully: nothing. wayland conn/wire read: nothing. x11 conn/wire/events/selection(1-400) read: nothing. textenc chunk model clean; yaml/toml/cbor/plist emitters vs python refs clean (4-6k each).
- F-7 CONFIRMED radui text medium: Layout.carets (text/layout.go:575-640) gives NaN for offsets of a default-ignorable char (ZWSP, SHY, LRM/RLM) at start of a run (shaper RemoveDefaultIgnorables drops glyph, face.go:219); Caret(0) -> line end (layout.go:527-529), Index(end x) -> 0 (try() NaN->lineEdge ties, :668-680). Widget repro: wt-r2-ui/widget/zz_fable2_test.go TestFable2ClickEndOfLineIgnorable (click end of "\u200bab", type Z -> "Z\u200bab"). Also mid-run: caret after "x" in "x\u200bab" at half of x.
- property test text: wt-r2-ui/text/zz_r2_test.go
- F-8 CONFIRMED radui text+widget low: VT/FF are line breaks for text.Layout (trimNewline layout.go:499) but truncate (layout.go:467 IndexAny set) and widget oneLine (editor.go:368-372, #148 fix) don't know them -> Truncate gives 2 lines; one-line TextField 2 lines. Tests in /root/work/keep/radui-go/{text,widget}/zz_fable2_test.go (also F-7 tests).
- F-9 CONFIRMED radlib net/punycode+idna low(security): Decode skips a leading '-' delimiter with zero basic cps (punycode.go:176-187; RFC 3492 6.2 says fail) -> idna ToASCII(xn---tda)=xn--tda nil (idna.go:129). tests in keep/radlib-go/. F-5/F-6 tests in keep/radlib-go/encoding/sqlite. Node diffs: MIME parse 60k clean, dataurl clean (ada diffs), sse chunk clean.
- F-10 CONFIRMED radlib sys/tray low: buildMenu (sni.go, 'next := int32(0)') renumbers ids from 1 on every SetMenu; a click with an id from the previous layout runs another item's OnClick. test keep/radlib-go/sys/tray. cookiejar probes clean; desktopentry/urilist/ics/vcard roundtrip clean; jwt read clean.
- web/html vs x/net/html 300k soups: all diffs are x/net bugs. No finding. X11 e2e race rerun logs: /root/work/race-ui-e2e-window.log, -x11.log
- outputs written to mount Thu Dec 17 02:01:41 UTC 2026
- worktrees removed; done. Local copies of everything in /root/work/keep
