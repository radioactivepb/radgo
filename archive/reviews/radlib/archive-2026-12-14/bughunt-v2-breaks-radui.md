# Bug hunt: 2.0 API breaks (radlib v2) and radui main...v2

Reviewer: engineer-reviewer + qa, Opus 5.5, 2026-12-14.
Trees: radlib-go origin/v2 d645313e (worktree wt/bh2-brk), radui-go origin/v2 2f4126a (worktree wt/bh2-ui).
Scope: radlib sys/keyring, sys/notify, sys/tray (#192, #222), text/intern (#195), internal/apicompat (dep-major paths);
radui everything in origin/main...origin/v2 (#119 radlib/v2, #120 Grid.ColGrow, #121 NewDialog, #97 Tree.Label, apps/notes).
Open issues checked (radlib, radui): no duplicates (radlib #50 is the real-desktop test of notify/tray, not these).

**Count: 0 high, 1 medium, 4 low.** No bugs found in radui's #97/#119/#120/#121 changes.

| id | sev | package | file:line | bug | proof | fix | on main? |
|----|-----|---------|-----------|-----|-------|-----|----------|
| V1 | medium | sys/notify | sys/notify/notify.go:226, freedesktop.go:78, portal.go:30 | With the #222 default, `notify.New(context.Background(), nil)` waits 25 s per setup attempt (was a fixed 5 s): a stuck freedesktop server with a working portal blocks New for 25 s before the fallback; both stuck: 50 s; sandboxed (portal, freedesktop, portal again): up to 75 s. Apps call New at startup. | probe P1: `New(Background, nil): err=<nil> after 25.025s`, backend portal (main: 5 s by freedesktop.go:76 / portal.go:31 on main) | S | no (v2 only) |
| V2 | low | apps/notes (radui) + sys/notify | radui apps/notes/main.go:143-144; radlib sys/notify/notify.go:213-220 | A ctx deadline covers all of New, so the fallback gets nothing left. Notes passes a 5 s ctx "like v1's fixed 5 s", but v1 gave each attempt its own 5 s: a stuck freedesktop server now means no notifications in Notes, where v1 fell back to the portal. | probe P2: `New(2s deadline, nil): err=notify: no notification service after 2.002s` with a working portal on the bus | S | no |
| V3 | low | sys/notify, sys/tray | notify/freedesktop.go:71, portal.go:26, tray/sni.go:78; doc notify.go:214 | New's doc says "ctx bounds the connection", but the bus is dialled with `dbus.SessionClient()` (fixed 2 s, ignores ctx). A canceled ctx gives `ErrUnavailable` from notify.New, while tray.New gives `context.Canceled`; the two #192 siblings disagree. | probe P3: `New(canceled): err=notify: no notification service (is ErrUnavailable: true)`; tray TestNewCanceledContext only checks err != nil | S | no |
| V4 | low (doc) | sys/tray | sys/tray/sni.go:64-66 | Doc says New stops after 5 s "as dbus.DialContext does with its default"; DialContext's default is 2 s (sys/dbus/dbus.go:145). | reading | S | no |
| V5 | low | text/intern | text/intern/intern.go:32-46 | NewTable with a duplicate name leaves a phantom atom: `NewTable("a","a","b")` has Len 3, String(2)="a", IsFixed(2)=true, Lookup("a")=1. The doc says both "names[i] gets Atom(i+1)" and "Duplicate names share the first atom", which contradict each other. | probe: `Len=3 Lookup(a)=1 String(2)="a" IsFixed(2)=true Lookup(b)=3` | S (doc) | yes (text/atom, unchanged code) |

## Details

### V1: notify.New startup wait grew from 5 s to 25 s per attempt (medium)
On main, openFreedesktop and openPortal each used `context.WithTimeout(context.Background(), 5*time.Second)`. On v2 each setup request uses `bound(ctx, o.CallTimeout)`, and #222 made a zero CallTimeout mean DefaultCallTimeout (25 s). `open()` (freedesktop.go:24-47) tries up to three backends in a row. Worst case with Background ctx and nil/zero options: 25 s (stuck freedesktop, live portal), 50 s (both stuck), 75 s (sandboxed: portal, freedesktop, portal). That is 5x the v1 wait. The DECISIONS #192 entry said the setup bound would follow keyring; #222 then changed what zero means, and nobody re-checked New's startup cost. apps/notes worked around it (see V2); other apps moving to v2 will not know to.
Fix (S): when CallTimeout is zero, give New's setup requests their own shorter default (the v1 5 s, as tray keeps), and keep 25 s for Send/Withdraw/Capabilities. Or at least document "New may take up to 3x CallTimeout" and add it to the v2.0.0 migration notes.

### V2: a ctx deadline starves the fallback; Notes loses notifications (low)
notify.go:213-220 says a ctx deadline replaces the bound, so the whole New shares one deadline. apps/notes/main.go:143 passes a 5 s ctx. With a stuck freedesktop server, the 5 s goes on GetCapabilities and the portal fallback runs with an expired ctx: ErrUnavailable, so `a.notify` stays nil. On main, freedesktop timed out after 5 s and the portal then had its own 5 s. The comment in main.go ("bounded like v1's fixed 5 s") is wrong.
Fix (S): in Notes, `notify.New(context.Background(), &notify.Options{..., CallTimeout: 5 * time.Second})`, which bounds each attempt the way v1 did. Optionally document the shared deadline in notify.New.

### V3: ctx and the connection; canceled-ctx error (low)
`dbus.SessionClientContext(ctx)` exists, but notify and tray use `SessionClient()`, so ctx does not bound the dial (at most 2 s). notify.New turns every setup failure, a canceled ctx included, into ErrUnavailable. A caller that cancels New on shutdown cannot tell "no service" from "I canceled", and tray reports the cancellation as ctx.Err(). Fix (S): dial with SessionClientContext(ctx), and return ctx.Err() from New when ctx is done.

### V4: tray doc says 5 s, the dial default is 2 s (low, doc)
Text-only fix.

### V5: intern duplicate seeds (low; also on main)
Pick one rule: either keep the phantom slot and say "names[i] gets Atom(i+1); a duplicate's slot maps back to the first" (String of the phantom is the name, so it is harmless), or skip duplicates and drop the "names[i] gets Atom(i+1)" promise. This is the text/atom code renamed, so it is on main too. No callers in radlib or radui.

## Checked, no bug found
- keyring #222: `bound()` zero means 25 s, negative means no bound, a caller's deadline wins; the prompt wait stays ctx-only (prompt() waits on the caller's ctx, and k.call bounds only the Prompt request); Close uses a fixed 2 s. Open copies *o. macOS ignores CallTimeout as documented.
- tray #192: nil o, copy of *o, the 5 s default only when ctx has no deadline, re-registration uses its own 5 s ctx (not New's canceled one), and the stuck-watcher path closes the bus (no leak).
- notify #192: failure paths close the bus. The Subscribe cancel funcs are local; no stored ctx.
- apicompat dep-major: canonIn/majorBase logic. `go run ./internal/apicompat -dir ../bh2-ui -only-breaks` gives `0 failing, 3 allowed, 0 experimental, 130 compatible; 0 unused API lines`.
- radui #121: Alert/Confirm/Prompt keep main's button order (Cancel, then confirm), Default (the primary button), Escape (OnCancel, which is the cancel button's Click, then done(false)), focus (ShowDialog focuses the first focusable widget; Prompt focuses the field), and a callback that runs once after the dialog closes. Close is idempotent (Root.Pop ignores a layer that is gone). The NewDialog, Grid.Grow and Tree.Label migrations all fail to compile rather than change behaviour silently (no silent trap). No leftover radlib v1 imports. README prose names radlib packages without /v2 (cosmetic).
- radui builds for linux, windows and darwin/arm64 with CGO_ENABLED=0.

## Not verified / risks
- Real-machine behaviour is untested (fake D-Bus services only). Risk (no proof): a Secret Service that holds back a method reply while it shows its own confirmation dialog, rather than using a Prompt object (KeePassXC's access confirmation may do this), would now fail after 25 s with Background ctx, where 1.x waited. Check on a real KeePassXC or KWallet setup (radlib #50 area).
- Probe files (zz_probe_test.go in sys/notify and text/intern of wt/bh2-brk) are not committed.

## Commands
- radlib: `CGO_ENABLED=1 go test -race -count=1 ./sys/keyring ./sys/notify ./sys/tray ./text/intern ./internal/apicompat`: all ok. `GOARCH=386 go test -short -count=1` on the same packages: ok.
- radlib probes: `go test -count=1 -run Probe -v ./sys/notify ./text/intern` (output above).
- radui: `CGO_ENABLED=0 go build ./...`, plus GOOS=windows and GOOS=darwin GOARCH=arm64: ok. `CGO_ENABLED=1 go test -race -count=1 ./widget/ ./apps/notes/`: ok (widget 429.7 s, notes 5.2 s). `GOARCH=386 go test -short -count=1` on the same packages: ok.
