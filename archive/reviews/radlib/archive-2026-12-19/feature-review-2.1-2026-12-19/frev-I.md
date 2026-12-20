# 2.1 feature review: frev-I (radui-go, origin/v2.1 f59ad23)

Reviewer: engineer-reviewer, Claude Fable 5.2, medium effort. Dec 19 2026. Post-merge review, read-only; probes ran in a detached worktree (removed).

Overall verdict: **Changes required** for #282 and #290 (one MEDIUM each, filed); the other five are OK with LOW notes.

## #282 custom title bar: findings
- Filed **#312 (MEDIUM)**: a hidden or removed `widget.TitleBar` leaves its drag areas on the window (`widget/root.go` publishTitleBar, `widget/titlebar.go` Arrange/publishAreas). Probe test fails; in the issue.
- LOW `widget/titlebar.go` publishAreas: a full-window layer that takes no input (widget/inspect's overlay) is published as TitleBarClient over the whole bar, so the window cannot be dragged while the inspector shows. Fix: skip layers whose widget refuses the hit test. (Noted in #312.)
- LOW `window/wayland_linux.go:1194`: the wheel over a TitleBarDrag area is dropped on Wayland (pointer counts as outside the content), while X11 lets it through on purpose (`x11titlebar_linux.go` "the wheel scrolls the app's title bar"). Fix: deliver axis events while the hit part is the app's own title area.
- NIT `window/cocoatitlebar_darwin.go` titleBarPress: a middle press on a drag area reaches the app on macOS (returns false for evOtherDown) but is swallowed on X11; docs say presses on a drag area do not reach the app.
- Checked: X11 press/release swallowing, pointer-lock precedence, area cap (256) and locking, Windows NCCALCSIZE/NCHITTEST/HTMAXBUTTON path by reading, adjustRect used at every former AdjustWindowRectExForDpi call. TestX11CustomTitleBarE2E passes on Xvfb. Mutation (first area wins instead of last) fails the tests.

## #290 macOS keep running, reopen: findings
- Filed **#313 (MEDIUM)**: `menu_darwin.go:117-120` queues the CloseEvents before the QuitEvent, so a refusing OnClose cannot call the quit off; the app quits when that window closes later. Probe test fails; in the issue. The existing test only covers the other order.
- Checked: waits no longer spin with no window (nothingToWaitFor on all four backends), ctx cancel wakes an empty loop, posts to a retired Root still run, second-launch message reopens a window. Cocoa delegate code read only.

## #280 widget/inspect: OK
- No HIGH/MEDIUM. Inspect() does not touch the Root's access caches (describeAccess with id 0 registers nothing). Overlay re-push after a layer is pushed above it does not move focus (Overlay layers keep no prevFocus).
- LOW: flash timers (`inspect.go` flash) are not cancelled by Hide/Detach; they only clear boxes, harmless.
- Tests pass with -race and on 386.

## #286 ScreenPosition / SetScreenPosition, StateKeeper position: OK
- No HIGH/MEDIUM. Saved-state bounds (position, monitor name) checked; placement clamps into the work area; coordinates bounded before X11's INT16.
- LOW `window/position.go` ScreenPosition doc: says ok is false for a closed or hidden window; a minimized window on Windows returns GetWindowRect's parked -32000 values with ok true. StateKeeper is not affected (it reads only while normal). Fix: return false while Minimized, or say so.
- Not proven (no window manager on the box): restore right after map under a reparenting WM relies on the WM honouring a ConfigureRequest without PPosition/USPosition in WM_NORMAL_HINTS (`x11_linux.go` sendSizeHints sets neither). Mutter and KWin do by default; some WMs do not. Worth one line in the smoke list.
- TestX11ScreenPositionE2E passes on Xvfb. Mutations (state guard, frameSlack) fail the tests.

## #287 reduced motion: OK
- No findings. Tween's synchronous fn(1) path is safe in the one caller (motion.start uses a token). Portal value readers reject wrong types; Watch updates under the mutex. Mutation of the portal reader fails the tests.

## #243 widget/tray (first slice): OK
- **Hunter's note, wake goroutine without Tray.Close: LOW, not a bug to file.** One goroutine per Tray, ticking every PollEvery. After the loop ends the `posted` flag stays set, so it posts at most once more and then only does a failed CompareAndSwap per tick; nothing grows. It does pin the Root and Tray for the life of the process. The doc says Close stops the timer and the example defers it. Optional hardening: stop the goroutine when RunApp's loop ends, or document "Close before RunApp returns".
- LOW test gap: removing `close(t.stop)` from Close fails no test (`tray.go` Close). Add a test that the wake goroutine ends on Close.
- LOW `tray.go` click: an item removed by SetMenu still runs its Action if its click was already queued.
- Tests isolated (IsolatedMain, private bus). Mutation (ignore Disabled) fails the tests.

## #248 widget/print (Linux portal slice): OK
- No HIGH/MEDIUM. Temp PDF is unlinked before use and closed on every path; paper size from the portal is bounded (10 to 10000 mm, NaN rejected); ctx checked before and after the dialog; non-Linux returns ErrUnavailable.
- LOW test gap: removing the "ctx's error wins" check in `print_portal.go` portalErr fails no test, so the test added in 4c8c328 does not pin it.

## Gates run
- `go test -short`, `-race`, `GOARCH=386` on widget/tray, widget/print, widget/inspect: pass.
- Targeted `-run` tests in window and widget for title bar, position, motion, keep-running, StateKeeper: pass.
- `GOOS=windows` and `GOOS=darwin go vet` on window, widget, tray, print, inspect: clean.
- apicompat -only-breaks against the worktree: 0 failing.

## Not covered
- Nothing ran on Windows, macOS, a real Wayland compositor or an X11 window manager; Win32 and Cocoa code was read only.
- radlib's side of printing (#543 portal Print) and sys/tray backends.
- Full widget/window suites and -race on those two packages (box limits).
- Per-symbol "Experimental" markers in Stable packages were left alone: DECISIONS (2026-12-18, #251) records them as kept at Josh's request.
