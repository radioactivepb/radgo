# Bug hunt 3 - radui-go TGA (text, gfx, a11y, apps, examples, build.go)

Model: Claude Sonnet 5.5. Base: main 6da7588. Repro tests live in ~/work/w-tga
(text/zz_hunt_test.go, a11y/zz_hunt_linux_test.go, gfx/pdfcanvas/zz_hunt_test.go, apps/notes/zz_hunt_test.go).

Coverage: text (face, layout, rich, measure, render, bitmapcache, color painter, system fonts), gfx/pdfcanvas,
gfx/gpu (design doc only, no code), a11y/atspi_linux.go (all Text/EditableText paths), nsax_darwin.go and uia*.go (read),
apps/notes, build.go.
No findings in text or pdfcanvas. Checked and found sound:
- 6000 random strings (invalid UTF-8, bidi controls, ZWJ, regional indicators, U+FFFC, tabs, NUL) through Layout, LayoutRich,
  Caret, Index, SpanAt, DrawLayout and DrawRich with MaxWidth in {0, 1, 5, 30, 100, -3, NaN, +Inf}, Truncate, LineSpacing NaN or
  negative, inline boxes with NaN Descent: no panic (TestHuntRandom).
- bitmapCache: bounded by bytes plus a per-entry overhead, key is the PNG's address in the font data (the pointer keeps it alive).
- Renderer glyph cache: key has font, id, size, subpixel, and fg for colour glyphs only; LRU bounded by Budget.
- pdfcanvas: radlib's num() maps NaN to 0 and clamps +-Inf; unbalanced clips are closed by the writer (q/Q balanced in output of
  ClipRect with no Restore, verified); glyph ToUnicode text spans are bounds-checked.
- AT-SPI Text calls with offsets -2^31, -1, 0, 5, 2^30, 2^31-1 for every Text member: no panic (TestHuntHugeOffsets).

## TGA-1  Medium  bug  apps/notes: Store.Rename overwrites another note whose name differs only by case
apps/notes/store.go:280 (`!strings.EqualFold(to, rel)` skips the "already exists" check).
The check exists so that "a.md" -> "A.md" works on case-insensitive file systems (macOS, Windows). On Linux (and case-sensitive
macOS volumes) "a.md" and "A.md" are two files, and os.Rename silently replaces the existing target.
Trigger: folder holds a.md and A.md; rename a.md to "A" in the tree. A.md's content is lost.
Evidence (TestHuntRenameCaseOverwrite): files a.md="AAA", A.md="BIG"; Rename("a.md","A") returns "A.md", nil;
afterwards the only file is A.md with content "AAA" ("BIG" is gone).
Command: `go test -count=1 -run TestHuntRenameCaseOverwrite -v ./apps/notes`
Fix: when EqualFold(to, rel), allow it only if os.SameFile(Lstat(src), Lstat(dst)); otherwise report "already exists".

## TGA-2  Medium  bug  apps/notes: Rename drops everything after the last dot of the new name
apps/notes/store.go:261 `name = strings.TrimSuffix(name, path.Ext(name)) + ".md"`. The code means to avoid "x.md.md", but path.Ext
treats any ".suffix" as an extension. Create does not do this (it appends .md), so the same title gives different names.
Trigger: rename a note to "Meeting 2024.05" (or "Dr. Smith", "v1.2 plan"). Result "Meeting 2024.md", "Dr.md".
Evidence (TestHuntRenameDots): `rename x.md -> "Meeting 2024.md" err=<nil>`.
Impact: wrong file name, and two renames such as "v1.2"/"v1.3" both become "v1.md" (the second fails as "already exists").
Fix: only strip a trailing ".md" (strings.EqualFold(path.Ext(name), ".md")), then append ".md".

## TGA-3  Low  bug  a11y (AT-SPI): line granularity with partial TextLines returns the wrong range
a11y/atspi_linux.go:1322-1327 (span) and 1532-1538 (lineOf). a11y.go:245 documents that Text.Lines "may be only the lines on screen".
(1) For the last supplied line the end is `len(s)`, the end of the whole text, not that line's end, so GetStringAtOffset/
GetTextAtOffset(line) returns the rest of the document. (2) lineOf returns the LAST line for an offset before the first
supplied line (`return max(len(lines)-1, 0)`), so the range does not even contain the offset.
Repro (TestHuntPartialLines): s="aaa\nbbb\nccc\nddd", Lines = {bbb, ccc} only.
  off=0  -> [8,15) "ccc\nddd"   (offset 0 is not in it)
  off=9  -> [8,15) "ccc\nddd"   (should be "ccc\n")
  off=13 -> [8,15) "ccc\nddd"
Command: `go test -count=1 -run TestHuntPartialLines -v ./a11y`
Not reachable from the widget package today (widget/access.go:536 supplies every line), but it is the public contract.
Fix: for the last line use its End plus the break (or fall back to the "\n" splitter when the offset is outside the supplied lines).

## TGA-4  Low  bug  apps/notes: Store.Move into the note's own folder renames it to "name 2"
apps/notes/store.go:322 unique() sees the source itself as taken. Move("x.md","") returns "x 2.md" (TestHuntMoveSame).
Not called by the UI at 6da7588 (no caller outside tests), so latent. Fix: return rel when path.Dir(rel) == dir.

## TGA-5  Low  bug  apps/notes: saving through a symlinked note replaces the link with a regular file
apps/notes/store.go:166-181 Write creates a temp file and os.Rename's it over p. If the note is a symlink (Scan lists symlinked
.md files: WalkDir reports them with a non-dir type and IsNote only checks the name), the rename replaces the link, so the
linked target (for example a note kept in another repo) is never updated and silently diverges. Confirmed by code trace only
(rename(2) replaces the link itself). Fix: EvalSymlinks(p) before the temp-file dance, when Lstat says it is a link.

## Notes (not findings)
- a11y/atspi_linux.go exposes the Text interface for any node with Text != nil, including RolePassword; nsax_darwin.go:550 and
  uia.go:259 refuse it for RolePassword. widget/access.go:524 supplies bullet characters, so nothing leaks today; a one-line
  role check in interfaces() would make Linux match the other two.
- exportPDF (export.go:73), saveWords (spell.go:100) and Settings.Save (settings.go:128) use a fixed "<path>.part/.tmp" name and
  leave it behind when Rename fails; harmless.
