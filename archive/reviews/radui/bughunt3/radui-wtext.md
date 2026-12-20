# radui-go bug hunt 3 - area WTEXT (text-editing and document widgets)

Reviewer model: Sonnet 5.5 (claude-sonnet-5-5). Base: radui-go main 6da7588. Working copy `~/work/w-wtext`; repro tests are in `~/work/w-wtext/widget/wt_test.go`.
Env: `export GOPRIVATE=git.radon.win GOPROXY=https://proxy.golang.org,direct GOFLAGS=-mod=mod`. All tests below were run with `go test -count=1 -run X ./widget`.

Files read in full: textinput.go, editor.go, htmlblocks.go, markdown.go, matchstyler.go, paralayout.go, richtext.go, image.go, docview.go, codelong.go, pdfexport.go, and the editing, IME, a11y and paint paths of codeeditor.go. The a11y editor code in access.go was read too.
Nothing found in htmlblocks.go (limits, link filtering and the trimUTF8 and depth logic all hold), richtext.go selection and wordAt, matchstyler.go, or the paraCache key scheme. The password field itself does not leak to clipboard, primary selection, IME surrounding text or a11y text; WTEXT-8 is the only password finding.

Summary

| ID | Sev | Labels | Title |
|---|---|---|---|
| WTEXT-1 | Medium | bug | widget: editor.ime panics (index out of range) on DeleteAfter with the caret at the end of the text |
| WTEXT-2 | Medium | bug, security | widget: MarkdownBlocks/DocView have no nesting limit; 100 KB of "- - - -" or ">>>>" freezes the UI |
| WTEXT-3 | Medium | bug, security | widget: DocView.list calls listDepth, which walks the whole document per list (quadratic on many lists) |
| WTEXT-4 | Medium | bug | widget: CodeEditor.mapStyles is O(styles x tabs) per long line (quadratic with a styler and many tabs) |
| WTEXT-5 | Low | bug | widget: TextField/TextArea.AccessRequest calls OnChange twice per change |
| WTEXT-6 | Low | bug | widget: TextArea/TextField.Replace is silently dropped when read-only, and still shifts the caret and rewrites the previous undo step |
| WTEXT-7 | Low | bug | widget: one-line TextField accepts CR, U+2028 and U+2029 through SetText, Replace, IME commit and a11y InsertText and lays out several lines |
| WTEXT-8 | Low | security | widget: password field word movement and double click use the real text and reveal its word boundaries |
| WTEXT-9 | Low | bug | widget: CodeEditor.Replace does not snap to rune boundaries and can write invalid UTF-8 (TextArea.Replace does snap) |
| WTEXT-10 | Low | bug, security | widget/pdfexport: link annotations are written for any URI scheme (javascript:, file:, footnote:) |
| WTEXT-11 | Low | bug | widget: CodeEditor.Access builds a per-byte caret array for every visible line, however long |

---

## WTEXT-1  Medium  bug
**widget: editor.ime panics (index out of range) on DeleteAfter with the caret at the end of the text**

- Where: `widget/editor.go:874-880` (`editor.ime`), reached from `TextField.IME` (textinput.go:757) and `TextArea.IME`.
- What: `from, to := max(0, a-DeleteBefore), min(len(text), b+DeleteAfter)`. With `DeleteBefore == 0`, `DeleteAfter > 0` and the caret at the end of the text, `from == len(text)`. The loop `for from > 0 && !utf8.RuneStart(ed.text[from])` then indexes `text[len(text)]` and panics. The `to` loop is guarded with `to < len(ed.text)` and the `from` loop is not. CodeEditor.IME (codeeditor.go:1727) has the guard `from < snap.Len()` and is not affected.
- Trigger: any IME that sends `DeleteAfter > 0` while the caret is at the end of the field. The counts come straight from the Wayland text-input `delete_surrounding_text` request (window/ime_linux.go:37, `int(st.DeleteAfter)`), so a buggy or hostile input method crashes the app, and the panic is in an event handler.
- Evidence:
```
func TestWT_IMEDeleteAfterAtEnd(t *testing.T) {
	f := NewTextField(""); newTestRoot(t, 300, 60, f)
	f.SetText("abc")
	f.IME(window.IMEEvent{DeleteAfter: 1, CursorBegin: -1, CursorEnd: -1})
}
--- FAIL: TestWT_IMEDeleteAfterAtEnd
panic: runtime error: index out of range [3] with length 3
widget.(*editor).ime  editor.go:877
```
- Fix: change the loop condition to `from > 0 && from < len(ed.text) && !utf8.RuneStart(ed.text[from])`.

## WTEXT-2  Medium  bug, security
**widget: MarkdownBlocks/DocView have no nesting limit; 100 KB of "- - - -" or ">>>>" freezes the UI**

- Where: `widget/markdown.go:30-50` (`mdBlocks`/`mdBlock` recurse without a depth bound) and the widget tree built by `DocView.buildDefault`/`column`/`list` (docview.go:520-600, 880-925). HTMLBlocks has `MaxDepth` 64 and `htmlDepthCeiling`; the Markdown path has nothing equivalent.
- What: a Markdown document from an untrusted source ("a note may come from anywhere", as apps/notes says) can nest quotes and lists to any depth. The parser accepts it quickly (100000 x ">" parses in 0.6 s), but the widget tree is then as deep as the nesting, and every `Base.Theme`, `Direction`, `Invalidate`, `accessChanged` and `SetRect` walks the parent chain, so layout is polynomial in the depth.
- Evidence (`TestWT_DeepFrame`, MarkdownView in a 400x300 root, time of `newTestRoot`+`Frame`):
```
">"  x250 3.5ms   x500 12.7ms   x1000 50ms    x2000 218ms
"- " x250 16ms    x500 61ms     x1000 224ms   x2000 1.64s
"1. "x250 22ms    x500 52ms     x1000 212ms   x2000 1.75s
```
  Each doubling of the depth costs 4x for quotes and about 8x for lists. A single 50000-deep "- - - -" document (100 KB) did not finish in 115 s. pprof for `- ` x2000: `Base.Theme` 36%, `Base.accessChanged` 31%, `Base.Direction` 15%, all called from arrangeTree, SetRect, Invalidate.
- Impact: a note or document with a small payload freezes the UI thread (hang on open or preview).
- Fix: add a depth limit in `mdBlocks` (for example 64 or 100 levels, deeper content shown as plain text or dropped, as HTMLBlocks does), or make `DocView.SetBlocks` refuse to build deeper than a ceiling.

## WTEXT-3  Medium  bug, security
**widget: DocView.list calls listDepth, which walks the whole document for each list (quadratic)**

- Where: `widget/docview.go:884` (`depth := d.listDepth(b)`) and `docview.go:933-950` (`listDepth` walks `d.blocks` from the root until it finds `b`).
- What: finding a list's nesting depth is a search from the top of the document, once per list, so a document with N lists costs O(N x blocks). The depth is already known where the list is built (the recursion passes through `buildAll`/`column`), so the search is not needed.
- Trigger: `strings.Repeat("- a\n\ntext\n\n", n)`, a 10-byte-per-list Markdown file, through `NewDocView(MarkdownBlocks(...)...)`.
- Evidence (`TestWT_ListDepthScaling`, build time only, no layout):
```
n=2000 lists (4000 blocks): 33 ms
n=4000 lists (8000 blocks): 311 ms
n=8000 lists (16000 blocks): 1.65 s     (5x per doubling)
```
  A 1 MB document of this shape has about 100000 lists: tens of minutes. The same cost is paid again on every `Rebuild` (theme change with headings, hook change).
- Fix: carry the list depth down the build (a field on DocView set around `column`, or a parameter), instead of searching.

## WTEXT-4  Medium  bug
**widget: CodeEditor.mapStyles is O(styles x tabs) per long line**

- Where: `widget/codeeditor.go:1140-1152` (`mapStyles`) calling `codeRow.toDisp` (codeeditor.go:1109-1118), which loops over all tabs of the line for each style offset (twice per style).
- What: a line with T tabs and S styles costs 2*S*T. With a syntax styler, a tab-separated or tab-indented minified file (TSV data, a long Makefile or generated line) gets S and T both proportional to the line length. This is the path the #114 long-line work routes through (`row()` -> `mapStyles` -> `longRow`), so the chunking does not help. The styler output is sorted, so one pass would do.
- Evidence (`TestWT_TabStylesScaling`, line = "\tw" x n, `wordStyler`, SetStyler + one Frame; machine busy with other workers, so absolute times are inflated):
```
n=20000 (40 KB):  1.32 s
n=40000 (80 KB):  3.89 s
n=80000 (160 KB): 10.0 s
```
  pprof at n=40000: `mapStyles`/`toDisp` 57%, `Layout.Caret` via `drawLong`->`caretAt` 39%.
- Impact: opening such a file in a CodeEditor with a styler freezes the editor for seconds to minutes, and again on every edit of that line.
- Fix: map the sorted styles in one merge pass over `tabs`, or keep a prefix-sum array of tab extras and binary search it in `toDisp`/`fromDisp`. (The second cost, `text.Layout.Caret` being recomputed per call in `drawLong`, may be worth a look in package text.)

## WTEXT-5  Low  bug
**widget: TextField/TextArea.AccessRequest calls OnChange twice per change**

- Where: `widget/access.go:640-645` (`TextField.AccessRequest`) and `access.go:665-670` (`TextArea.AccessRequest`). `ed.accessRequest` goes through `ed.replace`, whose `changed()` already calls `ed.onChange`, i.e. `f.OnChange`; the wrapper then calls `f.OnChange(f.ed.text)` again.
- Evidence:
```
func TestWT_A11yOnChangeTwice(t *testing.T) {
	f := NewTextField(""); newTestRoot(t, 300, 60, f)
	n := 0; f.OnChange = func(string) { n++ }
	f.AccessRequest(-1, a11y.Request{Kind: a11y.SetText, Str: "hi"})
	if n != 1 { t.Fatalf("OnChange called %d times", n) }
}
--- FAIL: wt_test.go:25: OnChange called 2 times
```
  `changeHook` (search field, SpinBox) is correctly called once, so a TextField with a search or spin wrapper sees OnChange twice but the hook once.
- Impact: handlers that are not idempotent (undo grouping, send-to-server, counters) run twice for a screen-reader edit.
- Fix: delete the explicit `OnChange` calls in both `AccessRequest` methods (keep `reveal()`/`sync(true)`).

## WTEXT-6  Low  bug
**widget: TextArea/TextField.Replace is silently dropped when read-only, and still shifts the caret and rewrites the previous undo step**

- Where: `widget/editor.go:263-280` (`replaceKeep`) calling `replace` (editor.go:228), which returns at once for `ed.readOnly`.
- What: `Replace` is documented as "a program's edit" (and `SetText` works on a read-only widget, as does `CodeEditor.Replace`, which has no read-only check). On a read-only TextArea (a log or preview view fed by `Replace`) it does nothing. `replaceKeep` then goes on regardless: it recomputes the caret and anchor with `shift()` as if the text had changed, and overwrites `ed.undo[n-1].after` of the last real undo step with the new caret (the same happens when `replace` returns early for the no-op `a == b && s == ""`).
- Evidence:
```
a := NewTextArea(); newTestRoot(t, 300, 100, a)
a.SetText("hello"); a.SetReadOnly(true); a.Replace(0, 5, "world")
--- FAIL: wt_test.go:36: got "hello"
```
  The caret half is by reading: with readOnly, `shift(c)` for `c >= b` returns `c + len(s) - (b-a)` and `snap` clamps it, so the caret moves for an edit that did not happen.
- Fix: make `replaceKeep` apply when read-only (programmatic edit, as `CodeEditor.Replace` and `SetText` do), or at least return before touching caret and undo when `replace` did nothing.

## WTEXT-7  Low  bug
**widget: one-line TextField accepts CR, U+2028 and U+2029 through SetText, Replace, IME commit and a11y InsertText**

- Where: `widget/editor.go:289-293` (`setText` only replaces "\r\n" and "\n"), `textinput.go:107-111` (`TextField.Replace` only replaces "\n"), `editor.go:884-889` (`ime` commit only replaces "\n"), `access.go` `InsertText`/`SetText` (no filtering). Keyboard text (`typed`) and `paste` do reject or replace CR, so the rule is not applied uniformly.
- Evidence (`TestWT_CRInField`):
```
f.SetText("a\rb c")
text "a\rb c" lines=3 height 50.8 vs 16.9 for "ab"
f.IME(Commit: "x\ry") -> text "x\ry"
```
  The text layout breaks the line at CR and U+2028, so the "one-line" field lays out three lines (the field is 17 px high), the caret and `reveal` assume one line, and the lines overflow the field.
- Trigger: a loaded value containing "\r" (classic-Mac or mixed line endings in a file), an IME commit with CR, or an a11y client inserting text.
- Fix: one helper (replace `\r\n`, `\r`, `\n`, U+2028, U+2029, U+0085 with a space) used by `setText`, `Replace`, `ime`, `accessRequest` and `paste`.

## WTEXT-8  Low  security
**widget: password field word movement and double click use the real text and reveal its word boundaries**

- Where: `widget/editor.go` `key` (Ctrl+Left/Right call `prevWord`/`nextWord`, ~line 575), `pointer` (`Clicks == 2` calls `wordAt`, ~line 715). None of them checks `ed.password`; they work on `ed.text`, not the displayed dots. Triple click is handled (selects all in a one-line field).
- Evidence (`TestWT_PasswordWordSelect`, NewPasswordField, text "hunter2 is my pass"):
```
double click on the first bullet selected bytes [0,7)
Ctrl+Right from 0 moved the caret to 7
```
  The selection highlight and the caret jump show that the password has a word of 7 characters at the start, and where spaces and punctuation are. Browsers and native password boxes treat the whole value as one word.
- Impact: a shoulder-surfer or screen recording learns the structure of a passphrase. Small, but a password field is meant to show only the dot count.
- Fix: in a password editor make `wordAt` return the whole text and `prevWord`/`nextWord` return 0 / len(text).

## WTEXT-9  Low  bug
**widget: CodeEditor.Replace does not snap to rune boundaries and can write invalid UTF-8**

- Where: `widget/codeeditor.go:252-260` (`Replace` only uses `clampOff`). `TextArea.Replace` snaps to grapheme boundaries (`replaceKeep`); `CodeEditor.Select` snaps (`snapOff`).
- Evidence (`TestWT_CodeReplaceMidRune`):
```
c.SetText("aé b"); c.Replace(2, 2, "X")  -> "a\xc3X\xa9 b" valid=false
TextArea same call                          -> "aXé b"      valid=true
```
- Impact: callers that compute offsets from regex matches or other tools on a different notion of position can corrupt the document; later cluster and column code then sees stray continuation bytes. The text `Text()` returns is no longer valid UTF-8.
- Fix: `start, end = c.snapOff(min), c.snapOff(max)` in `Replace` (and the same for `AccessRequest`'s ranges, which already do a rune-start check).

## WTEXT-10  Low  bug, security
**widget/pdfexport: link annotations are written for any URI scheme (javascript:, file:, footnote:)**

- Where: `widget/pdfexport/pdfexport.go:258-300` (`links` and `hasScheme`). `hasScheme` accepts any syntactically valid scheme ("http, https, mailto and the like").
- What: link targets come from RichText spans. `HTMLBlocks` filters them to http, https and mailto, but `MarkdownBlocks` passes every destination through (`markdown.go:165`, `st.link = append(st.link, x.Destination)`), and an inline image with no loader becomes a link to its `Src` too. Exporting a Markdown document from an untrusted source therefore writes `/URI` actions such as `javascript:...`, `file:///...`, `smb://...` or another program's URL scheme into the PDF. Viewers vary in how they treat them; the library should not be the one that emits them. Separately, every Markdown footnote reference carries `Link = "footnote:"+label` (markdown.go:216), which `hasScheme` accepts, so each footnote number in an exported PDF becomes a bogus clickable `footnote:x` URI.
- Evidence: by tracing (`markdown.go:165,216` -> `RichText.Links` -> `pdfexport.links` -> `page.Link(..., uri)`); no run made.
- Fix: restrict `links` to http, https and mailto (and skip `footnote:`); optionally also filter in `mdSpans` the way `htmlConv.ref` does so `OnLink` apps get the same guarantee for both converters.

## WTEXT-11  Low  bug
**widget: CodeEditor.Access builds a per-byte caret array for every visible line, however long**

- Where: `widget/codeeditor.go:1786-1800` (`xs := make([]float64, 0, le-ls+1)` and a loop over every byte of the line).
- What: the #114 work bounds layout, navigation and `TextInputSpec` to chunks and `codeNavReach`, but the accessibility tree still allocates and fills one float per byte of each visible line, and `Text.Value` is the whole buffer string (`c.buf.String()`, line 1773). With a screen reader running, a minified single line makes every tree rebuild cost memory and time in proportion to the file.
- Evidence (`TestWT_CodeAccessLongLine`, one visible line, `Root.AccessTree`):
```
256000-byte single line:  AccessTree 33 ms,  34 MB allocated
1048576-byte single line: AccessTree 160 ms, 139 MB allocated
```
  Linear, not catastrophic, but it is paid on every tree rebuild (each keystroke or caret move with a11y active).
- Fix: past `codeLongLine`, give `TextLine` only the window around the caret (as `TextInputSpec` does), or leave `X` empty for the long line.

---

## Looked at and found sound (no finding)
- htmlblocks.go: limits, `hasContent` iterative walk (linear), `trimUTF8`, link and image filtering (`ref` rejects javascript:/data:/file:/opaque URLs and control-character schemes), `take` trimming, span merging via `curText` (no quadratic merging).
- richtext.go: `imageSize` clamps NaN, Inf and huge sizes; selection ranges are cluster offsets from the layout; `wordAt` decodes runes safely on invalid UTF-8.
- editor.go: undo coalescing and trimming, redo, `snap`, password masking (clipboard, cut, primary selection, copy menu, IME `Surrounding`, a11y text all blocked), `maxLen` counts runes consistently with the dots.
- docview.go: async image loading (`docLoad` locking, drop after replace), `SetBlocks` reuse and `keep` re-pointing.
- paralayout.go: paragraph cache keys (`paraKey` cannot collide), `lineAt`/`Caret` boundaries on empty and single-paragraph text.
- Not examined in depth: the ms-level cost of `TextField.snap` on multi-megabyte single lines (O(line) per call, already covered by the open feature #115).

## Memory/notes for the main session
Nothing from memory was used. No data from the user's memory store appears in this report.
