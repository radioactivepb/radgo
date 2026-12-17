# Big review: radlib-go v2 (origin/main...origin/v2)

Reviewer: engineer-reviewer (Opus 5.5), 2026-12-14. Brief: ~/work/rules/bigreview.md.
Tree: origin/v2 79be4880 (75 commits over origin/main; 946 files, mostly the /v2 import rewrite, ignored). Worktree ~/work/wt/bigreview-v2-radlib. Fix branch `review/v2-big` (off origin/v2), pushed.

Scope: locked breaks L1 (notify/tray `New(ctx, *Options)`), L2 (text/atom -> text/intern), L3 (#222 CallTimeout); fold-ins net/socks, net/netrc, auth/sasl, net/ftp, sys/pty, encoding/terminfo, text/vt; new encoding/ics, sys/trash, font/color `ClipBox`; release/v2.0.0-notes.md. The prior per-PR reviews and the two v2 bug hunts (bughunt-v2-radlib-net.md, bughunt-v2-radlib-term.md) were not redone; the time went to cross-package consistency, the packages merged after the bug hunts (ics, trash, ClipBox), and the docs and notes.

## Verdict

**Approve with fixes** (the fixes are on `review/v2-big`). The code is in good shape: no correctness blocker found, and every gate passes. The real problem was the release notes: they listed only one of the three locked radlib breaks and none of the nine new packages. That is fixed. One API point needs a lead decision before the tag: `sys/trash.Move` has no ctx (F2). Another doc fix needs a decision shared with radui: Stable packages say "v1 compatibility promise" (F3).

## Findings

| # | Sev | file:line | What | Fix | State |
|---|-----|-----------|------|-----|-------|
| F1 | High (docs lie) | release/v2.0.0-notes.md | The notes had one bullet (#222). Missing: the upgrade steps (module path), L1 notify/tray `New(ctx, *Options)`, L2 text/atom -> text/intern, the nine new Experimental packages and what each was tested against, `ClipBox` and `sixel.DecodeOptions`, the untested platforms, and notify `New` keeping 5 s per backend attempt. | Rewritten from the code, api-breaks.txt, PLAN and DECISIONS. | **Fixed** 1c44a021 |
| F2 | Medium (needs lead) | sys/trash/trash.go:106, portal_linux.go:28 | `Move(path)` takes no ctx, but inside Flatpak/Snap it makes a D-Bus call to the Trash portal (activation included) that can wait up to a fixed 2 minutes. API.md says anything that waits on another process takes ctx first. The DECISIONS line for #214 ("No context variant: a local rename ... as fast as os.Rename") was written before the portal route was added in the fix round, so its reason no longer holds. On Windows, IFileOperation on a large folder also takes a while. | The package is new on v2 and Experimental, so this is not a 2.0 break. Either change it to `Move(ctx, path)` before the tag (ctx replaces portalTimeout on the portal path, and is checked before the rename on the XDG path), or add `MoveContext(ctx, path)` later. I recommend `Move(ctx, path)` now: it matches `fileop.Copy(ctx, ...)` and every other sys/ call that waits on a service. Not changed (API choice). | Open, lead |
| F3 | Medium (docs) | 132 package docs, e.g. text/intern/intern.go:14; README.md:47-52; API.md:221,239 | On v2, every Stable package doc says "Stable: inside the v1 compatibility promise", and the README says "inside the v1 compatibility promise ... until v2". At v2.0.0 this is wrong. | Mechanical: `sed 's/inside the v1 compatibility promise/inside the v2 compatibility promise/'` over the package docs, plus the README and API.md wording. API.md is the same file in radui, and radui has the same text, so do both repos in one docs batch. Wording choice: "v2", or version-free ("this major version's"). TestPackageStatus only checks the `Stable:` prefix. | Open, lead (cross-repo) |
| F4 | Medium | encoding/ics/time.go TimeProperty | A time in `time.Local` (such as `time.Now()`) was written as `DTSTART;TZID=Local:...`, and a `FixedZone` with no name as `TZID=`. No reader (Google, Outlook, Apple, or this package's own default resolver for "") can resolve either, so events silently land at the wrong time or fail to import. This was #213 review finding 6, left open. | Such times are written as UTC with a Z (the same instant). Documented, with test TestTimePropertyLocal; DECISIONS line. | **Fixed** 315ee921 |
| F5 | Low | api-breaks.txt (notify CallTimeout behaviour line) | Said zero gives "DefaultCallTimeout (25 s) for New's setup requests". The code (bug hunt V1) keeps 5 s per backend attempt for New, as the godoc and PLAN say. | Line corrected. apicompat is unchanged (behaviour lines are not checked). | **Fixed** 1c44a021 |
| F6 | Low | sys/trash/trash.go package doc | Two `# Status` sections saying the same thing. | Merged into one; the `Experimental:` marker is kept. | **Fixed** 45f25e0d |
| F7 | Low | text/vt/options.go:21-24 | `MaxImageBytes`: negative silently means the default (screen.go:350). In most radlib Options (ics, netrc, ftp, sixel and 42 files), negative means no limit, so a caller would expect that here. | Doc now says "zero or negative means DefaultMaxImageBytes; there is no no-limit setting". Bounded either way, so no behaviour change. | **Fixed** (doc) 1c44a021 |
| F8 | Low | PLAN.md 2.0 section | Had no lines for encoding/ics, sys/trash or font/color ClipBox, which are merged into v2. | Added. | **Fixed** 1c44a021 |
| F9 | Nit | sys/pty/pty.go:80, auth/sasl/sasl.go:65, sys/trash/trash.go:94 | There are three ways of building `ErrUnsupported`: `internal/errs.Unsupported`, a custom type with `Is`, and `fmt.Errorf("%w", errors.ErrUnsupported)`. All three match `errors.ErrUnsupported`, so callers see no difference. | Optional: use `errs.Unsupported` everywhere for one pattern. Not changed. | Open |
| F10 | Nit | encoding/terminfo/terminfo.go:61 | `DefaultMaxSize` is a fixed ceiling with no Options field. API.md names such things `Max...` (the break list's `dbus.MaxDepth` reasoning), and `Default...` implies an override. | Additive later if wanted (a `ParseOptions`). The 32 KiB ncurses limit makes an override pointless, so it can stay as it is. | Open |

## Consistency checked across the new packages (holds)

- **Options:** each is `*Options` with nil meaning all defaults: socks `NewDialer(url, *Options)`, netrc `Lookup(host, *Options)`, ftp `Dial(ctx, addr, *Options)`, pty `Start(c, *Options)`, ics `Parse/NewDecoder(..., *Options)`, vt `NewScreen(c, r, *Options)`, notify and tray `New(ctx, *Options)`. Every field doc states what zero means. Limits are `DefaultMax...` constants, with zero meaning the default and negative meaning no limit (ics, netrc, ftp, sixel). vt is the exception, now documented (F7). sasl takes `Credentials` by value, and terminfo `Install(dir, name, b)` is positional; both are fine with no options.
- **Errors:** every string has the package prefix. Every limit error wraps `ErrTooLarge` (ics, netrc, ftp, terminfo). Typed errors are pointers: `*socks.ReplyError` (matches `ErrHandshake`), `*ftp.ReplyError` (`Temporary`), `*ics.SyntaxError`. The `ErrUnsupported` sentinels all match `errors.ErrUnsupported` (F9).
- **Context:** first on everything that does network I/O (socks DialContext, every ftp method, notify, tray, keyring). No ctx is stored in a struct. Pure parsers (ics, terminfo, netrc.Find, sasl) take none, as they should. trash is the one gap (F2).
- **Injectable dialers:** ftp `Options.Dial` and socks `Options.Dial` have the same signature, so `socks.Dialer.DialContext` plugs straight into ftp. netrc gives `Entry` and ftp takes `User`/`Password`/`Account`, with no import between the packages.
- **Callbacks:** all are `On...` fields, and each says which goroutine calls it (ftp OnCommand/OnReply, vt OnReply/PointerShapeKnown).
- **Status lines:** every new package has `Experimental:`, a README row and an example_test.go.

## Riskier code read (beyond the earlier reviews)

- **L3 keyring/notify:** `bound()` gives zero = 25 s and negative = none, and a ctx deadline wins. In notify, `attempt()` gives each backend 5 s when CallTimeout is zero and ctx has no deadline, and a positive CallTimeout bounds each request instead. This matches the godoc, PLAN and (after F5) api-breaks. No `RecommendedCallTimeout` is left in code or docs, outside history.
- **sys/trash XDG:** the item is never resolved, only its parent. The $topdir/.Trash checks (sticky, not a link, owned by root or the user) and `ownDir` hold. The .trashinfo is O_EXCL first, then a pre-existing files/ entry is skipped, then renameat2 NOREPLACE with EEXIST retry and EXDEV giving ErrNoTrash. The UTF-8-safe 255-byte name cut and percent-encoding are correct. The renameat2 numbers match the kernel tables.
- **sys/trash Windows:** the IFileOperation vtable indices (5, 18, 21, 22) and the IFileOperationProgressSink indices (PreDeleteItem 11, PostDeleteItem 12) are checked against the SDK headers. The PreDeleteItem guard also covers the fallback in which SetOperationFlags drops FOFX_RECYCLEONDELETE. Not run (untested).
- **sys/trash macOS:** the URL is built from Lstat (a link stays a link), and invalid UTF-8 is refused. Not run (untested).
- **encoding/ics:** unfolding is linear, and limits are checked before each append. Parameter lists count against MaxParams. Writing escapes, quotes and refuses control characters, and nesting is limited to 64. DURATION has overflow guards. The default TZID resolver goes through `time.LoadLocation`, which refuses `..` and absolute names.
- **font/color ClipBox:** a thin wrapper over the clip path Extents already uses. `colr` is a value, so a font without COLR returns false. Tests cover formats 1 and 2 and truncated data.
- **auth/sasl:** checked the PLAIN NUL check, the OAuth 0x01 check, OAUTHBEARER saslname escaping and port range, the XOAUTH2/OAUTHBEARER error-challenge replies, and the LOGIN two-step exchange.
- **net/socks:** checked the RFC 1929 255-byte limits, refusal of NUL in SOCKS4 fields, refusal of zones, and that ctx cancellation unblocks the handshake via AfterFunc and SetDeadline.
- **sys/pty:** checked the ErrStdin rule, that Setsid/Setctty/Ctty=0 keep the caller's other SysProcAttr fields, and that the controller is closed when Start fails.
- **encoding/terminfo Install:** checked name validation, the write confined to os.Root, and the O_EXCL random temporary file. The final rename is still `os.Rename` (the TODO is for go1.25; go.mod says 1.24).
- **text/atom fix from main:** the 82fc4573 NewTable doc fix reached text/intern. origin/main has nothing that origin/v2 lacks.

## What I fixed (branch review/v2-big, pushed)

- 45f25e0d sys/trash: one `# Status` section in the package doc (F6)
- 315ee921 encoding/ics: TimeProperty writes time.Local and unnamed zones as UTC, with a test (F4)
- 1c44a021 v2 docs: completed the 2.0 release notes (F1); notify CallTimeout line in api-breaks.txt (F5); PLAN 2.0 lines (F8); vt MaxImageBytes doc (F7); DECISIONS line for F4

## Gates

On origin/v2 79be4880 (before the fixes), with HOME and XDG_* sent to /tmp:
- `CGO_ENABLED=0 go build ./...` BUILD-OK; `GOARCH=386`, `GOARCH=arm64`, `GOOS=darwin`, `GOOS=windows`, `GOOS=freebsd` `go build ./...` all OK
- `go vet` over the 14 scoped packages: VET-OK
- `CGO_ENABLED=1 go test -race -count=1` for auth/sasl, encoding/ics, encoding/terminfo, net/ftp, net/netrc, net/socks, sys/pty, sys/trash, text/vt, text/vt/keys, font/color, sys/notify, sys/keyring, sys/tray, text/intern and image/sixel: all ok (text/vt 73.8 s)
- `GOARCH=386 go test -short -count=1` for the same packages: all ok
- `go run ./internal/apicompat -only-breaks`: `summary: 0 failing, 7 allowed, 0 experimental (not failing), 73 compatible; allowlist: 2 behaviour-only lines (not checked), 0 unused API lines`

On review/v2-big 1c44a021: build OK; vet (ics, trash, vt) OK; `-race` for ics, trash, vt and internal/apicompat ok; 386 `-short` for ics, trash and vt ok; `GOOS=darwin` and `GOOS=windows` `go vet ./sys/trash` OK; arm64 build OK; apicompat result the same as above.

Not run: nothing on a real Mac, Windows machine or desktop session (trash Windows and macOS, pty macOS, notify, tray and keyring against real services all remain untested). No fuzzing this pass (ics was fuzzed in its review).
