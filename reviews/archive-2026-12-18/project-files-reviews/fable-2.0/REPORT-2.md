# 2.0 whole-codebase bug hunt, pass 2 (Fable 5.2 reviewer), report

Date: 2026-12-17. Role: engineer-reviewer and engineer-security-auditor (both rad-engineering-team skills loaded), model Claude Fable 5.2 (claude-fable-5-2). Read-only: nothing pushed, committed or filed.
Targets: radlib-go `v2` 2b543638, radui-go `v2` b093a4ae, in my own detached worktrees (removed at the end). go1.26.12, linux/amd64.
Scope: what pass 1 (REPORT.md) did not cover. Pass 1's F-1 to F-4 are not repeated.

## Verdict

**Changes required** before 2.0: 6 more confirmed bugs (1 medium, 5 low; 1 security-labelled), each with a repro test that fails on the unmodified target commits. None needs Josh's machines. No crash, race or memory-safety bug was found in this pass; the platform code I read (Windows, Wayland, X11 wire layers) and every package I fuzzed or compared against a reference held up.

| ID | Repo | Sev | Labels | Title |
|---|---|---|---|---|
| F-5 | radlib-go | low | bug | encoding/sqlite: a column made the rowid alias by a table-level PRIMARY KEY(x DESC) reads as NULL in every row |
| F-6 | radlib-go | low | bug | encoding/sqlite: Open refuses an empty database that SQLite itself wrote (header text encoding 0) |
| F-7 | radui-go | medium | bug | text: caret and hit testing are wrong on a line that starts with a zero-width character (ZWSP, soft hyphen, LRM/RLM) |
| F-8 | radui-go | low | bug | text, widget: VT and FF break lines in text.Layout, but Options.Truncate and one-line fields (#148) do not treat them as breaks |
| F-9 | radlib-go | low | bug, security | net/punycode, net/idna: Decode accepts a leading delimiter with no basic code points, so "xn---tda" is taken as "xn--tda" |
| F-10 | radlib-go | low | bug | sys/tray: SetMenu renumbers menu items from 1, so a click sent for the previous layout runs another item's OnClick |

Full bodies with the repro code and failing output: `findings/FABLE-2.json`. Repro tests (package-internal, funcs `TestFable2...`):
- `repro-tests/radlib-go/encoding/sqlite/zz_fable2_test.go` (F-5, F-6)
- `repro-tests/radlib-go/net/punycode/zz_fable2_test.go`, `repro-tests/radlib-go/net/idna/zz_fable2_test.go` (F-9)
- `repro-tests/radlib-go/sys/tray/zz_fable2_test.go` (F-10)
- `repro-tests/radui-go/text/zz_fable2_test.go` (F-7, F-8), `repro-tests/radui-go/widget/zz_fable2_test.go` (F-7, F-8)

All were re-run together at the end with `git status` showing only the test files: 8 test functions fail, as listed in the JSON.

## Findings

### F-5 (radlib-go, low, bug) encoding/sqlite: table-level PRIMARY KEY(x DESC) is a rowid alias
- **Where:** `encoding/sqlite/sqlparse.go:336`, `:342`.
- **What is wrong:** SQLite's "INTEGER PRIMARY KEY DESC is not an alias" quirk applies only to the column-constraint form. `PRIMARY KEY(x DESC)` as a table constraint on an INTEGER column is an alias; radlib says it is not, so the stored NULL is returned instead of the rowid.
- **Impact:** the key column is nil in every row, silently.
- **Evidence:** `go test -count=1 -run TestFable2RowidAlias ./encoding/sqlite`: `PRIMARY KEY(x DESC)): RowidAlias = false, want true`. Seen first on a real file in the differential run (case s00017).
- **Suggested fix:** do not use the table constraint's DESC for the alias decision.

### F-6 (radlib-go, low, bug) encoding/sqlite: empty database with text encoding 0 is refused
- **Where:** `encoding/sqlite/db.go:177-180`; `db.go:146` for a 0-byte file.
- **What is wrong:** SQLite writes text encoding 0 until the first table exists (after only `PRAGMA user_version`, `application_id`, `journal_mode=WAL` or `auto_vacuum`). radlib calls that file invalid.
- **Evidence:** `TestFable2EmptyDatabaseEncodingZero`: `sqlite: unknown text encoding 0`. 11 of 400 generated databases.
- **Suggested fix:** encoding 0 means UTF-8 with an empty schema.

### F-7 (radui-go, medium, bug) text: caret and hit test on a line starting with a zero-width character
- **Where:** `text/layout.go:575-640` (`carets`), `:521-530` (`Caret`), `:656-696` (`Index`); cause `text/face.go:219` (`RemoveDefaultIgnorables`).
- **What is wrong:** the shaper drops the glyph of a default-ignorable character, and `carets` has no position for offsets before the run's first glyph cluster. `Caret(line start)` returns the line's end, `Index` at the line's end returns the line's start, `LineCarets[0]` is NaN. Mid-run, the caret after the preceding letter is drawn half-way through it.
- **Trigger:** text that begins with U+200B, U+00AD, U+200E or U+200F (pasted web text, bidi text).
- **Impact:** click at the end of the line and type: the text goes in at offset 0. Caret drawn at the wrong end. TextField, TextArea, labels.
- **Evidence:** `go test -count=1 -run 'TestFable2CaretAtIgnorable|TestFable2ClickEndOfLineIgnorable' ./text ./widget`: `Caret(0) ... is x=16.43, want 0`; `click at the end of the line, type Z: got "Z\u200bab", want "\u200babZ"`.
- **Suggested fix:** give boundaries before a run's first cluster the run's leading edge and give an all-ignorable grapheme zero width; keep NaN positions out of `Index`'s nearest-caret search.

### F-8 (radui-go, low, bug) text, widget: VT and FF are line breaks that Truncate and one-line fields miss
- **Where:** `text/layout.go:467` (`truncate`), `widget/editor.go:367-373` (`oneLine`, the #148 fix), against `text/layout.go:499`.
- **What is wrong:** the line breaker breaks at U+000B and U+000C; the two places that promise one line only know CR, LF, NEL, U+2028, U+2029. So #148's fix does not hold for VT and FF.
- **Evidence:** `Truncate of "a\vb" gave 2 lines`; `one-line TextField with text "a\vb" is laid out 33.9 high; one line is 16.9`.
- **Suggested fix:** one shared set of break characters.

### F-9 (radlib-go, low, bug+security) net/punycode, net/idna: leading delimiter accepted
- **Where:** `net/punycode/punycode.go:176-187`; `net/idna/idna.go:129`.
- **What is wrong:** RFC 3492 6.2 skips the last delimiter only when basic code points came before it. radlib also skips one at index 0, so `Decode("-tda")` is "ü" and `idna.ToASCII("xn---tda.example")` is `"xn--tda.example", nil` (ICU and golang.org/x/net/idna fail).
- **Impact:** a second ASCII spelling for every all-non-ASCII label; an invalid host name is accepted and rewritten to another one.
- **Evidence:** `go test -count=1 -run TestFable2 ./net/punycode ./net/idna` (output in the JSON). Found by comparing 60,000 strings with Node's punycode.
- **Suggested fix:** treat a delimiter at index 0 as no delimiter.

### F-10 (radlib-go, low, bug) sys/tray: menu ids reused across SetMenu
- **Where:** `sys/tray/sni.go:310-313` (`buildMenu`), `:300` (`SetMenu`), `:500` (`click`).
- **What is wrong:** ids restart at 1 on every SetMenu, so an `Event(id, "clicked")` for the previous layout (already on the bus, or from a host that has not re-read the layout) runs whichever item has that number now.
- **Impact:** the wrong action runs when an app changes the shape of its tray menu while the menu is open. Narrow window.
- **Evidence:** `TestFable2StaleMenuID`: `a click on the old menu's "Open" (id 1) ran "Delete everything" after SetMenu`.
- **Suggested fix:** keep counting ids across layouts.

## Suspected or minor (not confirmed as bugs, not in the JSON)
- **radlib encoding/sqlite:** a row older than `ALTER TABLE ADD COLUMN` reads nil when the DEFAULT is a blob literal (`X'00'`), a double-quoted string (`"dq"`, which SQLite takes as a string) or `1e999` in a TEXT column. The doc lists the literals it handles and blobs are not among them, so this is a documented limit; blob literals would be cheap to add. `Column.NotNull` is false for primary key columns of WITHOUT ROWID and STRICT tables, which SQLite treats as NOT NULL. Invalid UTF-16 text decodes to U+FFFD where SQLite pairs any surrogate with whatever follows (radlib's choice is the saner one).
- **radlib text/intern (#195):** the package doc's quick start still says `atom.NewTable(...)`; the code is fine (read in full, race test passes).
- **radlib encoding/desktopentry:** `SplitList(JoinList(v))` loses an item that ends in a backslash (`a\` + `;` reads as an escaped semicolon). The format itself is ambiguous here.
- **radlib net/cookiejar:** a cookie set from `http://example.com./` (trailing dot) with `Domain=example.com` is sent to `example.com`; browsers keep the two hosts apart. Edge, not checked against the RFC text.
- **radui X11 e2e under `-race`:** `RADUI_E2E=1 xvfb-run go test -race -short ./window ./internal/x11` fails here with `x11: setup: ... connection reset by peer` on a different handful of tests each run (also one package at a time); `TestLockE2EHeld` passes when run alone without `-race`. I take it for this container's Xvfb under load, but did not prove it. No DATA RACE was reported in any run.
- **radui window (Windows), by reading:** `keyMessage` drops a key-up whose key-down the window never saw, and a repeat of such a key is reported but not recorded; harmless as far as I can trace.

## Areas covered in this pass, and how deeply

**Race detector (`CGO_ENABLED=1 go test -race -short -count=1`), all pass:** radlib net/quic, net/http3, net/sse, net/ssh, net/sftp, net/ftp, net/dtls, net/ice, net/turn, net/mdns, net/httpcache, net/websocket, web/fetch, sys/dbus, sys/fswatch, sys/tray, sys/notify, sys/mpris, sys/portal, storage/kv, text/intern, app/build, app/instance, app/pack. radui window/..., platform/..., internal/..., a11y/..., text/... (without e2e; with e2e see above).

**Differential or model tests written this pass (sources in `harness2/`, except the LayoutRich and AT-SPI span tests, which were not kept; clean unless a finding is named):**
- encoding/sqlite vs Python sqlite3: 400 random databases (page sizes 512 to 65536, UTF-8/UTF-16LE/BE, auto_vacuum, WAL with uncheckpointed frames, WITHOUT ROWID, STRICT, generated columns, ALTER ADD/RENAME/DROP COLUMN, quoted names, overflow pages, deletes, VACUUM): columns, flags and every row compared (F-5, F-6).
- encoding/yaml, toml, cbor, plist (XML and binary) writers vs ruamel.yaml (1.2), tomllib, cbor2, plistlib: 4,000 to 6,000 random values each with hostile strings and keys. Clean (the remaining differences are ruamel's own non-core-schema resolutions).
- encoding/desktopentry (Quote/Split/Expand, Escape, lists), urilist, ics and vcard (write then parse, folding at 75 octets, parameter escapes): 100,000 to 300,000 cases each. Clean.
- text/textenc: every encoding, chunked decode vs whole decode vs NewReader, 30,000 inputs each. Clean. (Node's TextDecoder is not a usable oracle: ICU differs from WHATWG.)
- net/mimesniff ParseMIMEType vs Node `util.MIMEType`: 60,000 strings, no difference. net/dataurl vs Node fetch: only differences are Node's. net/punycode vs Node punycode: F-9. net/sse Decoder: whole vs one-byte vs half reads, 200,000 streams, clean.
- net/cookiejar: 40 targeted probes (public suffix, parent/child domains, IP hosts, `__Host-`/`__Secure-` incl. lower case and nameless cookies, Secure overwrite from http, path match, HttpOnly from API, SameSite, IDN). Clean.
- web/html tree construction vs golang.org/x/net/html: 300,000 random tag soups. Every difference I traced against the spec was an x/net bug (`</>`, raw-text tags in frameset and column-group modes, LF after `<pre>`, `/` in unquoted attribute values). radlib parses `<?x?>` into a processing-instruction node where x/net makes a comment; not judged.
- radui text.Layout: 60,000 random texts (LTR, Hebrew/Arabic, invalid UTF-8, wraps, alignments, Truncate): line contiguity, LineCarets/Caret agreement, Index round trip (F-7, F-8). LayoutRich with mixed faces, sub/superscript and inline boxes: 40,000, clean.
- radui a11y AT-SPI text `span()` (char/word/sentence/line, partial Lines): 300,000 seeds, no panic, spans partition the text.

**Existing fuzz targets run 10 to 20 s each (no failure):** radui: all 10 (xkb Parse, compose Parse, KeysymFromName, x11 Dnd/RandR/XI decode, ParseShortcut, UIAWords386, text Layout and ColorPaint). radlib: 100 targets in doc/ (docx, epub, opc, markdown, odf, pdf, rtf, xlsx), font/ (color, varstore, outlinetext, sfnt), image/ (apng, avif, colorspace, docscan, exif, gfx, gifanim, icc, iptc, jpegmeta, meta, qr, sixel, svg, vectorize, webp, xcursor, xmp), net/ (altsvc to websocket, alphabetically) and auth/jose, auth/jwt. Not reached before I stopped: font/shape, font/woff, font/sysfont, media/, encoding/, web/, auth/ other than jose and jwt, sys/, the rest of net/ (none after websocket).

**Read closely:** radui window/win32_windows.go, winapp_windows.go, uithread.go (all; traced the size/move modal loop hand-off, window creation tokens for #178, close and shutdown order); platform/wayland conn.go and wire.go (all); internal/x11 conn.go, wire.go, events.go, selection.go lines 1-400; a11y/atspi_linux.go text and editable-text serving (lines 690-760, 1341-1674); text/layout.go caret, index and truncate code; widget/editor.go oneLine. radlib text/intern (all, #195), sys/tray tray.go and sni.go (all, #192), auth/jwt jwt.go (all), encoding/sqlite sqlparse.go table parser and db.go header checks, net/punycode Decode.

**Not reviewed in either pass (a later team should start here):**
- radui: window/cocoa_darwin.go, ime_darwin.go, dnd_darwin.go, menu_darwin.go, platform/darwin (nothing traced; the brief asked for it and I did not get to it); window/x11_linux.go, x11dnd_linux.go, x11ime_linux.go, x11popup_linux.go, wayland_linux.go, csd_linux.go, clipboard_linux.go, dnd_linux.go, popup code, desktop_*.go, com_windows.go, keys_windows.go; platform/wayland data.go, input.go, xdg.go, ext.go, shmimage; internal/x11 proto.go, randr.go, xinput.go, xdnd.go, selection.go after line 400 (fuzz targets only); internal/ibus; a11y uia*.go, nsax_darwin.go and the AT-SPI tree diff and event code; text/rich.go, color.go, face.go beyond shape(); gfx/, apps/notes, widget/pdfexport, DocView/Markdown/HTML blocks.
- radlib: net/quic, http3, dtls, ice, turn, stun, ssh, sftp, ftp, httpcache, mdns, doh, dnsmsg, socks, ntlm, srtp, rtp (race tests and, for most, a short fuzz run only; no reading); web/fetch, web/css, script/js; auth/jose, oauth2, oidc, sasl, webauthn (jose fuzz only); encoding/ini, terminfo, and the yaml/toml/cbor/plist *parsers* beyond their own suites; all of doc/, image/, font/, media/ beyond the fuzz runs; cad/, video/, intl/, archive/, storage/kv, text/vt, spell, fts, fuzzy, ocr, unicode/.
- radlib platform code: sys/tray/status_darwin.go, sys/notify/darwin.go, sys/keyring keychain_darwin.go, sys/fswatch, serial, hotkey, power, idle, netmon, assoc, portal, mpris, fileop, pty, ffi, objc, win32, app/update/install.go.
- 386: nothing new in this pass (pass 1 ran `GOARCH=386 go test -short` on the radlib parser packages).
- Gates (`go build ./...`, `go vet ./...`, full `-race ./...`) were not run by me.

## Handoff
- **Status:** Done (budget reached; see "Not reviewed").
- **Role and task:** engineer-reviewer + engineer-security-auditor, Claude Fable 5.2; pass 2 of the 2.0 whole-codebase bug hunt, scope = what pass 1 skipped.
- **Result:** 6 more confirmed bugs (F-5 to F-10) with failing repro tests; no crash, race or leak found in the areas listed as covered.
- **Evidence:** this file, `findings/FABLE-2.json`, `repro-tests/**/zz_fable2_test.go`, `harness2/`. Commands and failing output are in each JSON body.
- **Not done or not verified:** macOS code was not traced at all; most platform files and the network protocol packages were not read; the X11 e2e failures under `-race` were not explained.
- **Risks and open questions:** F-7's fix touches caret math used by every text widget and the a11y adapter: keep `harness2/radui_text_layout_property_test.go` (with ZWSP, SHY and LRM put back in its alphabet) as a regression test. F-9's fix makes `Decode("-")` an error, which is a behaviour change callers may notice. F-10 needs a decision on whether ids should also survive for unchanged items.
- **Next:** engineer-lead files F-5 to F-10; engineer-senior fixes them with the repro tests as regression tests; I (or another reviewer, not the fixer) re-check each fix. A third hunt should take the macOS backends and the unread Linux window files first.
