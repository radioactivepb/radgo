# Bug hunt v1.2: radui-go widget/ (bh-ui-a)

Reviewer/QA: Opus (engineer-reviewer + engineer-qa), 2026-12-14.
Scope: `git diff v1.1.0..origin/main -- widget/` at radui main 77f22a2 (49 files, +5917/-277): CodeEditor (#28), RTL mirroring (#27 slices 1-3), superscript (#29), inline images (#108), scroll repaint (#113), MenuBar native side (#94), plus the code they call.
Open issues checked (radui open list, 2026-12-14): nothing below is already filed (#114/#115 long lines and #116 multi-cursor are excluded on purpose).

**Count: 0 high, 2 medium, 2 low.**

| id | severity | package | file:line | bug | proof | fix size |
|----|----------|---------|-----------|-----|-------|----------|
| W1 | medium | widget | codeeditor.go:981 (row, pool lookup) | CodeEditor reuses a cached line layout keyed only by the displayed text, so a line with spaces gets the tab map of a line with a tab (or the other way round). The caret is then drawn in the wrong place, clicks land on the wrong byte, and the selection is painted wrong. | probe `TestBHProbeTabSpacePool` fails: after `Replace(0,1,"    ")` on `"\tx"` the row still has `tabs=[{src:0 extra:3}]`, and the caret after one space is drawn at 33.7 px instead of about 8.4 px | S |
| W2 | medium | widget | codeeditor.go:666-669 (tab) | Tab with a whole line selected together with its line break (which is what triple-click and a click on the line number select) replaces the line with spaces instead of indenting it. The line's text is deleted (one undo brings it back). | probe `TestBHProbeTabWholeLine`: `"alpha\nbeta\ngamma"`, select `lineBounds` of line 1, Tab gives `"alpha\n    gamma"` | S |
| W3 | low | widget | scroll.go:40,59,228 with codeeditor.go:866 and textinput.go:576 | In a right-to-left window the vertical scroll bar moves to the left edge for every scrollState owner. That includes CodeEditor, whose gutter and lines stay left to right, and an unwrapped TextArea (its text still starts at the left). The bar then sits on top of the line numbers or the first characters, and in CodeEditor it takes clicks meant for the gutter. | probe `TestBHProbeRTLBarOverText`: CodeEditor track x=2..6 (8 px wide on hover) inside gutter 0..44; nowrap TextArea track 2..6 (2..10 on hover), with text starting at x=8 | S |
| W4 | low (pre-existing since v1.1.0, the code path was touched by #27/#94) | widget | menu.go:605 (barStep) to menu.go:830 (openMenu/titleRect) | `AddMenu` on a MenuBar while one of its menus is open, then Left or Right in that menu, panics with index out of range. barStep counts `len(b.menus)`, but `b.x` still has the old length until the next Measure. | probe `TestBHProbeMenuBarAddWhileOpen`: `panic: runtime error: index out of range [3] with length 3` | S |

## Details

### W1: CodeEditor line-layout pool mixes up tabs and spaces (medium)
`row()` looks up `c.pool[key]`, where `key` is the tab-expanded display text (plus styles). When it finds an entry it reuses that `codeRow` whole, including `r.tabs`, the map from source bytes to display bytes. `"\tx"` and `"    x"` both display as `"    x"`, so they share a key. The pool gets filled by `dropRows` on every edit (all rows from the edited line down) and by `Restyle`. So the wrong map turns up in ordinary use:
- converting a tab indent to spaces (or the reverse) on a line;
- any edit above two lines with the same display text but different indentation. Both rows go into the pool under one key, the map keeps one of them (map iteration order is random), and the other line picks it up.

Effects: `toDisp`/`fromDisp` are wrong for that line, so the caret, the selection highlight, click-to-offset, `CaretRect` (where the IME window goes) and the a11y character x positions are off by `extra` bytes per tab. The probe shows the caret after the first of four spaces drawn at the tab stop (33.7 px), and the same x as "after the tab".
Fix (S): put the tab positions in the key (for example, key = source line plus styles, or add `fmt.Sprint(tabs)`), or on a pool hit copy the freshly computed `tabs` into the reused row (`r.tabs = tabs`). The glyph layout itself is the same.

### W2: Tab on a line selected with its break deletes the line (medium)
`tab()` drops line `lb` when the selection ends at its start (`lb--`). Then, for a single line, it indents only when the selection is exactly `[LineStart, LineEnd]`. A triple-click, or a click on the line number, selects `[LineStart(ln), LineStart(ln+1))`. After `lb--`, `la == lb`, but `b != LineEnd(la)`, so the code takes the insert path, and `c.insert(spaces)` replaces the selected line and its break. Shift+Tab on the same selection works, because the out path ignores this check. Every editor this is modelled on (VS Code, Sublime) indents here.
Fix (S): treat "the selection covers whole lines" as `a == LineStart(la) && (b == LineEnd(lb) || (lb > la0 && b == LineStart(lb+1)))`. Simpler: take the indent path whenever the selection is non-empty and reaches from a line start past that line's end, so that it covers the line's break.

### W3: Right-to-left scroll bar on top of left-to-right content (low)
`scrollState.thumb`, `vbarStrip` and `copyArea` use `s.owner.rtl()` for every owner. CodeEditor says its lines are laid out left to right, and it keeps its gutter at the left. TextArea documents that "Without wrapping lines still start at the left". Neither moves its content clear of a left-hand bar: CodeEditor's `textLeft`/gutter start at 0, and `TextArea.textOrigin` adds `barWide` only when wrapping. In an RTL Root:
- CodeEditor: the bar covers x=2..6, or 2..10 while hovered, which is over the left digits of 4-5 digit line numbers. A press there goes to `c.s.event` (the bar) before the gutter's line selection.
- Unwrapped TextArea: the hovered bar (2..10) overlaps text that starts at x=8.
Fix (S): let these owners keep the bar on the right (a `ltrBar` flag on scrollState that `rtl()` honours), or pad the content past the bar.

### W4: MenuBar AddMenu while a menu is open, then arrow keys, panics (low, pre-existing)
`barStep` wraps around `len(b.menus)`, which `AddMenu` has just grown. `openMenu` then calls `titleRect(i)`, which reads `b.x[i+1]`, but `b.x` is only rebuilt in Measure at the next frame. The same indexing was in v1.1.0's `openMenu`; it is listed because #27/#94 rewrote these lines. Removing a menu cannot happen (there is no RemoveMenu), so only adding triggers it. Fix (S): guard `i+1 < len(b.x)` in `openMenu`/`titleRect`, or wrap around `len(b.x)-1` in barStep.

## Checked and found sound
- CodeEditor: the change-joining in `flush` (styler copy stays in step; the existing random test plus my reading), the CRLF paths, snapOff, backspace by indent level, Enter/brace split, undo caret, IME preedit mapping, lazy styling (idle steps stop on detach and on a styler change), the scroll copy area (no copy on a sideways move), the drop coordinates.
- Scroll #113: `copyArea` leaves out both bar strips, including the left strip in RTL. The RTL `fromRight` sign handling for wheel, thumb drag, track paging, `reveal` and `keyScroll` is consistent.
- RTL slices: Flex/Grid mirroring was unchanged since v1.1.0. TabBar, Table (column resize at the left edge, `cellRTL` cache key), Tree (arrow hit test matches the mirrored paint), List, SplitView, Slider/ProgressBar, Toggle, Expander, SearchField/SpinBox padding swap, menus and submenus (`Layer.side` mirror, 4 px overlap kept), Calendar, Painter.Direction and DirectionalIcon.
- Inline images #108: `imageSize` with NaN/Inf/huge/zero sizes and the 8192 cap, alt text in copy and a11y, `docLoad` locking (done from any goroutine, attach before or after done, drop or cancel), span aliasing in `DocView.para`, `blockSame` covering Position and Image.
- MenuBar native #94: `same`/`sameItems` mirror `nativeMenus` (nil items, separators, empty submenus, the ID order), stale IDs are ignored, modal and disabled ancestors switch it off, forget removes the bar.
- No fuzz run: no parser in widget/ changed in this range (`hasStrong` was reviewed by hand).

## Evidence
Worktree `~/work/wt/bh-ui-a` (detached at origin/main 77f22a2). The probes are in `widget/zz_bh_probe_test.go` (not committed). Env: GOPATH/GOMODCACHE=/root/go, GOPROXY=off, HOME/XDG_* set to temp dirs.
- `CGO_ENABLED=0 go vet ./widget/...`: clean.
- `CGO_ENABLED=1 go test -race -count=1 ./widget/...`, probes moved aside (`-race` needs cgo): `ok widget 337.9s`, icon, pdfexport, spellcheck, syntax all ok.
- `GOARCH=386 CGO_ENABLED=0 go test -short -count=1 ./widget/...`: all ok.
- `GOOS/GOARCH` darwin/arm64, windows/amd64, windows/386, linux/386 `go build ./widget/...`: ok. `CGO_ENABLED=0 go build ./...`: ok.
- `go test -run BHProbe ./widget/`: TabSpacePool, TabWholeLine, RTLBarOverText and MenuBarAddWhileOpen fail as described.
- Untested: real-machine behaviour (the macOS native menu bar, RTL on a real desktop). All of this is headless test-host only.
