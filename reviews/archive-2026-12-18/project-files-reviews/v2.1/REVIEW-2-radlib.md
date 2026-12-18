# 2.1 review 2 (radlib-go), 2026-12-17

Reviewer: engineer-reviewer and engineer-security-auditor checks, run on Opus 5.5
(the same model as the author). This was a read-only review. I used my own
detached worktrees (/root/work/wt-rev2-{340,346,347,189}), pushed nothing and
merged nothing. I reviewed each branch from `git diff origin/v2...origin/<branch>`
at the head named below.

| Branch | Head | Verdict |
|---|---|---|
| v2-340-windows-tray-notify | c593b4c | **Approve with nits**: merge after 2.0. Run the real-machine list first |
| v2-346-ffi-callbacks | 0d19448 | **Approve with nits**: merge after 2.0 |
| v2-347-fontconfig-settings | 16abdca | **Changes required**: 2 blockers, both resource exhaustion from config files |
| v2-189-radlib-support | 71d5478 | **Changes required**: 1 blocker, NamedInstances amplification |

## Gates run (all by me, on this machine, linux/amd64)

Each branch got the same gates, scoped to the packages it touches:

- gofmt on the changed files.
- `go build ./...`.
- `go vet` for linux/amd64, linux/386, linux/arm64, darwin/arm64, darwin/amd64,
  windows/amd64 and windows/arm64.
- `go test -short -count=1`, again with GOARCH=386, and again with -race.
- `go run ./internal/apicompat -old origin/v2 -new HEAD`.

Every branch passes all of them.

apicompat results: 340: 0 failing, 84 compatible. 346: 0 failing, 6 compatible.
347: 0 failing, 2 compatible (font/fontconfig package added; sysfont.Preferred
added). 189: 0 failing, 2 compatible.

Extra runs:

- **346:**
  - `go test -count=3 -run Callback ./sys/ffi/dynlink` (without -short): passes.
  - The same run with `GOMAXPROCS=1 ... -count=2`: passes, in 13.9 s against 4.6 s. That is sysmon latency, not a deadlock.
  - `CGO_ENABLED=1 go test -race -run Callback`: passes.
  - `GOGC=1`: passes.
  - `TestAsmKeepsCalleeSaved` and `TestCallbackSlotTable` (without -short): pass.
- **Fuzzing (45 s, -parallel 2):**
  - fontconfig FuzzParse: 1.09M execs, no failure.
  - fontconfig FuzzDesktopValues: 218k execs, no failure.
  - sfnt FuzzFvar: no failure.
  - sfnt FuzzCmap: no failure.
- **Fuzzing missed the blockers below.** I found each one with a hand-written PoC test that lives only in my worktree.

Not run: no code ran on Windows or macOS. For those I read the code against
the Win32 and Cocoa/libSystem documentation, then built and vetted it. I did not
reach linux/arm64 hardware (the author ran it under qemu). I did not run a real
GNOME or KDE session.

Merge conflicts: every pair of these four branches conflicts only in
DECISIONS.md, which is append-only, so keep both sides. Everything else merges cleanly
(`git merge-tree`).

---

## v2-346-ffi-callbacks (0d19448): Approve with nits

What I checked:

**Hand-off correctness**

- I checked the request layout against the assembly: cbRequest offsets 0, 8, 16, 24, 88, 152, 160, 168 and 176, 208 bytes in all. The amd64 frame keeps BX and R12 at 208 and 216, past the request.
- The Treiber push uses CMPXCHG, or LDAXR/STLXR. The consumer only swaps the whole list, so there is no pop and no ABA problem.
- The dispatcher's lost-wakeup ordering is correct. It loads seq, then swaps the queue, then waits on seq. The C side pushes, then increments seq, then wakes.
- Results are written before a release store of `state`, which C reads with an acquire load (LDARW, or a plain MOVL under x86 TSO). After the store, cbServe touches the request only through the stale uintptr passed to wake, which is harmless.
- Spurious and EINTR wakes loop back to the state check. Panics and `runtime.Goexit` both release the C thread, through the defer in cbServe.

**ABI**

- amd64: the stack is 16-byte aligned at the libSystem CALLs on darwin. BX, R12 and BP are saved. R15 is not touched in -dynlink (verified by the test).
- arm64: R19, R20, R27, FP and LR are saved. X18 is not touched (Apple's platform register).
- `__ulock_wait`/`__ulock_wake` get the right arguments: op `UL_COMPARE_AND_WAIT|ULF_NO_ERRNO`, timeout 0 meaning infinite.
- Stack arguments are read from the C caller's SP: `16(BP)` on amd64 after popping the slot's return address, and the SP at entry on arm64.

**Deadlocks when the callback runs on a Go thread**

- On Linux, every ffi call enters the C side through `runtime.cgocall`. On darwin it is `syscall.syscall6`, which calls entersyscall. A thread blocked in a callback therefore always has its P retakable.
- I read `retake` in the go1.26.12 runtime, which has no `_Psyscall` any more but still has `setBlockOnExitSyscall`/`takeP`. With GOMAXPROCS=1, sysmon still hands the P off, and the test confirms it.
- No path in sys/ffi calls C through RawSyscall or asmcgocall without entering a syscall (grep). A callback can therefore never pin a running P or stall a stop-the-world.
- Both the dispatcher's wait (`Syscall6` futex / `syscall_syscall6` ulock) and the per-call goroutines release their P.

**Slot exhaustion**

ErrTooManyCallbacks is returned at 1024. Freed slots are reused oldest-first. Free is idempotent. A call to a freed slot gets zero results. All of this is tested.

**darwin**

- The path is built and vetted only; the main-thread rule is documented.
- The asm_test covers callee-saved registers for both darwin arches.

Findings:

1. **Should fix (docs).** sys/ffi/CALLBACKS.md:81 ("Thread rules") and callback.go:14.
   - **Gap:** the docs warn about thread-local state and the main thread, but not about **locks the calling thread holds**. With real re-entry (cgo), a handler that calls back into the same library re-enters on the same thread, so a recursive mutex works. Here the handler runs on another thread.
   - **Effect:** any library that holds a lock (recursive or not) while it invokes the callback deadlocks as soon as the handler calls an API of the same library that takes that lock. Examples: CoreFoundation/AppKit internals, GLib main-context dispatch in some paths, libraries that serialize with a recursive mutex.
   - **Fix:** add one bullet, "the handler must not call into a library that is still holding a lock while it calls back; re-entry happens on a different thread, so even recursive locks deadlock."
2. **Should fix (risk, darwin).** callback_darwin.go:5-10.
   - **Risk:** `__ulock_wait`/`__ulock_wake` are private SPI. Importing them directly is fine outside the store, but Mac App Store review flags private-symbol imports. CALLBACKS.md does not say this.
   - **Fix:** document it, or look up `os_sync_wait_on_address`/`os_sync_wake_by_address_any` (macOS 14.4+) at run time and fall back to `__ulock_*`. Add a DECISIONS line either way.
3. **Nit.** callback.go:238-252.
   - **Cost:** the dispatcher keeps one OS thread blocked in futex/ulock for the life of the process after the first NewCallback.
   - **Fix:** say so in CALLBACKS.md "Cost". The design is fine.
4. **Nit.** CALLBACKS.md "Platforms".
   - **Gap:** it does not mention indirect-branch hardening. On a Linux kernel with user-space IBT/BTI enforced for the binary, the slots would need ENDBR64/BTI c. Go binaries do not opt in today, so nothing breaks.
   - **Fix:** a one-line note keeps it from surprising anyone later.

Real-machine checks (already on #346; keep):

- darwin/arm64 and darwin/amd64: run TestLiveCallback*.
- An AppKit delegate callback on the main thread while the main goroutine is in an ffi call.

---

## v2-340-windows-tray-notify (c593b4c): Approve with nits

What I checked against the Win32 docs:

**Struct layouts**

- NOTIFYICONDATAW is 956/976 bytes (x86/x64), with szTip at 24/40, uVersion at 800/816 and hBalloonIcon at 952/968.
- ICONINFO is 20/32 bytes and GUID is 16. These are asserted in types_test.go, which also ran under GOARCH=386. windows/arm64 uses the x64 layout.

**Calling convention**

All calls go through LazyProc.Call. The runtime's stdcall clears LastError before each call, so the `Errno==0` test that TrackPopupMenuEx uses for "dismissed" is reliable.

**Message loop threading (internal/winshell)**

- The window is created, and GetMessage runs, on a goroutine locked to its OS thread. Setters post to it with PostMessage(wmRun), and callbacks run there.
- A Close from a callback returns at once. A Close during TrackPopupMenuEx (whose modal loop dispatches wmRun) is caught by `!t.closed` before click.
- The window is top-level (not HWND_MESSAGE), so it gets TaskbarCreated.
- `ChangeWindowMessageFilterEx` lets TaskbarCreated and the icon callback through UIPI.

**Callback and handle lifetimes**

- The WndProc is one `syscall.NewCallback`, made once per class, so it stays well under the 2000-callback limit.
- Icons are destroyed on replace and on remove. The shared IDI_APPLICATION icon is never destroyed.
- The DIB and mask bitmaps are deleted after CreateIconIndirect copies them. Menus are destroyed after each popup.
- Each balloon picture is destroyed when its balloon goes.

**Version 4 events**

NIN_SELECT/NIN_KEYSELECT are taken from LOWORD(lParam), with the anchor point from GET_X/Y of wParam (signed, so multi-monitor works). WM_CONTEXTMENU arrives for a right click. The setForeground/WM_NULL dance follows KB135788.

**Bounds**

IconPixels reads at most 256×256×16×16 pixels. PutUTF16 never splits a surrogate pair and always NUL-terminates.

Findings:

1. **Should fix (to settle on a real machine).** sys/notify/balloon.go:83.
   - **Problem:** each balloon gets a new icon uID, cycling through 1..65535. As far as I know, Explorer records notification-area icons per (exe path, uID) when no GUID is used: the IconStreams entries, and Windows 11's "Other system tray icons" list. A chatty program could then fill that list with one stale entry per notification.
   - **Fix:** alternate between two uIDs (or a small ring). That keeps the "late NIN_BALLOONTIMEOUT of a replaced balloon" protection, because only the previous icon can send late events.
   - **To settle it:** send 20 notifications on Windows 11, then open Settings > Personalization > Taskbar > Other system tray icons.
2. **Should fix (docs).** sys/notify/notify.go:386.
   - **Problem:** "Close ... Notifications already shown stay." is false on Windows. closeOn (balloon.go:136) deletes the icon, and the balloon/toast with it.
   - **Fix:** add "(on Windows the showing balloon is removed)" to Close, and to the "Windows" section.
3. **Should fix.** internal/winshell/window_windows.go:222-226.
   - **Problem:** Close ignores PostMessage's error and then waits on `<-w.done` with no bound. If the thread's queue is full (10,000 posted messages, for example from a hung callback), Close never returns. Post (line 174) also drops the wake-up silently when PostMessage fails; that part is documented and recovers on the next post.
   - **Fix:** if PostMessage fails in Close, retry it, or fall back to SendMessageTimeout/PostThreadMessage. Or document that Close can block while a callback is stuck.
4. **Nit.** sys/notify/balloon_windows.go:49 (send) and winshell Call.
   - **Problem:** when ctx ends first, Send returns ctx.Err() but the balloon may still show later, and emit events for an ID the caller thinks failed.
   - **Fix:** document it on the Windows section, or have sendOn check a cancelled flag.
5. **Nit.** sys/tray/shell_windows.go:41/53.
   - **Problem:** New fails with ErrUnavailable when Explorer is not up yet. That is documented, but it is the common case for a program started at login.
   - **Fix:** consider an Options field (or a doc example) that retries on TaskbarCreated. Not needed for 2.1.
6. **Nit.** SetImage/SetAttention (shell_windows.go) and balloon send keep the caller's `image.Image` and read it later on the window thread.
   - **Fix:** say "the image must not change after the call".

Real-machine checks for #340:

- Win 10 and 11, x64 and arm64: tray icon appears; left click runs OnActivate.
- Right click and the menu key open the menu; the menu closes on an outside click.
- Restart Explorer: the icon comes back.
- An elevated program still gets clicks.
- Passive hides the icon; NeedsAttention swaps it.
- A balloon shows as a toast; a click gives DefaultAction then ClosedDismissed; replacing a balloon gives ClosedUnknown.
- The tray-icon settings list after 20 notifications (finding 1).
- Per-monitor DPI at 150%.

---

## v2-347-fontconfig-settings (16abdca): Changes required

What I checked:

- The XML reader: entities are not expanded and nesting is capped at 64.
- Include handling: depth, maxFiles, maxBytes, `seen`, no blocking on FIFOs (O_NONBLOCK plus a mode check after open), and missing or malformed includes go to Skipped.
- The rule engine against FcConfigSubstitute semantics: qual, the edit modes and binding of the matched index.
- `globMatch` is O(len(g)·len(s)).
- ReadDesktop:
  - The KDE files are capped at 1 MiB, with a Scanner buffer of the same size.
  - The portal falls back from ReadOne to Read, and the variant-in-variant reply is unwrapped by sys/dbus `Decoder.Variant`.
  - Values are type-asserted, so a hostile bus value is ignored.
  - Sizes and scales are range-checked to 0..1000 and 0..100.
  - Programs, dconf and gsettings are never used.
- sysfont bounds the desktop read at 2 s.

DECISIONS records the Stable sysfont behaviour change on Linux.

Findings:

1. **Blocker (resource exhaustion).** rules.go:393 and rules.go:306-324.
   - **Problem:** the rule work budget (`maxWork`, 4M) counts **values**, but each compare costs O(string length). EqualFold, Contains and ToLower all scan the whole string. One `<edit>` can make the family list 64 strings of 64 KiB, and every later rule's test scans all of them.
   - **PoC (Parse, then Substitute):** a 4.5 MB file with 2000 such rules made **one Substitute call take 11.2 s**, while using only ~3% of maxWork. Scaled to the budget (~30k rules within 8 MiB), that is minutes per call.
   - **Who is exposed:** sysfont.SansSerif, Monospace and Preferred call Substitute, so any program that uses default fonts on Linux would hang at start. The package doc's promise, that files written by anyone who can write the home directory are bounded, does not hold. It also breaks API.md "Limits and budgets" ("the work budget covers it").
   - **Fix (either):**
     - (a) cap value strings at parse time; family names and lang tags are short, so 1 KiB is generous.
     - (b) charge `len(string)` bytes to the budget in `apply`/`match`. Prefer (a) plus a byte-based budget.
   - **Test:** add a PoC-style test with a time or work assertion.
2. **Blocker (resource exhaustion).** load.go:444 (include of a directory).
   - **Problem:** `seen` records files, not directories. Each `<include>dir</include>` lists the directory again, with up to maxDirEntries (10,000) entries, and only maxDirEntries per listing is bounded.
   - **PoC (Load, real file system):** an 840 KB fonts.conf with 20,000 includes of one directory of 9,999 files took **Load 88.8 s**. A full 8 MiB file is about 15 minutes. This hangs any process calling sysfont.Dirs or Scan on Linux.
   - **Fix:** mark directories in `seen` (a second include of the same directory adds nothing anyway, because its files are seen), and/or charge directory entries to a total budget across Load.
3. **Should fix.** xml.go:35 and load.go:269.
   - **Problem:** the comment says "the tree is no larger than the file". It is not. An 8 MiB file of `<a/>` allocated **960 MB** in Parse (2.3 s), and left **2,097,132 entries in Skipped**, because every unknown element adds a formatted string. This is linear, but a ~115× amplification and well past the spirit of MaxBytes.
   - **Fix:** cap Skipped, for example at 1000 entries plus one "… and N more". Count elements (or nodes) against a limit such as 1M and return ErrTooLarge. Fix the comment.
4. **Should fix.** fontconfig.go:102-142, used from sysfont.go:203.
   - **Problem:** Rejected tries every glob against every file, twice per file (path and real path). 7 MiB of star-heavy globs gives **3 ms per Rejected call** (PoC), which makes Scan of 5k fonts slower by about 30 s.
   - **Fix:** cap the total glob bytes, or the glob count (for example 1024 globs), or pre-filter on the glob's literal suffix.
5. **Should fix (API/behaviour, needs lead decision).** sysfont.go:326/331 and settings.go.
   - **Behaviour change:** in the Stable package, SansSerif and Monospace now open a D-Bus session connection, and may block up to 2 s (desktopTimeout) on first use. Dirs and Scan now read config files.
   - **Recorded so far:** DECISIONS records it, and the outlinetext and fontset tests had to move under IsolatedMain.
   - **Downstream:** radui tests that reach sysfont will now touch the real session bus, and UI startup can stall for up to 2 s with a slow portal.
   - **Fix:** document the first-call cost on SansSerif and Monospace. Consider an opt-out, for example `RADLIB_SYSFONT_NO_DESKTOP=1` or a package-level setter. Check radui's test suite on this branch before merging.
6. **Nit.** desktop.go: ReadDesktop with a ctx that has no deadline makes up to 7 sequential portal calls, each with the 25 s sys/dbus default, so up to about 3 minutes.
   - **Fix:** say "each call" more loudly in the doc, or bound the whole read.

Real-machine checks: GNOME (portal), KDE Plasma 6 (kdeglobals and portal fallback), and a system with no portal. Compare against `fc-match` for sans-serif, serif and monospace on Fedora and Arch configurations, not only Ubuntu.

---

## v2-189-radlib-support (71d5478): Changes required

What I checked:

- **Bounds:** `nAxes` ≤ 64 because `vf` is nil otherwise, so `off + nAxes*axisSize` cannot overflow even on 386. Each record is `fv.slice`d, and the loop stops at the table's end. `size >= 4+4*nAxes` is checked before reading the coordinates. Coordinates are read for the parsed axes only, which are a prefix of the record even when axis parsing stopped early.
- **Count:** capped at 1024.
- **Tests:** the fuzz invariant was added, and the oracle values match the upstream instance lists.

Findings:

1. **Blocker (amplification).** variation.go:168 and 174.
   - **Problem:** each instance calls `f.Name` twice. Name scans up to 65,535 name records; `u16` reads past the end return 0, so a declared count of 65,535 costs the full scan even in a tiny table. Name then decodes the winning string, up to 64 KiB, into a **new** string each time.
   - **PoC (76 KB font):** fvar with 1024 one-axis instances of 8 bytes, all naming ID 2. The name table declares 65,535 records, with one Mac record pointing at a 65,535-byte high-ASCII string. **NamedInstances: 1.15 s, 448 MB allocated, about 200 MB retained** (1024 strings of 196,605 bytes).
   - **Why it blocks:** that is roughly 2,600× the input in memory, quadratic in (instances × name size), and against API.md "must not be quadratic". radui will call this on every variable font it lists.
   - **Fix:** memoize Name per NameID within the call. Hostile fonts can also alias distinct IDs to the same string, so in addition cap each instance name (for example at 256 UTF-16 units), or keep a total decoded-bytes budget for the call, returning "" past it.
   - **Test:** add a test like the PoC with an allocation bound.
2. **Nit.** variation.go:170.
   - **Problem:** duplicate axis tags in a hostile fvar overwrite each other in `Coords`. This is harmless, because Instance is keyed by tag the same way.
   - **Fix:** say so in a comment.

---

## Cleanup

All four worktrees, with the PoC tests they hold
(`zz_rev2_poc_test.go` in 189 and 347), and /root/work/rev2/fcpoc are
removed after this review. To reproduce, use the descriptions above.
