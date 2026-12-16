# Bug hunt v2b: TERM (radlib-go text/vt, encoding/terminfo, sys/pty)

Reviewer: engineer-reviewer (Opus 5.5), 2026-12-16. Worktree at origin/v2 4bf4b58d.
Read first: reviews/archive-2026-12-14/bughunt-v2-radlib-term.md (on origin/main).

**2 findings (both medium, CPU DoS from untrusted output), 0 suspected worth filing.**

## TERM-1 (medium, bug+security) text/vt via image/sixel: sixel repeat + graphics CR paints 60,000 pixels per 7 input bytes; 1 MiB blocks Write ~10 s, one 85 MiB DCS ~14 min

- Where: text/vt/sixel.go:27 passes the DCS to `sixel.DecodeOptions`; image/sixel/sixel.go:137-158 (`put`: a repeat `!N` paints `6*N` pixels, N up to 10000 at x=0) and :221 (`$` returns x to 0 with no cost).
- Trigger: `ESC P q #1;2;100;0;0 #1` followed by `!9999~$` repeated, `ESC \`. Canvas stays 10000x6 (inside MaxSide and MaxPixels), so no limit fires; the work is O(repeat count) per command, not O(input).
- Impact: Write runs on the terminal's reader; any program (over ssh too) freezes the pane: measured 10.2 s per MiB, and the parser accepts a single DCS of ~85 MiB (maxStr), so ~14 minutes for one sequence, repeatable. Memory stays bounded, so the doc's limits list is technically met, but it is unbounded CPU on untrusted input. The decoder loop is also on main (Decode), but the path through vt is v2-only.
- Fix: give DecodeOptions a work budget: count pixels painted (sum of n per put with bits != 0, times set bits) and stop drawing (keep parsing, or drop the image) once it passes a multiple of MaxPixels (e.g. 4x MaxPixels, or MaxPixels + 64*len(data)). vt passes that through. Regression test below.
- Evidence: `go test -count=1 -run TestV2BSixelRepeatWork -v ./text/vt`
  `zz_v2b_term_test.go:25: 1 MiB of sixel took 10.23274355s in Write (budget 2s); the DCS limit allows 85 MiB` / `--- FAIL`

## TERM-2 (medium, bug+security) text/vt: kitty a=c and a=f r= copy the whole frame per ~22-byte command; 16 KiB of commands blocks Write 13 s

- Where: text/vt/animation.go:183 (`kittyCompose`: `dst.pix = clonePix(dst.pix)` then `draw.Draw` over the full rectangle when w/h are 0) and :75 (`kittyFrame` with r=: `f.pix = clonePix(f.pix)` even with no payload).
- Trigger: upload one large image cheaply (2048x2048 f=32 o=z is ~20 KiB of zlib; the per-image budget allows up to 64 MiB of pixels, 4096x4096), then repeat `ESC _G a=c,q=2,i=1,r=1,c=1 ESC \` (compose frame 1 onto itself) or `ESC _G a=f,q=2,i=1,r=1 ESC \` (edit frame 1 with nothing). No frame is added, so maxFrames and the byte budget never fire.
- Impact: each command copies (and a=c also redraws) 16 MiB; measured 13.2 s for 16 KiB of commands (a=f alone 5.4 s for 8 KiB); 1 MiB of a=c did not finish in 800 s. A remote program freezes the terminal indefinitely with a small stream. With a 4096x4096 image it is 4x worse.
- Fix: bound the work per Write or per image: skip clonePix/draw when nothing changes (a=f with no payload and no Y; a=c whose source and target are the same frame and rectangle is a no-op under Over/Src); and charge copy-on-write and compose by pixels against a budget (e.g. at most N x MaxImageBytes of frame copying per Write, refusing with EBUSY/ENOSPC past it), or edit in place when the frame is not the one a renderer may hold.
- Evidence: `go test -count=1 -run TestV2BKittyComposeWork -v ./text/vt`
  `zz_v2b_term_test.go:57: 16 KiB of kitty a=c/a=f took 13.226971366s in Write (budget 2s); the APC limit is 85 MiB a command and the stream is unbounded` / `--- FAIL`

Repro tests: repro-tests/radlib-go/text/vt/zz_v2b_term_test.go (TestV2BSixelRepeatWork, TestV2BKittyComposeWork).

## Earlier v2 fix check (bughunt-v2-radlib-term.md)

- T1 sixel x overflow on 32-bit: fixed, holds (`advance` clamps x to maxSide+1, sixel.go:137; `-` clamps y, :226).
- T2 LastOutput with no output: fixed in 76bd304, test present.
- T3 mid-row stale spacer in Text: fixed in 76bd304.
- T4 HLS clamp: fixed (sixel.go:249 clamps lum and sat).
- T5 OSC 133 D exit status 32-bit: fixed (ParseInt bitSize 32, shellint.go).
- T6 big-endian cellWords in history.go:268: still unfixed, no doc note or build tag; not a release target, not re-filed.

## Checked, nothing found

- FuzzScreen 120 s (1 worker, ~176k execs) on v2: PASS; all new corpus entries run in <1 ms (the stalls were minimisation).
- Parser: params capped (32, ~1M), intermediates capped, OSC 8 MiB / DCS-APC ~85 MiB caps with release; UTF-8 broken-sequence path; ESC inside strings. Notifications, command events, user vars, title/colour/pointer stacks, prompt marks all bounded. REP 65535 cap (documented).
- Resize: cols/rows clamped to 1; saved cursor clamped on restore; wide-char cut at the new right edge blanked.
- encoding/terminfo: Parse checks every count before allocating, cstr shares the table, ext item-count bounds; Install name checks and os.Root confinement. Nothing new.
- sys/pty: fds closed on all error paths; ioctl pointer use valid; Linux and darwin open() reviewed. Nothing new.

## Suspected (not filed)

- OSC 1337 CurrentDir accepts any length (up to the 8 MiB OSC cap) and a NUL, unlike OSC 7 (4096-byte cap, NUL refused): shellint.go vs protocols.go osc1337. Low; memory is bounded by the OSC cap.
