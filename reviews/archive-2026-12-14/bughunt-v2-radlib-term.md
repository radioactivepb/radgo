# Bug hunt v2 (2.0): radlib-go terminal packages

Reviewer: engineer-reviewer + engineer-qa, Opus 5.5, 2026-12-14.
Worktree ~/work/wt/bh2-term, detached at origin/v2 d645313e.
Scope: text/vt, text/vt/keys, image/sixel (DecodeOptions), sys/pty, encoding/terminfo. The time went to the areas the two v2-219 reviews skipped: reflow, scrollback/history encoding, search, shell integration, alt screen, selection/text, OSC 8, kitty keyboard. sys/pty and terminfo were re-read briefly; nothing new there.

**1 high, 2 medium, 3 low.**

| id | sev | package | file:line | bug | proof | fix | on main? |
|---|---|---|---|---|---|---|---|
| T1 | high | image/sixel (and text/vt through it) | image/sixel/sixel.go:132,136,149 (index at 144) | On 386 (any 32-bit target), the sixel column `x` overflows `int` after about 205 repeats of `!9999999?` (2.7 KB). `grow(x+n, ...)` then passes because the value is negative, and the pixel index goes negative: **panic in Decode, and so in vt.Screen.Write**, from untrusted program output (for example over ssh). | probe `TestBH2RepeatOverflow` (image/sixel) and `TestBH2SixelOverflowViaScreen` (text/vt): `GOARCH=386` gives `panic: runtime error: slice bounds out of range [:-884903080]`. amd64 passes. | S | **yes**: the same `x += n` is on main (sixel.go:77,81,94) and in v1.1.0 |
| T2 | medium | text/vt | shellint.go:279 (LastOutput) | A command with no output (`cd`, `true`, and any other silent command) gives `LastOutput` ok=true, with a one-cell range on the next prompt's row. "Copy last output" then copies the prompt character (`"$"`). OutputAt already handles this case with its `emptyLine` check. | probe `TestBH2LastOutputEmpty`: `A $ B true CRLF C D;0 A $` gives `LastOutput {1 0} {1 0} true text="$"`. | S | no (v2 only) |
| T3 | medium/low | text/vt | history.go:644 (Text) | After DCH moves a wide-character spacer (Rune 0, Width 1, Wrapped) into the middle of a row, the row shows a blank but `Text` (copy and selection) drops it. RectText (selection.go) and search treat the same cell as a space. | probe `TestBH2StaleSpacer`: 10 cols, `abcdefghi世`, `CSI 1;1H CSI P CSI 1;10H X`. The rows are `"bcdefghi X"`, Text gives `"bcdefghiX"`, and search for `"i X"` matches. | S | no |
| T4 | low | image/sixel | sixel.go:241 (hls) | HLS colours do not clamp lightness or saturation (the RGB path clamps with `min(v,100)`). `#1;1;0;1000;0` gives 246,246,246, not white, and `#1;1;0;200;50` gives grey 126. Converting a float that is out of range to uint8 is implementation-defined in Go. | probe `TestBH2HLSRange` (same on amd64 and 386). | S | yes |
| T5 | low | text/vt | shellint.go:129 | OSC 133 D's exit status is kept as `int32` in PromptMark but as `int` in CommandEvent, so `D;4294967297` reports Exit 1 in PromptMarks and 4294967297 in TakeCommandEvents. On 386, Atoi fails past 2^31, so HasExit is false. | probe `TestBH2LastOutputEmpty` (second half). | S | no |
| T6 | low | text/vt | history.go:128-190 (encode/asciiRun), cellWords | History encoding reads a Cell as `[5]uint32` and assumes **little-endian** (`w[1]&0xffff` is Width+Wrapped, `w[1]>>16` is Link). On big-endian targets (s390x, ppc64, mips) a cell with Link==1 is stored as plain ASCII and loses its Width and Wrapped. This is not a release target, so it is not tested. | Reasoning only: Cell field order is Rune, Width, Wrapped, Link (screen.go:20). | S: a build tag or a doc note | no |

## Details

**T1.** `put` adds the repeat count to `x` with no bound (`n` is capped near 10.5M by `num`, but not their sum). Each blank run (`!N?`) only adds, and needs no `grow`. When the sum passes 2^31 on 32-bit, `x+n` wraps negative. Then `nw <= stride` holds, so `grow` returns true without allocating, and `off := ((y+b)*stride + x) * 4` is negative. vt's doc promises that "Write must not panic" on untrusted output, so this crashes a 386 terminal from a remote host.

Fix: stop advancing once `x` passes `maxSide`, e.g. `x = min(x+n, maxSide+1)` at all three places, or compute in int64. `y += 6` cannot reach 2^31 within the 85 MiB DCS cap, but clamping it the same way is cheap. Add a regression test that runs under `GOARCH=386 go test -short`. The fix also has to go to main before 1.2, because the bug is in v1.1.0.

**T2.** The fix is two lines in `LastOutput`, mirroring OutputAt. After adjusting `b`, return false when `a == b && emptyLine(...)`, or simply when `s.output[0] == s.output[1]` (C and D at the same place means no output).

**T3.** `isSpacer` is only meaningful in the last column, and reflow.go already notes that a stale Wrapped flag can end up anywhere. Either Text writes `' '` for a cell with Rune 0 and Width 1 unless it is the last cell of a wrapped row (as RectText does), or deleteChars/insertBlanks turn a spacer that leaves the last column into `blank(style)`. The second also cleans the stale Wrapped flag.

## What was checked and holds

- **History encoding:** a round-trip probe over 300 random screens (SGR, truecolour, SGR 58 underline colours, OSC 8 links, wide characters, clusters, EL with background, 1-40 columns). Every cell, Wrapped flags included, comes back exactly from `AbsLine` after scrolling into history.
- **Search:** a differential probe compared the fast paths (`eachInASCII`, `eachInRow`) with full decode over 400 random screens and 18 queries × case × regex, including folding traps (ſ/S/s, Kelvin sign/K/k, é, e+U+0301, trailing spaces, coloured EL tails). There was no difference.
- **Reflow and prompt marks storm:** 5000 random rounds mixed OSC 133 A/B/C/D, ED 0/2/3, 1049 on/off, CUP, random text, Resize (1-30 cols, 1-8 rows, with a tracked Pos), PtySized, shell-editing on and off, and erase-starts-prompt. There were no panics, grids stayed whole, marks stayed strictly increasing, and LastOutput was never reversed. The only invariant break: stale Wrapped flags mid-row on the alternate screen after a width change. That is expected, because the alt screen is documented as not reflowed. Text ignores mid-row flags there, so it is not reported.
- **Kitty keyboard:**
  - In text/vt: push/pop/set with separate main and alt stacks, depth 8, oldest evicted, and a pop past empty resets. This matches the spec (docs/keyboard-protocol.rst in the kitty repo).
  - In keys: EncodeKitty has no release for Enter/Tab/Backspace without report-all, no lock modifiers on text keys without report-all, shifted only with Shift, and `CSI 0;;text u` for keyless text.
- **OSC 52:** the reply echoes `sel` through appendReplySafe, so no control characters get through.
- **REP** is capped at 65535.
- **sys/pty:** fds are closed on every error path, and the ioctl pointer use is valid. **encoding/terminfo:** nothing new beyond the v2-221 review.

## Evidence

```
CGO_ENABLED=0 go build ./...                                    build-ok
go vet ./text/vt/... ./image/sixel ./sys/pty ./encoding/terminfo vet-ok
CGO_ENABLED=1 go test -race -count=1 -skip BH2 <pkgs>
  ok text/vt 69.3s  ok text/vt/keys 1.0s  ok image/sixel 1.2s  ok sys/pty 1.1s  ok encoding/terminfo 1.5s
GOARCH=386 go test -short -count=1 -skip BH2 <pkgs>             all ok
go test -run '^$' -fuzz '^FuzzScreen$' -fuzztime 180s -parallel 4 ./text/vt
  (10 new seeds in testdata/fuzz/FuzzScreen/bh2-*: kitty kbd push/pop storms, 133 marks with wraps,
   wide chars with DECAWM off + ICH/DCH, links across 1049, ED 3/47/1047, combining storms in regions,
   DECLRMM, 133 with tabs/bracketed paste, DECCOLM/DECALN/XTWINOPS resize, query flood)
  fuzz: elapsed: 3m6s, execs: 1581337, new interesting: 35   PASS
GOARCH=386 FuzzScreen 90s  PASS (it cannot reach T1: that needs about 205 crafted repeats)
GOARCH=386 FuzzParse (terminfo) 60s PASS;  FuzzDecode (sixel, amd64) 60s PASS
```

The probes are kept uncommitted in the worktree: text/vt/zz_bh2_test.go, image/sixel/zz_bh2_test.go, and the seed files text/vt/testdata/fuzz/FuzzScreen/bh2-*. Platforms: Linux amd64 and 386 (run). Darwin, Windows and big-endian: reasoning and vet only.
