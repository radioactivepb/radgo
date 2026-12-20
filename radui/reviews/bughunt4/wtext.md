# radui-go bug hunt 4: area WTEXT (text widgets and documents)

Main 812973c, worktree /root/w/wt-wtext. Model: Claude Opus 5.5 (claude-opus-5-5).
Repro tests: /mnt/project-files/reviews/bughunt4-radui/repro-tests/widget/zz_b4_wtext_test.go

## Hunt-3 fix verification (#142-#152)

I ran the hunt-3 repro file (bughunt3/radui-repro-tests/widget/wt_test.go) on main with `go test -count=1 -v -run TestWT_ ./widget`, and read each fix.

| Issue | Hunt-3 ID | Result | Evidence |
|---|---|---|---|
| #142 | WTEXT-1 IME DeleteAfter at end panics | HOLDS | `from < len(ed.text)` guard in editor.ime; test passes |
| #143 | WTEXT-2 Markdown nesting unbounded | HOLDS | `markdownMaxDepth` 100 in mdBlock; 100k nested quotes: 181 ms parse+blocks, 157 µs DocView |
| #144 | WTEXT-3 DocView listDepth quadratic | HOLDS | 2000/4000/8000 lists: 19/44/86 ms (linear) |
| #145 | WTEXT-4 mapStyles O(styles x tabs) | HOLDS for mapStyles (prefix sums plus binary search). The symptom in the title is still there: "\tw" x 80000 with wordStyler still takes 4.6 s per frame (it was 10 s). The time is now all in `drawLong` -> `caretAt` for wavy marks. Filed as new finding WTEXT-1 below, because tabs do not cause it. |
| #146 | WTEXT-5 a11y OnChange twice | HOLDS | test passes; the wrapper's extra OnChange call is removed |
| #147 | WTEXT-6 Replace on read-only | HOLDS | replaceKeep clears readOnly around replace; test passes |
| #148 | WTEXT-7 CR/U+2028 in TextField | HOLDS | `oneLine` is used in setText, Replace, ime, paste and accessRequest; "a\rb c" becomes "a b c" |
| #149 | WTEXT-8 password word boundaries | HOLDS | double click selects [0,18), and Ctrl+Right goes to 18 (the whole text) |
| #150 | WTEXT-9 CodeEditor.Replace mid-rune | HOLDS | `runeOff`; "aXé b" is valid UTF-8 |
| #151 | WTEXT-10 pdfexport any URI scheme | HOLDS | `hasScheme` accepts only http, https and mailto, so footnote: is dropped (read the code) |
| #152 | WTEXT-11 a11y per-byte carets | HOLDS | a 1 MB line now takes 0.7 ms and 1 MB per AccessTree (it was 160 ms and 139 MB) |

## Findings

| ID | Severity | Labels | Title |
|---|---|---|---|
| WTEXT-1 | High | bug, security | widget: CodeEditor repaints of a long line with wavy marks cost seconds (caretAt per mark, before culling) |
| WTEXT-2 | Low | bug | widget: CodeEditor lays out a line holding a lone CR, U+2028, U+2029 or U+0085 as two lines |
| WTEXT-3 | Low | bug | widget: CodeEditor chunk cache grows without bound while edits come in with no paint |

---

## WTEXT-1  High  bug, security
**widget: CodeEditor repaints of a long line with wavy marks cost seconds (caretAt per mark, before culling)**

- Where: `widget/codelong.go:386-395` (`drawLong`, the wavy-mark loop), with `codeRow.caretAt` (codelong.go:324-332) and `text.(*Layout).Caret` (text/layout.go:521-529).
- What is wrong: on every paint, `drawLong` loops over every wavy mark of the whole long line. For each mark it calls `r.caretAt(mk.start)` and `r.caretAt(mk.end)`, and only then culls the marks that are out of view. Each `caretAt` calls `p.layout().Caret(...)`, which works in two costly ways:
  - `Layout.Caret` rebuilds the chunk's caret table (`l.carets(ln)`, O(chunk bytes)) on every call.
  - `p.layout()` lays the chunk out again whenever `trimChunks` dropped its layout, which is the case for every chunk out of view.

  A repaint with nothing changed therefore costs about (number of marks) x (chunk size), and it lays out every chunk that holds a mark. The #114/#115 culling only covers the glyph drawing, not the marks.
- Trigger: any styler that gives wavy styles on a line longer than 4096 bytes. `widget/spellcheck` emits `TextStyle{Wavy: col}` (spellcheck.go:149), and in minified code or a long prose line most tokens are "misspelled". The caret blink alone repaints every ~500 ms, so the editor (and the UI thread) hangs.
- Impact: the UI freezes for seconds per frame, scaling with line length. A file's content is enough to cause it (DoS).
- Evidence: `TestB4WT_LongLineWavyPaint` (a line of "ab " words, styler colours every word, `wavy` adds a wavy mark to each; second `Frame` after `Invalidate`, nothing changed):
```
$ go test -count=1 -v -run TestB4WT_LongLineWavyPaint ./widget
    wavy=false 12000-byte line: repaint 2.687543ms
    wavy=false 24000-byte line: repaint 2.599889ms
    wavy=false 48000-byte line: repaint 2.74074ms
    wavy=true 12000-byte line: repaint 1.78487528s
    wavy=true 24000-byte line: repaint 3.458960506s
    wavy=true 48000-byte line: repaint 7.366048655s
--- FAIL: TestB4WT_LongLineWavyPaint (24.92s)
```
  pprof of the hunt-3 tab test at 80k tabs: 88% of CPU is in `drawLong` -> `codeRow.caretAt` -> `text.(*Layout).Caret` -> `carets`.
- Suggested fix: cull marks by display offset first. Keep the marks sorted and binary-search them against the offsets of the pieces in view, `[pieces[k].at, pieces[last].at+len)`. Then compute the x values of the remaining marks with one `r.carets()` closure, as Access does, instead of `caretAt` per offset.
- Duplicate check: #145 (hunt-3 WTEXT-4) fixed `mapStyles` only, and its write-up named this cost as "may be worth a look". This is not a duplicate of #114 or #115, which are closed features.

## WTEXT-2  Low  bug
**widget: CodeEditor lays out a line holding a lone CR, U+2028, U+2029 or U+0085 as two lines**

- Where: `widget/codeeditor.go:1153-1225` (`row`). The source line, after tab expansion, goes straight to `f.Layout` / `text.LayoutRich` (the long-line chunks in `codelong.go` `newChunk`/`codeChunk.layout` work the same way). The buffer splits lines only at "\n" (radlib text/buffer snapshot.go:186-198), but the text layout also breaks at CR, U+2028, U+2029 and U+0085.
- What is wrong: such a line becomes a row whose layout has two lines, twice the editor's fixed line height:
  - The second half is painted over the next line.
  - `caretX` for offsets after the separator goes back to x=0 on the same row.
  - Clicks map to the wrong offset.

  `lineBreaks` turns a lone CR into a newline only for typed, pasted and IME text. `SetText`, `Replace`, `ReplaceAll` and files loaded from disk keep it. U+2028, U+2029 and U+0085 are never handled.
- Trigger: open an old Mac (CR-only) file, or a JS/JSON file whose strings hold U+2028. Both are common, and JSON allows U+2028 unescaped.
- Impact: lines overlap on screen and the caret and selection are drawn in the wrong place. The text itself is not changed.
- Evidence: `TestB4WT_CodeLineSeparators`:
```
$ go test -count=1 -v -run TestB4WT_CodeLineSeparators ./widget
    "\r": layout lines=2 height=32.59375 lineH=17 caretX(2)=16.857421875 caretX(4)=8.4287109375
    "\r": line 0 laid out as 2 lines
    " ": layout lines=2 height=32.59375 lineH=17 caretX(2)=16.857421875 caretX(6)=8.4287109375
    " ": layout lines=2 ...   "\u0085": layout lines=2 ...
--- FAIL: TestB4WT_CodeLineSeparators (0.03s)
```
- Suggested fix: in `codeExpandTabs` (which builds the display text), replace each of these characters with a same-length display placeholder: a visible control picture or spaces of equal byte length. Display offsets then stay equal to source offsets.
- Duplicate check: #148 (hunt-3 WTEXT-7) covered TextField/TextArea only; the CodeEditor path is separate code.

## WTEXT-3  Low  bug
**widget: CodeEditor chunk cache grows without bound while edits come in with no paint**

- Where: `widget/codelong.go:291-315` (`newChunk` adds to `c.chunks`), reached from `lineEdited` -> `patchLong` (codeeditor.go:651-684) on every edit inside a long line. `trimChunks` (codelong.go:427-457) is the only place that trims `c.chunks`, and only `Paint` calls it.
- What is wrong: each edit in a long line adds 1-3 new chunks (text plus metrics; layouts beyond 128 are dropped). Nothing removes the replaced chunks until the next paint.
- Trigger: a CodeEditor that was painted once and is then hidden (inactive tab, minimised window) while the program edits a long line, for example a log or stream appended into a minified buffer, a collaborative or LSP edit, or a scripted ReplaceAll loop.
- Impact: memory grows by about 3.5 KB per edit until the editor is next painted. 20,000 edits retained 71 MB.
- Evidence: `TestB4WT_ChunkCacheUnpainted` (200 KB line, 20,000 single-byte `Replace` calls, no Frame):
```
$ go test -count=1 -v -run TestB4WT_ChunkCacheUnpainted ./widget
    after 20000 edits with no paint: 22366 chunks cached (row has 133), 128 laid out, heap +71 MB
--- FAIL: TestB4WT_ChunkCacheUnpainted (11.51s)
```
- Suggested fix: call the map part of `trimChunks` from `lineEdited` too, once `chunksNew > codeChunkSlack` (it is already cheap and keyed on `c.rows`).
- Duplicate check: none close. #115 is the feature, now closed.

## Looked at and found sound (no finding)
- codefind.go:
  - `codeLines` handles lines split across pieces and CRLF; the final line is passed untrimmed, which matches `refMatches`.
  - Backward `Find` with 64 KB windows: random 400 KB text with CRLF, edited into many pieces, 4 patterns, ~150 start offsets each, all match the reference (`TestB4WT_FindBackwardBig`, passes).
  - `ReplaceAll` is one Apply, and Undo plus OnChange behave correctly.
- codelong.go `patchLong`: the resync argument holds. The cut decision at `codeChunkMin` (1024) reads only hash bits from after the previous cut, and a new window starting with h=0 is equivalent. Tabs, a preedit or a face change fall back to a whole layout.
- codeeditor.go:
  - `flush` correctly merges pending changes.
  - `Event`, `Access`, `CaretRect`, `TextInputSpec`, `Find` and `sync` all flush before `row()`, so a stale row is never patched twice.
  - The `accText` cache keys on `buf.Version`, which Undo and Redo also bump.
  - `TextInputSpec`'s long-line window snaps to rune starts.
  - `IME` delete ranges are guarded.
- markdown.go: the depth cap holds. Deep inline nesting (50k emphasis, links, images, strong) parses and renders in 0.07-1.1 s with no stack overflow.
- editor.go / textinput.go / access.go: the `oneLine` changes and the replaceKeep/readOnly change are correct.
- pdfexport: the scheme allow-list is correct.

## Notes
- Module download for radlib-go initially failed with "RPC failed; curl 56 connection reset" while all workers fetched at once; it succeeded on retry.
- Possible follow-up (suspected, not filed): on 32-bit Linux, `int(uint32)` IME delete counts can turn negative and give `from > to` in `CodeEditor.IME` / `editor.ime`. Not traced end to end.
