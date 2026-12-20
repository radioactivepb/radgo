# 2.1 feature review: frev-C (Dec 19 2026)

Reviewer: engineer-reviewer on Fable 5.2, medium effort. Repo radlib-go, base origin/v2.1 at 7282d403. Read-only review in a detached worktree; nothing pushed.

Verdict overall: **Changes required** for three features (one MEDIUM issue each: #552, #553, #554). The other four are OK with LOW notes.

Gates run on the seven packages (Linux, real machine): gofmt clean; `go vet` native, GOOS=windows, GOOS=darwin, windows/386 for sysproxy and assoc: clean; `go test -short` native and GOARCH=386: pass; `-race -short` on sysproxy, assoc, kv/table, sanitize, feed: pass; `go run ./internal/apicompat -only-breaks`: 0 failing. Windows and macOS code was compiled and vetted only, not run.

Mutation checks (one key line changed, tests rerun): 12 of 13 mutants killed. The survivor is the JSON Feed pre-count of items (`jsonfeed.go`, `if l.MaxItems >= 0`), which a second check after decoding covers, so no gap in behaviour.

## #505 web/html/sanitize: OK (security critical, no bypass found)

What I tried:
- 43 hand-written vectors: DOMPurify-style mutation XSS (svg/math/style/noscript/xmp/select/template breakouts, `</p>` and `</br>` in foreign content, annotation-xml, foreignObject, table foster parenting, nested anchors, misnested formatting), comment and CDATA tricks, NUL bytes, attribute injection through quotes and backticks, frameset and body/html attributes.
- URL scheme bypasses: tab, newline, C0 controls and entities inside `javascript:`, `&colon;`, percent-encoded scheme, backslash forms (`https:\\`, `/\host`, `\\host`), `https:host` and `https:/host` with and without BaseURL, triple slashes, srcset candidates with data: and javascript: URLs.
- Style: url(), image-set(), var(), env(), attr(), escapes that spell `url(`, strings, `}` breakouts, nested functions inside calc/rgb/color-mix.
- Hand-built trees through SanitizeNodes: duplicate attributes, element and attribute names holding spaces and `=`.
- Differential fuzz, 9 minutes, about 1 million inputs: output of UGC().Sanitize re-parsed with golang.org/x/net/html (an independent HTML5 parser) as a body fragment; every element, attribute and URL scheme of that second tree checked against the policy. No failure.
- Cost: 1 MiB and 4 MiB hostile inputs (deep formatting, adoption agency, table foster parenting, unclosed anchors): worst 3.5 s at 4 MiB, in line with the doc's "about a second per MiB".

LOW / NIT:
- `web/html/sanitize/doc.go` ("Always removed", style values "with ... escapes"): a value with an escape is not dropped, it is decoded and kept when the result is allowed (`color: r\65 d` comes out as `color: red`). Safe, but the doc says otherwise. Fix: say escapes are decoded before the check.
- `web/html/sanitize/url.go:47-56`: with BaseURL set, `href="#"` becomes the bare page URL (Go drops an empty fragment). Cosmetic. Fix: keep a trailing `#` when the input had one, or note it.
- `web/html/sanitize/sanitize.go:113`: the fallback after maxPasses returns escaped PlainText without the MaxBytes check. Not reachable by any input found.

Not covered: no real browser was available, so "parses as a browser does" rests on web/html plus the x/net/html cross-check; the reference sanitizer test suites (DOMPurify, Sanitizer API WPT) were not run.

## #504 encoding/feed: findings

Issue filed: **#552 (MEDIUM)** media:content de-duplication is quadratic per item (`ext.go:104-107`): 549 KB = 1.8 s, 4.5 MB = 91 s, default MaxSize is 32 MiB.

Other shapes timed at 4 MiB (attributes, categories, CDATA runs, bare ampersands, unclosed br, enclosures, Atom links, JSON attachments, OPML outlines): all under a second.

LOW / NIT:
- No per-item cap on enclosures, categories or authors; MaxItems covers items and outlines only. Linear today apart from #552; worth a line in "Untrusted input" or a cap.
- `opml.go` WriteTo walks Outlines recursively with no depth bound: a hand-built cyclic or very deep tree overflows the stack. Parsed trees are bounded by MaxDepth. Fix: cap the depth and return an error.

Not covered: no corpus of real feeds; date parsing was read, not exhaustively probed; memory use against the documented 20x was not measured.

## #496 net/sysproxy: findings

Issue filed: **#554 (MEDIUM, security label)** the look-up URL handed to the portal and to WinHttpGetProxyForUrl keeps the https path and query (`sysproxy.go:343-350`), so a PAC script (WPAD included) sees them. Not verified: whether Windows or a portal backend strips the URL itself.

Read and found sound: the GVDB reader's bounds (offsets in uint64, item, name, depth and string-count caps), dconf profile and lock order, KDE parser, bypass matching, Windows struct layouts (WINHTTP_AUTOPROXY_OPTIONS, PROXY_INFO, IE config) for 386 and amd64, session locking and Close, macOS settings logic.

LOW / NIT:
- `desktop_windows.go` autoProxy: when ctx ends first, the goroutine stays until WinHTTP's own timeouts; with auto-detect on and a slow network these pile up one per new connection. Bounded, but worth watching in the Windows smoke test, along with how long a failed WPAD detection takes per request.
- Issue #496's text promised "watches for changes" and CFNetworkCopyProxiesForURL; the code re-reads on each request and reports PAC on macOS instead. The package doc is accurate; the issue text is not.

Not covered: nothing ran on Windows, macOS, a real KDE or GNOME session or a real portal (the Status says so).

## #495 app/build Windows resources: findings

Issue filed: **#553 (MEDIUM)** a version part over 65535 (tag v20261219, -Dversion=1.2.100000) makes Syso fail (`winres.go:292-295`), and because App embeds resources by default since 2.1, such a project can no longer build for Windows.

Checked by reading against the PE/COFF and VERSIONINFO layouts: resource directory levels and sort order, data entry relocations, COFF header, section header, symbol and string table, group icon entries, VS_FIXEDFILEINFO, string value lengths, padding. The package's own tests link a real exe and read it back.

LOW / NIT:
- `winres.go` WinResources doc says the .syso is written "for the duration of each Windows build"; `gosteps.go` ExeOptions.Windows and the code leave the file there. Fix the WinResources sentence.
- Behaviour change to be aware of: a default App build now leaves an untracked `zz_appbuild_windows_ARCH.syso` in the main package's folder, which sets vcs.modified in later Go builds until it is in .gitignore (documented on ExeOptions.Windows, less visibly on App). If the main package's folder is not writable, the Windows build fails where 2.0 succeeded. Consider a release-note line.

Not covered: no Windows machine, so Explorer, Properties and Task Manager display were not seen; rc.exe output was not compared byte for byte.

## #502 sys/assoc Open with and Reveal: OK

Checked: Exec expansion refuses field codes inside a longer argument (including `%%%f`), targets become absolute paths or URLs that start with a letter so none reads as an option, control characters refused, desktop file limits (count, size, depth), detached start with reaping, FileManager1 then portal then Open fallback, COM vtable slots and GUIDs for IAssocHandler, IEnumAssocHandlers and IShellItem, Launch Services calls and pool handling (PoolPush locks the thread).

LOW / NIT:
- `handlers_xdg.go` execTarget: a file: URL with no absolute path (`file:rel`, `file://localhost`) becomes an empty string argument to the program instead of an error. Fix: refuse a file URL whose path is not absolute.
- `handlers_xdg.go` findApp: OpenWith re-reads every desktop file to find one ID. Slow on systems with thousands of entries, not wrong.
- An Exec line such as `viewer --file=%f` is refused (documented); GIO accepts it. A functional gap, by design.

Not covered: Windows and macOS code not run; no real file manager or portal driven (the Status says so). winplan.go and windows.go registration belong to #497 and were not reviewed.

## #503 storage/kv/table: OK

Checked by reading: key encodings and their ordering proofs (Tuple escaping, Start/End/Prefix/Value bounds, unique and non-unique entry layout), Put's diff of old and new entries with all checks before the first write, Delete, paging cursor forwards and backwards, migrations with key moves, index build and drop on open, read-only open, Check. kv returns copies, so appended bounds and the Page cursor do not alias pages. The model, crash and key-order tests kill both mutants tried.

LOW / NIT:
- `doc.go` Status says "not yet reviewed"; #503 records an Opus review. Update the line.
- `schema.go` migrate holds every key, and the data of every moved record, in memory for the one open transaction. Fine for app-sized collections; worth a sentence under "Schema changes".

Not covered: no new randomized probe beyond the package's own; very large collections not timed.

## #494 crypto/age: OK

Checked: header parser (canonical base64, line lengths, size cap), MAC check order, STREAM reader and writer (truncation at each chunk boundary, last-chunk flag, empty and exact-multiple payloads, trailing data, 1-byte reads, Close twice, Write after Close), scrypt work factor limits on 32 and 64 bit, armor reader strictness, bech32, key file limits. CCTV vectors pass (run by the package tests).

LOW / NIT:
- `bech32.go:89-93` with `x25519.go:42`: a secret key string with U+212A (Kelvin sign) in place of `K` is accepted, because strings.ToLower maps it to ASCII `k` after the one-case check. Harmless (it decodes to the same key) but not canonical. Fix: refuse any byte over 0x7E before lowering.

Not covered: no interop run against the age or rage tools in this review (the Status records an earlier one on Linux).
