# Review: fix/v2b-vt-sixel and fix/v2b-ftp-ics (2026-12-16)

Reviewer: engineer-reviewer, Claude Opus 5.5. Read-only; diffs taken from `git diff origin/v2...origin/<branch>` after a fresh fetch.

| Branch | Commit | Verdict |
|---|---|---|
| fix/v2b-vt-sixel (#332, #333, #334) | 6608689 | **Changes required** (1 blocker, kitty #334) |
| fix/v2b-ftp-ics (#329, #330, #331) | 30f035c | **Approve** |

## fix/v2b-vt-sixel

### Blocker: frame work allowance is fixed, so valid animations get EBUSY when MaxImageBytes is raised
- Where: text/vt/graphics.go:80 (`frameWorkBurst = 4 * DefaultMaxImageBytes`), used by chargeFrameWork at text/vt/animation.go:209. The new-frame charge is at animation.go:89.
- What is wrong: every new a=f frame is charged a full frame copy, but a GIF-style delta frame (a=f with c=previous frame and a small rectangle) carries only a little data, so it earns back far less than it is charged. The allowance is a constant 256 MiB and does not grow with `Options.MaxImageBytes`. With the default 64 MiB limit, ENOSPC is hit first, so the default setup is not affected. A caller who raises the limit, which the API supports, loses valid frames.
- Evidence: I ran a throwaway test (not committed). Setup: `Options{MaxImageBytes: 1<<30}`, one 1000x1000 image, then 150 frames of `a=f,c=<prev>,s=50,v=50,f=32` with 10 KB raw payloads, about 2 MB of input in all. Result: **83 of 150 frames refused with EBUSY**, 0 ENOSPC. Before this branch, all 150 frames are stored.
- Fix: base the allowance on the screen's limit, for example `4 * int64(s.maxImageBytes)` (at least `4*DefaultMaxImageBytes`). Then work stays proportional to a limit the caller chose. Add the scenario above as a test.

### Should fix (not blocking)
- text/vt/animation.go:203: the EBUSY text says "send more slowly", but sending slowly does not help. The debt only goes down as more bytes are written (screen.go:433); idle time pays nothing back. Change the text to something like "too much frame work for the input".
- #333 residual (measured, acceptable): a raster attribute (`"1;1;9999;1600`) makes the area-based paint budget large for free. A 1 MiB stream of such DCSes still took **1.46 s** in Write. That is down from about 10 s, and under the issue's 2 s bar. A large solid-colour sixel costs about the same, so this is not a blocker. The DECISIONS #333 line is accurate.

### Checked and OK
- #332: MaxSide is clamped to 1<<20 and MaxPixels to MaxInt/4. grow's `ns*nr*4` cannot overflow, and `advance`/`y` clamp at maxSide+1. TestHugeMaxSide passes, and `GOARCH=386 go test ./image/sixel` passes.
- #333: the cost counts set bits, so blank sixels are free. A valid multi-colour sixel drawn in 16 colour layers with `$` kept every pixel (throwaway test). A plain repeat stream of 1 MiB took 85 ms (it was 10.2 s).
- #334: an a=f r= with no data now only sets the gap and skips the copy, which is correct (payload empty and medium 'd'). a=c is charged before the copy. A refused command changes nothing.
- No new exported API. The README, doc.go and Options.MaxSide docs match the code.

## fix/v2b-ftp-ics: Approve

- #329: EPSV 1xx (data.go:91) and EPRT 1xx (data.go:199) call c.fail, the same as expect. The returned ReplyError does not undo this, because c.err is already set. Other paths checked: PASV, PORT and REST go through expect. USER/PASS/ACCT 1xx fails Dial anyway. The public Cmd is documented as the caller's job.
- #330: readFinal skips at most 8 extra 1xx replies and is used by finishTransfer, doFinish's abandon read, the store abort and the list overflow read. Those are all the post-transfer reads (grep of readReply). The bound of 8 is fine because the package only does stream mode, so no block-mode restart-marker floods. Active-mode accept already treats a peeked 1xx as "going on".
- #331: writeProp refuses BEGIN/END in any case. Parse stays lenient. Ordinary round trips are unaffected.
- The new tests fail on the origin/v2 code (I swapped the non-test files back to v2 in the worktree): 3 ftp and 2 ics tests fail. No new exported API. The DECISIONS lines are accurate.

## Tests run (GOTOOLCHAIN=go1.26.12, linux/amd64, detached worktrees)
- vt-sixel: `go vet` and `go test -race -count=1 ./image/sixel ./text/vt`: ok. `go test -short`: ok. No other package imports text/vt or image/sixel (grep).
- ftp-ics: `go vet` and `go test -race -count=1 ./net/ftp ./encoding/ics`: ok. No other importers.
- The sixel/vt regression tests rely on new unexported names, so on v2 they fail to build rather than fail as tests. That is acceptable.

## Both branches merged
`git merge` of ftp-ics into vt-sixel: **one conflict, DECISIONS.md**, where both branches append three lines at the end. Keep both blocks. I did not resolve it. With the conflict left in place, `go build ./...`, vet and `go test -short` on all four packages pass.

Not tested: Windows, macOS and real 32-bit hardware (386 was tested only for image/sixel, under GOARCH), and real FTP servers.
